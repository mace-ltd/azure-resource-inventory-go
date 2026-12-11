package extract

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"

	"github.com/mace-ltd/azure-resource-inventory-go/internal/azure"
	"github.com/mace-ltd/azure-resource-inventory-go/internal/config"
)

type stubCred struct{}

func (stubCred) GetToken(_ context.Context, _ policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return azcore.AccessToken{Token: "stub", ExpiresOn: time.Now().Add(time.Hour)}, nil
}

func TestExtractAllPaginatedARGAndREST(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/subscriptions" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"value":[{"subscriptionId":"11111111-1111-1111-1111-111111111111","displayName":"Prod Sub","state":"Enabled","tenantId":"f9300280-65a0-46f8-a18c-a296431980f5"}]}`))

		case strings.Contains(r.URL.Path, "/providers/Microsoft.ResourceGraph/resources"):
			var req argRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			switch {
			case strings.HasPrefix(req.Query, "resources") && req.Options.SkipToken == "":
				_, _ = w.Write([]byte(`{"$skipToken":"page2","data":[{"id":"/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg1/providers/Microsoft.Compute/virtualMachines/vm1","name":"vm1","type":"microsoft.compute/virtualmachines","location":"uksouth","resourceGroup":"rg1","subscriptionId":"11111111-1111-1111-1111-111111111111","properties":{"hardwareProfile":{"vmSize":"Standard_D2s_v3"}}}]}`))
			case strings.HasPrefix(req.Query, "resources") && req.Options.SkipToken == "page2":
				_, _ = w.Write([]byte(`{"data":[{"id":"/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg1/providers/Microsoft.Storage/storageAccounts/st1","name":"st1","type":"microsoft.storage/storageaccounts","location":"uksouth","resourceGroup":"rg1","subscriptionId":"11111111-1111-1111-1111-111111111111"}]}`))
			case strings.HasPrefix(req.Query, "resourcecontainers"):
				_, _ = w.Write([]byte(`{"data":[{"id":"/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg1","name":"rg1","type":"microsoft.resources/subscriptions/resourcegroups","subscriptionId":"11111111-1111-1111-1111-111111111111"}]}`))
			case strings.HasPrefix(req.Query, "advisorresources"):
				_, _ = w.Write([]byte(`{"data":[{"subscriptionId":"11111111-1111-1111-1111-111111111111","resourceGroup":"rg1","category":"Cost","impact":"High","impactedValue":"vm1","problem":"Idle","solution":"Resize"}]}`))
			case strings.HasPrefix(req.Query, "securityresources"):
				_, _ = w.Write([]byte(`{"data":[{"subscriptionId":"11111111-1111-1111-1111-111111111111","resourceGroup":"rg1","displayName":"MFA","status":"Healthy","severity":"High","resourceId":"/subs/1"}]}`))
			case strings.HasPrefix(req.Query, "policyresources"):
				_, _ = w.Write([]byte(`{"data":[{"subscriptionId":"11111111-1111-1111-1111-111111111111","resourceGroup":"rg1","policyDefinitionName":"def1","policyAssignmentName":"asgn1","complianceState":"Compliant","resourceId":"/subs/1"}]}`))
			default:
				_, _ = w.Write([]byte(`{"data":[]}`))
			}

		case strings.Contains(r.URL.Path, "Microsoft.CostManagement/query"):
			_, _ = w.Write([]byte(`{"properties":{"columns":[{"name":"Cost"},{"name":"ResourceGroupName"},{"name":"ServiceName"}],"rows":[[123.45,"rg1","Virtual Machines"]]}}`))

		case strings.Contains(r.URL.Path, "Microsoft.Compute/locations/uksouth/usages"):
			_, _ = w.Write([]byte(`{"value":[{"currentValue":4,"limit":100,"name":{"localizedValue":"Total Regional vCPUs","value":"cores"}}]}`))

		case strings.Contains(r.URL.Path, "Microsoft.Compute/skus"):
			_, _ = w.Write([]byte(`{"value":[{"resourceType":"virtualMachines","name":"Standard_D2s_v3","locations":["uksouth"],"capabilities":[{"name":"vCPUs","value":"2"},{"name":"MemoryGB","value":"8"}]}]}`))

		case strings.Contains(r.URL.Path, "Microsoft.Insights/metrics"):
			_, _ = w.Write([]byte(`{"value":[{"timeseries":[{"data":[{"average":1073741824}]}]}]}`))

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := &config.Config{
		AzureEnvironment: config.AzureCloud,
		SecurityCenter:   true,
		IncludeCosts:     true,
		QuotaUsage:       true,
		Concurrency:      4,
	}
	client := azure.NewClient(cfg, stubCred{}, nil)
	client.BaseURL = srv.URL

	data, err := ExtractAll(context.Background(), client, cfg, nil)
	if err != nil {
		t.Fatalf("ExtractAll failed: %v", err)
	}
	if len(data.Subscriptions) != 1 {
		t.Errorf("expected 1 subscription, got %d", len(data.Subscriptions))
	}
	if len(data.Resources) != 2 {
		t.Errorf("expected 2 paginated resources, got %d", len(data.Resources))
	}
	if len(data.Advisories) != 1 || len(data.SecurityAssessments) != 1 || len(data.Policies) != 1 {
		t.Errorf("expected 1 each of advisory/security/policy, got %d/%d/%d", len(data.Advisories), len(data.SecurityAssessments), len(data.Policies))
	}
	if len(data.Costs) != 1 || data.Costs[0].Cost != 123.45 {
		t.Errorf("unexpected costs: %+v", data.Costs)
	}
	if len(data.VMQuotas) != 1 || data.VMQuotas[0].CurrentValue != 4 {
		t.Errorf("unexpected quotas: %+v", data.VMQuotas)
	}
	if sku, ok := data.VMSKUs["uksouth|standard_d2s_v3"]; !ok || sku.VCPUs != "2" {
		t.Errorf("unexpected VM SKU map: %+v", data.VMSKUs)
	}
	if st, ok := data.StorageDetails["/subscriptions/11111111-1111-1111-1111-111111111111/resourcegroups/rg1/providers/microsoft.storage/storageaccounts/st1"]; !ok || st.UsedCapacityGiB != 1.0 {
		t.Errorf("unexpected storage details: %+v", data.StorageDetails)
	}
}
