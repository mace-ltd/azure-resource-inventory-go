package azure

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/mace-ltd/azure-resource-inventory-go/internal/config"
	"github.com/mace-ltd/azure-resource-inventory-go/internal/telemetry"
)

// CloudEndpoints holds ARM base URL and token scope for an Azure environment.
type CloudEndpoints struct {
	ResourceManager string
	Scope           string
	BlobSuffix      string
}

// EndpointsFor returns ARM and Storage endpoints for the given AzureEnvironment.
func EndpointsFor(env config.AzureEnvironment) CloudEndpoints {
	switch env {
	case config.AzureUSGovernment:
		return CloudEndpoints{
			ResourceManager: "https://management.usgovcloudapi.net",
			Scope:           "https://management.usgovcloudapi.net/.default",
			BlobSuffix:      "blob.core.usgovcloudapi.net",
		}
	case config.AzureChinaCloud:
		return CloudEndpoints{
			ResourceManager: "https://management.chinacloudapi.cn",
			Scope:           "https://management.chinacloudapi.cn/.default",
			BlobSuffix:      "blob.core.chinacloudapi.cn",
		}
	default:
		return CloudEndpoints{
			ResourceManager: "https://management.azure.com",
			Scope:           "https://management.azure.com/.default",
			BlobSuffix:      "blob.core.windows.net",
		}
	}
}

// NewCredential builds an Azure TokenCredential using DefaultAzureCredential or DeviceCodeCredential.
func NewCredential(tenantID string, deviceLogin bool) (azcore.TokenCredential, error) {
	if deviceLogin {
		opts := &azidentity.DeviceCodeCredentialOptions{
			TenantID: tenantID,
			UserPrompt: func(ctx context.Context, msg azidentity.DeviceCodeMessage) error {
				fmt.Println(msg.Message)
				return nil
			},
		}
		return azidentity.NewDeviceCodeCredential(opts)
	}
	opts := &azidentity.DefaultAzureCredentialOptions{
		TenantID: tenantID,
	}
	return azidentity.NewDefaultAzureCredential(opts)
}

// Client is an OTel-instrumented Azure ARM/ARG REST client with 429/5xx retry.
type Client struct {
	BaseURL     string
	Scope       string
	HTTP        *http.Client
	Credential  azcore.TokenCredential
	Instruments *telemetry.Instruments
	MaxRetries  int
}

// NewClient creates a Client for the configured Azure environment.
func NewClient(cfg *config.Config, cred azcore.TokenCredential, inst *telemetry.Instruments) *Client {
	ep := EndpointsFor(cfg.AzureEnvironment)
	return &Client{
		BaseURL:     ep.ResourceManager,
		Scope:       ep.Scope,
		HTTP:        &http.Client{Timeout: 90 * time.Second},
		Credential:  cred,
		Instruments: inst,
		MaxRetries:  5,
	}
}

// APIError represents a non-2xx HTTP response from Azure.
type APIError struct {
	StatusCode int
	URL        string
	Body       string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("azure API %s returned HTTP %d: %s", e.URL, e.StatusCode, e.Body)
}

