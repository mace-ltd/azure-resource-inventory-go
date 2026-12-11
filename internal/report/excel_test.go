package report

import (
	"path/filepath"
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/mace-ltd/azure-resource-inventory-go/internal/config"
	"github.com/mace-ltd/azure-resource-inventory-go/internal/extract"
	"github.com/mace-ltd/azure-resource-inventory-go/internal/inventory"
)

func TestBuildExcelSinglePassWorkbook(t *testing.T) {
	outPath := filepath.Join(t.TempDir(), "test.xlsx")
	cfg := &config.Config{
		SecurityCenter: true,
		IncludeCosts:   true,
		QuotaUsage:     true,
		Lite:           false,
	}
	data := &extract.InventoryData{
		TenantID: "f9300280-65a0-46f8-a18c-a296431980f5",
		Subscriptions: []extract.Subscription{
			{ID: "sub-1", DisplayName: "Prod", State: "Enabled", TenantID: "f9300280-65a0-46f8-a18c-a296431980f5"},
		},
		SubscriptionNames: map[string]string{"sub-1": "Prod"},
		Resources: []extract.Resource{
			{ID: "/subs/sub-1/vm1", Name: "vm1", Type: "microsoft.compute/virtualmachines", Location: "uksouth", ResourceGroup: "rg1", SubscriptionID: "sub-1"},
		},
		Advisories:          []extract.Advisory{{SubscriptionID: "sub-1", ResourceGroup: "rg1", Properties: map[string]any{"category": "Cost"}}},
		SecurityAssessments: []extract.SecurityAssessment{{SubscriptionID: "sub-1", ResourceGroup: "rg1", Properties: map[string]any{"displayName": "MFA"}}},
		Policies:            []extract.PolicyItem{{SubscriptionID: "sub-1", ResourceGroup: "rg1", Properties: map[string]any{"complianceState": "Compliant"}}},
		Costs:               []extract.CostItem{{SubscriptionID: "sub-1", SubscriptionName: "Prod", ResourceGroup: "rg1", ServiceName: "Compute", Cost: 42.5, Currency: "GBP"}},
		VMQuotas:            []extract.VMQuota{{SubscriptionID: "sub-1", SubscriptionName: "Prod", Location: "uksouth", Name: "vCPUs", CurrentValue: 4, Limit: 100, UsagePercent: 4}},
	}
	tables := inventory.Process(data, false)

	if err := BuildExcel(outPath, cfg, data, tables); err != nil {
		t.Fatalf("BuildExcel failed: %v", err)
	}

	f, err := excelize.OpenFile(outPath)
	if err != nil {
		t.Fatalf("OpenFile failed: %v", err)
	}
	defer func() { _ = f.Close() }()

	expectedSheets := []string{"Overview", "Subscriptions", "Quotas", "Advisor", "Security Center", "Policy", "Costs", "Virtual Machines"}
	sheetMap := make(map[string]bool)
	for _, s := range f.GetSheetList() {
		sheetMap[s] = true
	}
	for _, exp := range expectedSheets {
		if !sheetMap[exp] {
			t.Errorf("missing expected sheet %q in %v", exp, f.GetSheetList())
		}
	}
}
