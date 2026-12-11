package inventory

import (
	"testing"

	"github.com/mace-ltd/azure-resource-inventory-go/internal/extract"
)

func TestProcessTypedFallbackAndTags(t *testing.T) {
	data := &extract.InventoryData{
		SubscriptionNames: map[string]string{
			"sub-1": "Prod",
		},
		VMSKUs: map[string]extract.VMSKU{
			"uksouth|standard_d2s_v3": {Name: "Standard_D2s_v3", Location: "uksouth", VCPUs: "2", MemoryGiB: "8"},
		},
		StorageDetails: map[string]extract.StorageDetail{
			"/subs/sub-1/st1": {UsedCapacityGiB: 12.5},
		},
		Resources: []extract.Resource{
			{
				ID:             "/subs/sub-1/vm1",
				Name:           "vm1",
				Type:           "microsoft.compute/virtualmachines",
				Location:       "uksouth",
				ResourceGroup:  "rg1",
				SubscriptionID: "sub-1",
				Tags:           map[string]string{"env": "prod", "owner": "techops"},
				Properties: map[string]any{
					"hardwareProfile": map[string]any{"vmSize": "Standard_D2s_v3"},
				},
			},
			{
				ID:             "/subs/sub-1/st1",
				Name:           "st1",
				Type:           "microsoft.storage/storageaccounts",
				Location:       "uksouth",
				ResourceGroup:  "rg1",
				SubscriptionID: "sub-1",
				SKU:            map[string]any{"name": "Standard_LRS"},
			},
			{
				ID:             "/subs/sub-1/custom1",
				Name:           "custom1",
				Type:           "microsoft.custom/widgets",
				Location:       "uksouth",
				ResourceGroup:  "rg1",
				SubscriptionID: "sub-1",
			},
			{
				ID:             "/subs/sub-1/vnet1",
				Name:           "vnet1",
				Type:           "microsoft.network/virtualnetworks",
				Location:       "uksouth",
				ResourceGroup:  "rg1",
				SubscriptionID: "sub-1",
				Properties: map[string]any{
					"addressSpace": map[string]any{"addressPrefixes": []any{"10.0.0.0/16"}},
					"subnets": []any{
						map[string]any{
							"name":       "default",
							"properties": map[string]any{"addressPrefix": "10.0.0.0/24"},
						},
					},
				},
			},
		},
	}

	withoutTags := Process(data, false)
	if len(withoutTags) != 5 {
		t.Fatalf("expected 5 tables (VM, Storage, widgets, VNet, Subnets), got %d", len(withoutTags))
	}

	withTags := Process(data, true)
	var vmTable *SheetTable
	for i := range withTags {
		if withTags[i].Name == "Virtual Machines" {
			vmTable = &withTags[i]
			break
		}
	}
	if vmTable == nil {
		t.Fatalf("missing Virtual Machines table")
	}
	if len(vmTable.Rows) != 2 {
		t.Fatalf("expected 2 tag-expanded rows for vm1, got %d", len(vmTable.Rows))
	}
	if vmTable.Rows[0][6] != "2" || vmTable.Rows[0][7] != "8" {
		t.Errorf("expected VM SKU enrichment 2 vCPU / 8 GiB, got %v / %v", vmTable.Rows[0][6], vmTable.Rows[0][7])
	}
}
