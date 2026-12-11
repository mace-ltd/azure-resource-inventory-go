package extract

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"

	"github.com/mace-ltd/azure-resource-inventory-go/internal/azure"
)

type subscriptionListResp struct {
	Value    []Subscription `json:"value"`
	NextLink string         `json:"nextLink"`
}

type mgDescendantsResp struct {
	Value []struct {
		Name       string `json:"name"`
		Type       string `json:"type"`
		Properties struct {
			DisplayName string `json:"displayName"`
		} `json:"properties"`
	} `json:"value"`
	NextLink string `json:"nextLink"`
}

// DiscoverSubscriptions lists enabled subscriptions, optionally scoped to a Management Group or explicit IDs.
func DiscoverSubscriptions(ctx context.Context, client *azure.Client, explicitIDs []string, mgID string) ([]Subscription, error) {
	allSubs, err := listAllSubscriptions(ctx, client)
	if err != nil {
		return nil, err
	}

	byID := make(map[string]Subscription, len(allSubs))
	for _, s := range allSubs {
		if strings.EqualFold(s.State, "Enabled") || s.State == "" {
			byID[strings.ToLower(s.ID)] = s
		}
	}

	if len(explicitIDs) > 0 {
		var out []Subscription
		for _, id := range explicitIDs {
			key := strings.ToLower(id)
			if s, ok := byID[key]; ok {
				out = append(out, s)
			} else {
				out = append(out, Subscription{ID: id, DisplayName: id, State: "Enabled"})
			}
		}
		return out, nil
	}

	if mgID != "" {
		mgSubs, err := listManagementGroupSubs(ctx, client, mgID)
		if err != nil {
			return nil, err
		}
		var out []Subscription
		for _, id := range mgSubs {
			if s, ok := byID[strings.ToLower(id)]; ok {
				out = append(out, s)
			}
		}
		return out, nil
	}

	out := make([]Subscription, 0, len(byID))
	for _, s := range allSubs {
		if strings.EqualFold(s.State, "Enabled") || s.State == "" {
			out = append(out, s)
		}
	}
	return out, nil
}

func listAllSubscriptions(ctx context.Context, client *azure.Client) ([]Subscription, error) {
	var all []Subscription
	nextURL := "/subscriptions?api-version=2022-12-01"
	for nextURL != "" {
		var resp subscriptionListResp
		if err := client.DoJSON(ctx, http.MethodGet, nextURL, nil, &resp); err != nil {
			return nil, fmt.Errorf("list subscriptions: %w", err)
		}
		all = append(all, resp.Value...)
		nextURL = resp.NextLink
	}
	return all, nil
}

func listManagementGroupSubs(ctx context.Context, client *azure.Client, mgID string) ([]string, error) {
	var ids []string
	nextURL := fmt.Sprintf("/providers/Microsoft.Management/managementGroups/%s/descendants?api-version=2020-05-01", mgID)
	for nextURL != "" {
		var resp mgDescendantsResp
		if err := client.DoJSON(ctx, http.MethodPost, nextURL, nil, &resp); err != nil {
			return nil, fmt.Errorf("list management group descendants: %w", err)
		}
		for _, item := range resp.Value {
			if strings.EqualFold(item.Type, "Microsoft.Management/managementGroups/subscriptions") || strings.EqualFold(item.Type, "/subscriptions") {
				ids = append(ids, item.Name)
			}
		}
		nextURL = resp.NextLink
	}
	return ids, nil
}

type costQueryReq struct {
	Type      string `json:"type"`
	Timeframe string `json:"timeframe"`
	Dataset   struct {
		Granularity string `json:"granularity"`
		Aggregation map[string]struct {
			Name     string `json:"name"`
			Function string `json:"function"`
		} `json:"aggregation"`
		Grouping []struct {
			Type string `json:"type"`
			Name string `json:"name"`
		} `json:"grouping"`
	} `json:"dataset"`
}

type costQueryResp struct {
	Properties struct {
		NextLink string `json:"nextLink"`
		Columns  []struct {
			Name string `json:"name"`
		} `json:"columns"`
		Rows [][]any `json:"rows"`
	} `json:"properties"`
}

