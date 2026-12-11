package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	guidRegex      = regexp.MustCompile(`^[0-9a-fA-F]{8}-([0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}$`)
	safeNameRegex  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	storageAcctReg = regexp.MustCompile(`^[a-z0-9]{3,24}$`)
)

// AzureEnvironment represents a supported Azure cloud environment.
type AzureEnvironment string

const (
	AzureCloud        AzureEnvironment = "AzureCloud"
	AzureUSGovernment AzureEnvironment = "AzureUSGovernment"
	AzureChinaCloud   AzureEnvironment = "AzureChinaCloud"
)

// Config holds all CLI configuration for azure-resource-inventory-go.
type Config struct {
	// Scope & Identity
	TenantID         string
	SubscriptionIDs  []string
	ManagementGroup  string
	ResourceGroup    string
	TagKey           string
	TagValue         string
	AzureEnvironment AzureEnvironment
	DeviceLogin      bool

	// Report Output
	ReportName string
	ReportDir  string

	// Collectors & Options
	IncludeTags            bool
	SecurityCenter         bool
	IncludeCosts           bool
	QuotaUsage             bool
	SkipAdvisory           bool
	SkipPolicy             bool
	SkipAPIs               bool
	SkipVMDetails          bool
	SkipDiagram            bool
	DiagramFullEnvironment bool
	Lite                   bool
	OnlyUnhealthy          bool
	OnlyNonCompliant       bool

	// Storage Upload (Entra OAuth)
	StorageAccount   string
	StorageContainer string

	// Runtime & Telemetry
	Concurrency  int
	Debug        bool
	OTelEndpoint string
	OTelStdout   bool
	OTelFile     string
}

type stringSliceFlag []string

func (s *stringSliceFlag) String() string {
	return strings.Join(*s, ",")
}

func (s *stringSliceFlag) Set(val string) error {
	for _, part := range strings.Split(val, ",") {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			*s = append(*s, trimmed)
		}
	}
	return nil
}

