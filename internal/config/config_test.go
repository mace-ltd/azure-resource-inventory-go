package config

import (
	"bytes"
	"strings"
	"testing"
)

func TestParseFlagsDefaults(t *testing.T) {
	var buf bytes.Buffer
	cfg, err := ParseFlags([]string{}, &buf)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.ReportName != "AzureResourceInventory" {
		t.Errorf("expected default ReportName, got %q", cfg.ReportName)
	}
	if cfg.AzureEnvironment != AzureCloud {
		t.Errorf("expected AzureCloud, got %q", cfg.AzureEnvironment)
	}
	if cfg.Concurrency != 16 {
		t.Errorf("expected Concurrency=16, got %d", cfg.Concurrency)
	}
	if cfg.IncludeTags || cfg.SkipDiagram || cfg.Lite {
		t.Errorf("expected boolean opt-in flags to default to false")
	}
}

func TestParseFlagsAllOptions(t *testing.T) {
	var buf bytes.Buffer
	args := []string{
		"--tenant-id", "f9300280-65a0-46f8-a18c-a296431980f5",
		"--subscription-id", "11111111-1111-1111-1111-111111111111,22222222-2222-2222-2222-222222222222",
		"--subscription-id", "33333333-3333-3333-3333-333333333333",
		"--include-tags",
		"--security-center",
		"--include-costs",
		"--quota-usage",
		"--diagram-full-environment",
		"--otel-stdout",
		"--otel-endpoint", "http://localhost:4318",
		"--concurrency", "24",
	}
	cfg, err := ParseFlags(args, &buf)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cfg.SubscriptionIDs) != 3 {
		t.Fatalf("expected 3 subscriptions, got %d", len(cfg.SubscriptionIDs))
	}
	if !cfg.IncludeTags || !cfg.SecurityCenter || !cfg.IncludeCosts || !cfg.QuotaUsage || !cfg.DiagramFullEnvironment || !cfg.OTelStdout {
		t.Errorf("expected all passed boolean flags to be true")
	}
	if cfg.OTelEndpoint != "http://localhost:4318" {
		t.Errorf("unexpected OTelEndpoint: %q", cfg.OTelEndpoint)
	}
	if cfg.Concurrency != 24 {
		t.Errorf("expected Concurrency=24, got %d", cfg.Concurrency)
	}
}

func TestParseFlagsValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"bad tenant", []string{"--tenant-id", "not-a-guid"}, "invalid tenant-id"},
		{"bad sub", []string{"--subscription-id", "bad-sub"}, "invalid subscription-id"},
		{"bad env", []string{"--azure-environment", "MarsCloud"}, "invalid azure-environment"},
		{"path traversal", []string{"--report-name", "../../evil"}, "invalid report-name"},
		{"bad storage", []string{"--storage-account", "BAD-NAME"}, "invalid storage-account"},
		{"bad concurrency", []string{"--concurrency", "0"}, "invalid concurrency"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			_, err := ParseFlags(tc.args, &buf)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}
}