// FetchCosts queries MonthToDate ActualCost. When mgScope is non-empty, it tries a single
// Management Group-scope query first and falls back to per-subscription queries if unsupported.
func FetchCosts(ctx context.Context, client *azure.Client, subs []Subscription, mgScope string, concurrency int) []CostItem {
	if mgScope != "" {
		if mgItems, ok := fetchCostsAtManagementGroup(ctx, client, mgScope); ok && len(mgItems) > 0 {
			return mgItems
		}
	}

	var mu sync.Mutex
	var items []CostItem

	costLimit := concurrency
	if costLimit > 4 {
		costLimit = 4
	}
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(costLimit)

	for _, sub := range subs {
		sub := sub
		g.Go(func() error {
			req := buildCostReq(false)
			path := fmt.Sprintf("/subscriptions/%s/providers/Microsoft.CostManagement/query?api-version=2023-11-01", sub.ID)
			var resp costQueryResp
			if err := client.DoJSON(gctx, http.MethodPost, path, req, &resp); err != nil {
				// Non-fatal: some subscription types (EA/CSP/disabled) do not support CostManagement query.
				return nil
			}

			colIdx := make(map[string]int, len(resp.Properties.Columns))
			for i, c := range resp.Properties.Columns {
				colIdx[c.Name] = i
			}

			var subItems []CostItem
			for _, row := range resp.Properties.Rows {
				subItems = append(subItems, CostItem{
					SubscriptionID:   sub.ID,
					SubscriptionName: sub.DisplayName,
					ResourceGroup:    cellStr(row, colIdx, "ResourceGroupName"),
					ServiceName:      cellStr(row, colIdx, "ServiceName"),
					Cost:             cellFloat(row, colIdx, "Cost"),
					Currency:         cellStr(row, colIdx, "Currency"),
				})
			}

			mu.Lock()
			items = append(items, subItems...)
			mu.Unlock()
			return nil
		})
	}
	_ = g.Wait()
	return items
}

func fetchCostsAtManagementGroup(ctx context.Context, client *azure.Client, mgID string) ([]CostItem, bool) {
	req := buildCostReq(true)
	nextURL := fmt.Sprintf("/providers/Microsoft.Management/managementGroups/%s/providers/Microsoft.CostManagement/query?api-version=2023-11-01", mgID)
	var items []CostItem
	for nextURL != "" {
		var resp costQueryResp
		if err := client.DoJSON(ctx, http.MethodPost, nextURL, req, &resp); err != nil {
			return nil, false
		}
		colIdx := make(map[string]int, len(resp.Properties.Columns))
		for i, c := range resp.Properties.Columns {
			colIdx[c.Name] = i
		}
		for _, row := range resp.Properties.Rows {
			items = append(items, CostItem{
				SubscriptionID:   cellStr(row, colIdx, "SubscriptionId"),
				SubscriptionName: cellStr(row, colIdx, "SubscriptionName"),
				ResourceGroup:    cellStr(row, colIdx, "ResourceGroupName"),
				ServiceName:      cellStr(row, colIdx, "ServiceName"),
				Cost:             cellFloat(row, colIdx, "Cost"),
				Currency:         cellStr(row, colIdx, "Currency"),
			})
		}
		nextURL = resp.Properties.NextLink
	}
	return items, true
}

func buildCostReq(includeSubGrouping bool) costQueryReq {
	req := costQueryReq{
		Type:      "ActualCost",
		Timeframe: "MonthToDate",
	}
	req.Dataset.Granularity = "None"
	req.Dataset.Aggregation = map[string]struct {
		Name     string `json:"name"`
		Function string `json:"function"`
	}{
		"totalCost": {Name: "Cost", Function: "Sum"},
	}
	if includeSubGrouping {
		req.Dataset.Grouping = []struct {
			Type string `json:"type"`
			Name string `json:"name"`
		}{
			{Type: "Dimension", Name: "SubscriptionId"},
			{Type: "Dimension", Name: "SubscriptionName"},
			{Type: "Dimension", Name: "ResourceGroupName"},
			{Type: "Dimension", Name: "ServiceName"},
		}
	} else {
		req.Dataset.Grouping = []struct {
			Type string `json:"type"`
			Name string `json:"name"`
		}{
			{Type: "Dimension", Name: "ResourceGroupName"},
			{Type: "Dimension", Name: "ServiceName"},
		}
	}
	return req
}

func cellFloat(row []any, idx map[string]int, col string) float64 {
	i, ok := idx[col]
	if !ok || i >= len(row) || row[i] == nil {
		return 0
	}
	if v, ok := row[i].(float64); ok {
		return v
	}
	return 0
}

type usageResp struct {
	Value []struct {
		CurrentValue int64 `json:"currentValue"`
		Limit        int64 `json:"limit"`
		Name         struct {
			LocalizedValue string `json:"localizedValue"`
			Value          string `json:"value"`
		} `json:"name"`
	} `json:"value"`
}

