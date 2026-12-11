package diagram

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mace-ltd/azure-resource-inventory-go/internal/extract"
)

func TestBuildDrawIOOrganizationAndNetworkPeering(t *testing.T) {
	outPath := filepath.Join(t.TempDir(), "topology.drawio")
	data := &extract.InventoryData{
		TenantID: "f9300280-65a0-46f8-a18c-a296431980f5",
		Subscriptions: []extract.Subscription{
			{ID: "sub-1", DisplayName: "Hub Sub"},
		},
		SubscriptionNames: map[string]string{"sub-1": "Hub Sub"},
		ResourceContainers: []extract.ResourceContainer{
			{Name: "rg-net", Type: "microsoft.resources/subscriptions/resourcegroups", SubscriptionID: "sub-1"},
		},
		Resources: []extract.Resource{
			{
				ID:             "/subs/sub-1/vnets/hub",
				Name:           "hub-vnet",
				Type:           "microsoft.network/virtualnetworks",
				Location:       "uksouth",
				SubscriptionID: "sub-1",
				Properties: map[string]any{
					"addressSpace": map[string]any{"addressPrefixes": []any{"10.0.0.0/16"}},
					"subnets":      []any{map[string]any{"name": "AzureFirewallSubnet", "properties": map[string]any{"addressPrefix": "10.0.1.0/26"}}},
					"virtualNetworkPeerings": []any{
						map[string]any{"properties": map[string]any{"remoteVirtualNetwork": map[string]any{"id": "/subs/sub-1/vnets/spoke"}}},
					},
				},
			},
			{
				ID:             "/subs/sub-1/vnets/spoke",
				Name:           "spoke-vnet",
				Type:           "microsoft.network/virtualnetworks",
				Location:       "uksouth",
				SubscriptionID: "sub-1",
				Properties: map[string]any{
					"addressSpace": map[string]any{"addressPrefixes": []any{"10.1.0.0/16"}},
					"virtualNetworkPeerings": []any{
						map[string]any{"properties": map[string]any{"remoteVirtualNetwork": map[string]any{"id": "/subs/sub-1/vnets/hub"}}},
					},
				},
			},
		},
	}

	if err := BuildDrawIO(outPath, data, true); err != nil {
		t.Fatalf("BuildDrawIO failed: %v", err)
	}

	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}

	var parsed mxFile
	if err := xml.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("invalid XML: %v", err)
	}
	if len(parsed.Diagrams) != 2 {
		t.Fatalf("expected 2 diagram tabs, got %d", len(parsed.Diagrams))
	}
	content := string(raw)
	if !strings.Contains(content, "hub-vnet") || !strings.Contains(content, "VNet Peering") {
		t.Errorf("expected hub-vnet and VNet Peering edge in drawio XML")
	}
}