// DoJSON executes an authenticated HTTP request, retrying 429/5xx with backoff, and decodes JSON into out.
func (c *Client) DoJSON(ctx context.Context, method, pathOrURL string, reqBody any, out any) error {
	fullURL := pathOrURL
	if !strings.HasPrefix(pathOrURL, "http://") && !strings.HasPrefix(pathOrURL, "https://") {
		fullURL = strings.TrimRight(c.BaseURL, "/") + "/" + strings.TrimLeft(pathOrURL, "/")
	}

	var payload []byte
	if reqBody != nil {
		var err error
		payload, err = json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("marshal request body: %w", err)
		}
	}

	endpointTag := endpointLabel(fullURL)
	maxRetries := c.MaxRetries
	if maxRetries <= 0 {
		maxRetries = 5
	}

	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		var token string
		if c.Credential != nil {
			tk, err := c.Credential.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{c.Scope}})
			if err != nil {
				return fmt.Errorf("acquire azure token: %w", err)
			}
			token = tk.Token
		}

		var bodyReader io.Reader
		if payload != nil {
			bodyReader = bytes.NewReader(payload)
		}

		req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
		if err != nil {
			return fmt.Errorf("create request: %w", err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}

		start := time.Now()
		resp, err := c.HTTP.Do(req)
		dur := time.Since(start)

		if err != nil {
			lastErr = err
			if attempt < maxRetries {
				c.recordRetry(ctx, 0)
				if err := sleepWithContext(ctx, backoffDuration(attempt, "")); err != nil {
					return err
				}
				continue
			}
			return fmt.Errorf("http %s %s: %w", method, endpointTag, err)
		}

		raw, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		c.recordHTTPDuration(ctx, method, resp.StatusCode, endpointTag, dur)

		if readErr != nil {
			lastErr = readErr
			if attempt < maxRetries {
				c.recordRetry(ctx, resp.StatusCode)
				if err := sleepWithContext(ctx, backoffDuration(attempt, "")); err != nil {
					return err
				}
				continue
			}
			return fmt.Errorf("read response %s: %w", endpointTag, readErr)
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if out != nil && len(raw) > 0 {
				if err := json.Unmarshal(raw, out); err != nil {
					return fmt.Errorf("decode response from %s: %w", endpointTag, err)
				}
			}
			// Proactive ARG quota pacing to avoid 429 storms under concurrent paging.
			if remStr := resp.Header.Get("x-ms-user-quota-remaining"); remStr != "" {
				if rem, err := strconv.Atoi(strings.TrimSpace(remStr)); err == nil && rem <= 1 {
					if wait := parseResetAfter(resp.Header.Get("x-ms-user-quota-resets-after")); wait > 0 {
						_ = sleepWithContext(ctx, wait)
					}
				}
			}
			return nil
		}

		apiErr := &APIError{
			StatusCode: resp.StatusCode,
			URL:        endpointTag,
			Body:       truncate(string(raw), 512),
		}
		lastErr = apiErr

		if isRetryableStatus(resp.StatusCode) && attempt < maxRetries {
			c.recordRetry(ctx, resp.StatusCode)
			wait := backoffDuration(attempt, resp.Header.Get("Retry-After"))
			if err := sleepWithContext(ctx, wait); err != nil {
				return err
			}
			continue
		}
		return apiErr
	}

	return lastErr
}

func (c *Client) recordHTTPDuration(ctx context.Context, method string, status int, endpoint string, d time.Duration) {
	if c.Instruments == nil {
		return
	}
	c.Instruments.HTTPRequestDur.Record(ctx, d.Seconds(), metric.WithAttributes(
		attribute.String("method", method),
		attribute.Int("status_code", status),
		attribute.String("endpoint", endpoint),
	))
}

func (c *Client) recordRetry(ctx context.Context, status int) {
	if c.Instruments == nil {
		return
	}
	c.Instruments.HTTPRetries.Add(ctx, 1, metric.WithAttributes(attribute.Int("status_code", status)))
}

func isRetryableStatus(code int) bool {
	return code == http.StatusTooManyRequests ||
		code == http.StatusInternalServerError ||
		code == http.StatusBadGateway ||
		code == http.StatusServiceUnavailable ||
		code == http.StatusGatewayTimeout
}

func backoffDuration(attempt int, retryAfter string) time.Duration {
	if retryAfter != "" {
		if secs, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && secs > 0 {
			return time.Duration(secs) * time.Second
		}
	}
	ms := 250 * math.Pow(2, float64(attempt))
	if ms > 15000 {
		ms = 15000
	}
	return time.Duration(ms) * time.Millisecond
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func endpointLabel(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	return u.Path
}

func parseResetAfter(val string) time.Duration {
	val = strings.TrimSpace(val)
	if val == "" {
		return 0
	}
	if secs, err := strconv.Atoi(val); err == nil && secs > 0 {
		d := time.Duration(secs) * time.Second
		if d > 5*time.Second {
			return 5 * time.Second
		}
		return d
	}
	parts := strings.Split(val, ":")
	if len(parts) == 3 {
		h, err1 := strconv.Atoi(parts[0])
		m, err2 := strconv.Atoi(parts[1])
		s, err3 := strconv.Atoi(parts[2])
		if err1 == nil && err2 == nil && err3 == nil {
			d := time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(s)*time.Second
			if d > 5*time.Second {
				return 5 * time.Second
			}
			return d
		}
	}
	return 0
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