// FetchVMQuotas fetches Compute usages for unique (subscription, location) pairs containing VMs.
func FetchVMQuotas(ctx context.Context, client *azure.Client, resources []Resource, subNames map[string]string, concurrency int) []VMQuota {
	type subLoc struct {
		subID    string
		location string
	}
	seen := make(map[subLoc]struct{})
	for _, r := range resources {
		if strings.EqualFold(r.Type, "microsoft.compute/virtualmachines") && r.SubscriptionID != "" && r.Location != "" {
			seen[subLoc{subID: r.SubscriptionID, location: strings.ToLower(r.Location)}] = struct{}{}
		}
	}

	var mu sync.Mutex
	var quotas []VMQuota

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(concurrency)

	for pair := range seen {
		pair := pair
		g.Go(func() error {
			path := fmt.Sprintf("/subscriptions/%s/providers/Microsoft.Compute/locations/%s/usages?api-version=2024-03-01", pair.subID, pair.location)
			var resp usageResp
			if err := client.DoJSON(gctx, http.MethodGet, path, nil, &resp); err != nil {
				return nil
			}
			var local []VMQuota
			subName := subNames[strings.ToLower(pair.subID)]
			if subName == "" {
				subName = pair.subID
			}
			for _, u := range resp.Value {
				if u.CurrentValue == 0 && u.Limit == 0 {
					continue
				}
				pct := 0.0
				if u.Limit > 0 {
					pct = (float64(u.CurrentValue) / float64(u.Limit)) * 100.0
				}
				name := u.Name.LocalizedValue
				if name == "" {
					name = u.Name.Value
				}
				local = append(local, VMQuota{
					SubscriptionID:   pair.subID,
					SubscriptionName: subName,
					Location:         pair.location,
					Name:             name,
					CurrentValue:     u.CurrentValue,
					Limit:            u.Limit,
					UsagePercent:     pct,
				})
			}
			mu.Lock()
			quotas = append(quotas, local...)
			mu.Unlock()
			return nil
		})
	}
	_ = g.Wait()
	return quotas
}

type skuResp struct {
	Value []struct {
		ResourceType string   `json:"resourceType"`
		Name         string   `json:"name"`
		Locations    []string `json:"locations"`
		Capabilities []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"capabilities"`
	} `json:"value"`
}

// FetchVMSKUs fetches VM SKU vCPU/Memory metadata once per unique VM location.
func FetchVMSKUs(ctx context.Context, client *azure.Client, resources []Resource, concurrency int) map[string]VMSKU {
	locSub := make(map[string]string)
	for _, r := range resources {
		if strings.EqualFold(r.Type, "microsoft.compute/virtualmachines") && r.SubscriptionID != "" && r.Location != "" {
			loc := strings.ToLower(r.Location)
			if _, ok := locSub[loc]; !ok {
				locSub[loc] = r.SubscriptionID
			}
		}
	}

	result := make(map[string]VMSKU)
	var mu sync.Mutex

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(concurrency)

	for loc, subID := range locSub {
		loc := loc
		subID := subID
		g.Go(func() error {
			path := fmt.Sprintf("/subscriptions/%s/providers/Microsoft.Compute/skus?api-version=2021-07-01&$filter=location%%20eq%%20'%s'", subID, loc)
			var resp skuResp
			if err := client.DoJSON(gctx, http.MethodGet, path, nil, &resp); err != nil {
				return nil
			}
			mu.Lock()
			for _, s := range resp.Value {
				if !strings.EqualFold(s.ResourceType, "virtualMachines") {
					continue
				}
				var vcpus, mem string
				for _, cap := range s.Capabilities {
					switch cap.Name {
					case "vCPUs":
						vcpus = cap.Value
					case "MemoryGB":
						mem = cap.Value
					}
				}
				for _, l := range s.Locations {
					key := strings.ToLower(l) + "|" + strings.ToLower(s.Name)
					result[key] = VMSKU{Name: s.Name, Location: l, VCPUs: vcpus, MemoryGiB: mem}
				}
			}
			mu.Unlock()
			return nil
		})
	}
	_ = g.Wait()
	return result
}

type metricsResp struct {
	Value []struct {
		Timeseries []struct {
			Data []struct {
				Average *float64 `json:"average"`
			} `json:"data"`
		} `json:"timeseries"`
	} `json:"value"`
}

// FetchStorageDetails enriches storage accounts with UsedCapacity (GiB) via Azure Monitor metrics.
func FetchStorageDetails(ctx context.Context, client *azure.Client, resources []Resource, concurrency int) map[string]StorageDetail {
	details := make(map[string]StorageDetail)
	var mu sync.Mutex

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(concurrency)

	for _, r := range resources {
		if !strings.EqualFold(r.Type, "microsoft.storage/storageaccounts") || r.ID == "" {
			continue
		}
		resID := r.ID
		g.Go(func() error {
			path := fmt.Sprintf("%s/providers/Microsoft.Insights/metrics?api-version=2023-10-01&metricnames=UsedCapacity&aggregation=Average", resID)
			var resp metricsResp
			if err := client.DoJSON(gctx, http.MethodGet, path, nil, &resp); err != nil {
				return nil
			}
			var usedBytes float64
			for _, m := range resp.Value {
				for _, ts := range m.Timeseries {
					for i := len(ts.Data) - 1; i >= 0; i-- {
						if ts.Data[i].Average != nil {
							usedBytes = *ts.Data[i].Average
							break
						}
					}
				}
			}
			mu.Lock()
			details[strings.ToLower(resID)] = StorageDetail{
				UsedCapacityGiB: usedBytes / (1024 * 1024 * 1024),
			}
			mu.Unlock()
			return nil
		})
	}
	_ = g.Wait()
	return details
}

func cellStr(row []any, idx map[string]int, col string) string {
	i, ok := idx[col]
	if !ok || i >= len(row) || row[i] == nil {
		return ""
	}
	return fmt.Sprint(row[i])
}
