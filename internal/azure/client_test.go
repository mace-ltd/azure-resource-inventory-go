package azure

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"

	"github.com/mace-ltd/azure-resource-inventory-go/internal/config"
)

type fakeCred struct{}

func (fakeCred) GetToken(_ context.Context, _ policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return azcore.AccessToken{Token: "test-token", ExpiresOn: time.Now().Add(time.Hour)}, nil
}

func TestDoJSONRetriesOn429ThenSucceeds(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatalf("missing bearer token")
		}
		n := attempts.Add(1)
		if n < 3 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"throttled"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	cfg := &config.Config{AzureEnvironment: config.AzureCloud}
	client := NewClient(cfg, fakeCred{}, nil)
	client.BaseURL = srv.URL

	var out struct {
		OK bool `json:"ok"`
	}
	if err := client.DoJSON(context.Background(), http.MethodGet, "/subscriptions", nil, &out); err != nil {
		t.Fatalf("DoJSON failed: %v", err)
	}
	if !out.OK || attempts.Load() != 3 {
		t.Fatalf("expected OK=true after 3 attempts, got OK=%v attempts=%d", out.OK, attempts.Load())
	}
}

func TestDoJSONNonRetryable403(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`forbidden`))
	}))
	defer srv.Close()

	cfg := &config.Config{AzureEnvironment: config.AzureCloud}
	client := NewClient(cfg, fakeCred{}, nil)
	client.BaseURL = srv.URL

	err := client.DoJSON(context.Background(), http.MethodGet, "/test", nil, nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 403 {
		t.Fatalf("expected APIError 403, got %v", err)
	}
}
