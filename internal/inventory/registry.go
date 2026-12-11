package inventory

import (
	"fmt"
	"sort"
	"strings"

	"github.com/mace-ltd/azure-resource-inventory-go/internal/extract"
)

// SheetTable represents a single resource-type worksheet in the Excel workbook.
type SheetTable struct {
	Name    string
	Columns []string
	Rows    [][]any
}

// TypeExtractor extracts columns and rows for a specific ARM resource type.
type TypeExtractor struct {
	SheetName string
	Columns   []string
	Extract   func(r extract.Resource, data *extract.InventoryData) []any
}

var baseColumns = []string{"Subscription", "Resource Group", "Name", "Location", "Resource ID"}

// Process transforms extracted InventoryData into sorted, Excel-ready SheetTables.
func Process(data *extract.InventoryData, includeTags bool) []SheetTable {
	registry := buildRegistry()
	grouped := make(map[string][]extract.Resource)
	for _, r := range data.Resources {
		key := strings.ToLower(r.Type)
		grouped[key] = append(grouped[key], r)
	}

	var tables []SheetTable
	usedNames := map[string]struct{}{
		"overview":        {},
		"subscriptions":   {},
		"quotas":          {},
		"advisor":         {},
		"security center": {},
		"policy":          {},
		"costs":           {},
	}

	// Process deterministic sorted resource types
	types := make([]string, 0, len(grouped))
	for t := range grouped {
		types = append(types, t)
	}
	sort.Strings(types)

	for _, resType := range types {
		items := grouped[resType]
		sort.Slice(items, func(i, j int) bool {
			if items[i].SubscriptionID != items[j].SubscriptionID {
				return items[i].SubscriptionID < items[j].SubscriptionID
			}
			if items[i].ResourceGroup != items[j].ResourceGroup {
				return items[i].ResourceGroup < items[j].ResourceGroup
			}
			return items[i].Name < items[j].Name
		})

		ext, ok := registry[resType]
		var rawName string
		var cols []string
		var extractor func(extract.Resource, *extract.InventoryData) []any
		if ok {
			rawName = ext.SheetName
			cols = append([]string{}, ext.Columns...)
			extractor = ext.Extract
		} else {
			rawName = fallbackSheetName(resType)
			cols = append([]string{}, baseColumns...)
			cols = append(cols, "Type", "Kind", "SKU", "Provisioning State")
			extractor = extractGeneric
		}

		sheetName := uniqueSheetName(rawName, usedNames)
		if includeTags {
			cols = append(cols, "Tag Name", "Tag Value")
		}

		var rows [][]any
		for _, r := range items {
			row := extractor(r, data)
			if !includeTags {
				rows = append(rows, row)
				continue
			}
			if len(r.Tags) == 0 {
				expanded := append(append([]any{}, row...), "", "")
				rows = append(rows, expanded)
				continue
			}
			tagKeys := make([]string, 0, len(r.Tags))
			for k := range r.Tags {
				tagKeys = append(tagKeys, k)
			}
			sort.Strings(tagKeys)
			for _, k := range tagKeys {
				expanded := append(append([]any{}, row...), k, r.Tags[k])
				rows = append(rows, expanded)
			}
		}

		tables = append(tables, SheetTable{
			Name:    sheetName,
			Columns: cols,
			Rows:    rows,
		})

		// Special case: extract Subnets table from Virtual Networks
		if resType == "microsoft.network/virtualnetworks" {
			if subnetTable := extractSubnetsTable(items, data, usedNames, includeTags); len(subnetTable.Rows) > 0 {
				tables = append(tables, subnetTable)
			}
		}
	}

	sort.Slice(tables, func(i, j int) bool {
		return tables[i].Name < tables[j].Name
	})
	return tables
}

func extractSubnetsTable(vnets []extract.Resource, data *extract.InventoryData, usedNames map[string]struct{}, includeTags bool) SheetTable {
	cols := []string{"Subscription", "Resource Group", "VNet", "Subnet", "Address Prefix", "NSG", "Route Table", "Private Endpoint Policy"}
	if includeTags {
		cols = append(cols, "Tag Name", "Tag Value")
	}
	var rows [][]any
	for _, v := range vnets {
		subName := subDisplayName(v.SubscriptionID, data)
		subnets := sliceProp(v.Properties, "subnets")
		for _, sn := range subnets {
			m, ok := sn.(map[string]any)
			if !ok {
				continue
			}
			props := mapProp(m, "properties")
			prefix := strProp(props, "addressPrefix")
			if prefix == "" {
				prefixes := strSliceProp(props, "addressPrefixes")
				prefix = strings.Join(prefixes, ", ")
			}
			nsg := lastSegment(strProp(mapProp(props, "networkSecurityGroup"), "id"))
			rt := lastSegment(strProp(mapProp(props, "routeTable"), "id"))
			pePolicy := strProp(props, "privateEndpointNetworkPolicies")
			row := []any{subName, v.ResourceGroup, v.Name, strProp(m, "name"), prefix, nsg, rt, pePolicy}
			if includeTags {
				row = append(row, "", "")
			}
			rows = append(rows, row)
		}
	}
	return SheetTable{
		Name:    uniqueSheetName("Subnets", usedNames),
		Columns: cols,
		Rows:    rows,
	}
}

func fallbackSheetName(resType string) string {
	parts := strings.Split(resType, "/")
	if len(parts) >= 2 {
		return parts[len(parts)-1]
	}
	return resType
}

var invalidSheetChars = strings.NewReplacer(
	"[", "", "]", "", "*", "", "?", "", "/", "-", "\\", "-", ":", "-",
)

func uniqueSheetName(raw string, used map[string]struct{}) string {
	clean := strings.TrimSpace(invalidSheetChars.Replace(raw))
	if clean == "" {
		clean = "Resource"
	}
	if len(clean) > 31 {
		clean = clean[:31]
	}
	candidate := clean
	idx := 2
	for {
		lower := strings.ToLower(candidate)
		if _, exists := used[lower]; !exists {
			used[lower] = struct{}{}
			return candidate
		}
		suffix := fmt.Sprintf("_%d", idx)
		maxBase := 31 - len(suffix)
		base := clean
		if len(base) > maxBase {
			base = base[:maxBase]
		}
		candidate = base + suffix
		idx++
	}
}

func subDisplayName(subID string, data *extract.InventoryData) string {
	if data != nil && data.SubscriptionNames != nil {
		if name, ok := data.SubscriptionNames[strings.ToLower(subID)]; ok && name != "" {
			return name
		}
	}
	return subID
}

func mapProp(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	v, ok := m[key]
	if !ok || v == nil {
		return nil
	}
	sub, _ := v.(map[string]any)
	return sub
}

func sliceProp(m map[string]any, key string) []any {
	if m == nil {
		return nil
	}
	v, ok := m[key]
	if !ok || v == nil {
		return nil
	}
	s, _ := v.([]any)
	return s
}

func strProp(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func boolProp(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func strSliceProp(m map[string]any, key string) []string {
	raw := sliceProp(m, key)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if item != nil {
			out = append(out, fmt.Sprint(item))
		}
	}
	return out
}

func lastSegment(id string) string {
	if id == "" {
		return ""
	}
	parts := strings.Split(strings.TrimRight(id, "/"), "/")
	return parts[len(parts)-1]
}