// ParseFlags parses CLI arguments into a validated Config.
func ParseFlags(args []string, stdout io.Writer) (*Config, error) {
	cfg := &Config{
		AzureEnvironment: AzureCloud,
		ReportName:       "AzureResourceInventory",
		ReportDir:        ".",
		StorageContainer: "ari-reports",
		Concurrency:      16,
		OTelEndpoint:     strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")),
	}

	fs := flag.NewFlagSet("ari", flag.ContinueOnError)
	if stdout != nil {
		fs.SetOutput(stdout)
	}

	var subs stringSliceFlag
	var envStr string

	fs.StringVar(&cfg.TenantID, "tenant-id", "", "Microsoft Entra tenant ID (GUID)")
	fs.Var(&subs, "subscription-id", "Subscription ID(s) to inventory (repeatable or comma-separated)")
	fs.StringVar(&cfg.ManagementGroup, "management-group", "", "Management Group ID to scope inventory")
	fs.StringVar(&cfg.ResourceGroup, "resource-group", "", "Resource Group name to filter inventory")
	fs.StringVar(&cfg.TagKey, "tag-key", "", "Filter resources by tag key")
	fs.StringVar(&cfg.TagValue, "tag-value", "", "Filter resources by tag value")
	fs.StringVar(&envStr, "azure-environment", string(AzureCloud), "Azure cloud environment (AzureCloud, AzureUSGovernment, AzureChinaCloud)")
	fs.BoolVar(&cfg.DeviceLogin, "device-login", false, "Use interactive device code authentication")

	fs.StringVar(&cfg.ReportName, "report-name", "AzureResourceInventory", "Base name for generated report files")
	fs.StringVar(&cfg.ReportDir, "report-dir", ".", "Output directory for generated reports")

	fs.BoolVar(&cfg.IncludeTags, "include-tags", false, "Include resource tags (one row per tag)")
	fs.BoolVar(&cfg.SecurityCenter, "security-center", false, "Include Microsoft Defender for Cloud assessments")
	fs.BoolVar(&cfg.IncludeCosts, "include-costs", false, "Include Azure Cost Management inventory")
	fs.BoolVar(&cfg.QuotaUsage, "quota-usage", false, "Include Compute VM quota usage")
	fs.BoolVar(&cfg.SkipAdvisory, "skip-advisory", false, "Skip Azure Advisor collection")
	fs.BoolVar(&cfg.SkipPolicy, "skip-policy", false, "Skip Azure Policy collection")
	fs.BoolVar(&cfg.SkipAPIs, "skip-apis", false, "Skip extra REST API enrichment (storage capacity/properties)")
	fs.BoolVar(&cfg.SkipVMDetails, "skip-vm-details", false, "Skip VM SKU and storage extra details")
	fs.BoolVar(&cfg.SkipDiagram, "skip-diagram", false, "Skip Draw.io architecture diagram generation")
	fs.BoolVar(&cfg.DiagramFullEnvironment, "diagram-full-environment", false, "Include all VNets in Draw.io diagram (not just peered)")
	fs.BoolVar(&cfg.Lite, "lite", false, "Lightweight Excel generation (skip Overview charts)")
	fs.BoolVar(&cfg.OnlyUnhealthy, "only-unhealthy", false, "Filter Security Center assessments to Unhealthy only")
	fs.BoolVar(&cfg.OnlyNonCompliant, "only-noncompliant", false, "Filter Azure Policy states to NonCompliant only")

	fs.StringVar(&cfg.StorageAccount, "storage-account", "", "Optional Azure Storage account name for Entra OAuth upload")
	fs.StringVar(&cfg.StorageContainer, "storage-container", "ari-reports", "Azure Blob container name for report upload")

	fs.IntVar(&cfg.Concurrency, "concurrency", 16, "Maximum concurrent Azure REST/ARG workers")
	fs.BoolVar(&cfg.Debug, "debug", false, "Enable verbose debug logging")
	fs.StringVar(&cfg.OTelEndpoint, "otel-endpoint", cfg.OTelEndpoint, "OTLP/HTTP endpoint URL for OpenTelemetry traces & metrics")
	fs.BoolVar(&cfg.OTelStdout, "otel-stdout", false, "Export OpenTelemetry traces & metrics JSON to stdout")
	fs.StringVar(&cfg.OTelFile, "otel-file", "", "Optional file path to write OpenTelemetry traces & metrics JSON")

	if err := fs.Parse(args); err != nil {
		return nil, err
	}

	cfg.SubscriptionIDs = subs
	cfg.AzureEnvironment = AzureEnvironment(envStr)

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Validate checks configuration invariants.
func (c *Config) Validate() error {
	if c.TenantID != "" && !guidRegex.MatchString(c.TenantID) {
		return fmt.Errorf("invalid tenant-id %q: must be a valid GUID", c.TenantID)
	}
	for _, sub := range c.SubscriptionIDs {
		if !guidRegex.MatchString(sub) {
			return fmt.Errorf("invalid subscription-id %q: must be a valid GUID", sub)
		}
	}
	switch c.AzureEnvironment {
	case AzureCloud, AzureUSGovernment, AzureChinaCloud:
	default:
		return fmt.Errorf("invalid azure-environment %q: must be AzureCloud, AzureUSGovernment, or AzureChinaCloud", c.AzureEnvironment)
	}
	if !safeNameRegex.MatchString(c.ReportName) || strings.Contains(c.ReportName, "..") {
		return fmt.Errorf("invalid report-name %q: must match %s without '..'", c.ReportName, safeNameRegex.String())
	}
	if strings.TrimSpace(c.ReportDir) == "" {
		return errors.New("report-dir cannot be empty")
	}
	c.ReportDir = filepath.Clean(c.ReportDir)

	if c.StorageAccount != "" && !storageAcctReg.MatchString(c.StorageAccount) {
		return fmt.Errorf("invalid storage-account %q: must be 3-24 lowercase alphanumeric chars", c.StorageAccount)
	}
	if c.Concurrency < 1 || c.Concurrency > 128 {
		return fmt.Errorf("invalid concurrency %d: must be between 1 and 128", c.Concurrency)
	}
	return nil
}
