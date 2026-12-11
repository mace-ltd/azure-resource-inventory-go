package report

import (
	"fmt"
	"sort"
	"strings"

	"github.com/xuri/excelize/v2"

	"github.com/mace-ltd/azure-resource-inventory-go/internal/config"
	"github.com/mace-ltd/azure-resource-inventory-go/internal/extract"
	"github.com/mace-ltd/azure-resource-inventory-go/internal/inventory"
)

// BuildExcel creates a single-pass Excel workbook and saves it once to outputPath.
func BuildExcel(outputPath string, cfg *config.Config, data *extract.InventoryData, tables []inventory.SheetTable) error {
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()

	headerStyle, err := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "FFFFFF"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"1F4E78"}, Pattern: 1},
		Alignment: &excelize.Alignment{Vertical: "center"},
	})
	if err != nil {
		return fmt.Errorf("create header style: %w", err)
	}

	// Rename default Sheet1 -> Overview
	if err := f.SetSheetName("Sheet1", "Overview"); err != nil {
		return fmt.Errorf("rename Overview sheet: %w", err)
	}
	if err := buildOverviewSheet(f, cfg, data, headerStyle); err != nil {
		return fmt.Errorf("build Overview sheet: %w", err)
	}

	if err := writeSheet(f, "Subscriptions", []string{"Subscription ID", "Display Name", "State", "Tenant ID", "Quota ID", "Spending Limit"}, subscriptionRows(data), headerStyle); err != nil {
		return err
	}

	if cfg.QuotaUsage && len(data.VMQuotas) > 0 {
		if err := writeSheet(f, "Quotas", []string{"Subscription", "Subscription ID", "Location", "Quota Name", "Current", "Limit", "Usage %"}, quotaRows(data), headerStyle); err != nil {
			return err
		}
	}

	if !cfg.SkipAdvisory && len(data.Advisories) > 0 {
		if err := writeSheet(f, "Advisor", []string{"Subscription", "Resource Group", "Category", "Impact", "Impacted Resource", "Problem", "Solution"}, advisoryRows(data), headerStyle); err != nil {
			return err
		}
	}

	if cfg.SecurityCenter && len(data.SecurityAssessments) > 0 {
		if err := writeSheet(f, "Security Center", []string{"Subscription", "Resource Group", "Assessment", "Status", "Severity", "Resource ID"}, securityRows(data), headerStyle); err != nil {
			return err
		}
	}

	if !cfg.SkipPolicy && len(data.Policies) > 0 {
		if err := writeSheet(f, "Policy", []string{"Subscription", "Resource Group", "Policy Definition", "Policy Assignment", "Compliance State", "Resource ID"}, policyRows(data), headerStyle); err != nil {
			return err
		}
	}

	if cfg.IncludeCosts && len(data.Costs) > 0 {
		if err := writeSheet(f, "Costs", []string{"Subscription", "Subscription ID", "Resource Group", "Service Name", "Cost (MTD)", "Currency"}, costRows(data), headerStyle); err != nil {
			return err
		}
	}

	for _, tbl := range tables {
		if err := writeSheet(f, tbl.Name, tbl.Columns, tbl.Rows, headerStyle); err != nil {
			return fmt.Errorf("write sheet %q: %w", tbl.Name, err)
		}
	}

	if err := f.SaveAs(outputPath); err != nil {
		return fmt.Errorf("save workbook %q: %w", outputPath, err)
	}
	return nil
}

func buildOverviewSheet(f *excelize.File, cfg *config.Config, data *extract.InventoryData, headerStyle int) error {
	const sheet = "Overview"

	rgCount := 0
	for _, rc := range data.ResourceContainers {
		if strings.EqualFold(rc.Type, "microsoft.resources/subscriptions/resourcegroups") {
			rgCount++
		}
	}
	var totalCost float64
	for _, c := range data.Costs {
		totalCost += c.Cost
	}

	kpis := [][]any{
		{"Metric", "Value"},
		{"Tenant ID", data.TenantID},
		{"Subscriptions", len(data.Subscriptions)},
		{"Resource Groups", rgCount},
		{"Total Resources", len(data.Resources)},
		{"Advisories", len(data.Advisories)},
		{"Security Assessments", len(data.SecurityAssessments)},
		{"Policy States", len(data.Policies)},
		{"Month-to-Date Cost", fmt.Sprintf("%.2f", totalCost)},
	}
	for r, row := range kpis {
		for c, val := range row {
			cell, _ := excelize.CoordinatesToCellName(c+1, r+1)
			_ = f.SetCellValue(sheet, cell, val)
		}
	}
	_ = f.SetCellStyle(sheet, "A1", "B1", headerStyle)

	// Top Resource Types breakdown (D1:E...)
	typeCounts := countBy(data.Resources, func(r extract.Resource) string { return strings.ToLower(r.Type) })
	writeBreakdown(f, sheet, 4, "Resource Type", "Count", typeCounts, 15, headerStyle)

	// Top Locations breakdown (G1:H...)
	locCounts := countBy(data.Resources, func(r extract.Resource) string {
		if r.Location == "" {
			return "global"
		}
		return strings.ToLower(r.Location)
	})
	writeBreakdown(f, sheet, 7, "Location", "Count", locCounts, 15, headerStyle)

	_ = f.SetColWidth(sheet, "A", "B", 28)
	_ = f.SetColWidth(sheet, "D", "D", 44)
	_ = f.SetColWidth(sheet, "E", "E", 12)
	_ = f.SetColWidth(sheet, "G", "G", 22)
	_ = f.SetColWidth(sheet, "H", "H", 12)

	if !cfg.Lite && len(typeCounts) > 0 {
		endRow := minInt(len(typeCounts)+1, 16)
		_ = f.AddChart(sheet, "A11", &excelize.Chart{
			Type: excelize.Col,
			Series: []excelize.ChartSeries{
				{
					Name:       "Overview!$E$1",
					Categories: fmt.Sprintf("Overview!$D$2:$D$%d", endRow),
					Values:     fmt.Sprintf("Overview!$E$2:$E$%d", endRow),
				},
			},
			Title: excelize.ChartTitle{Paragraph: []excelize.RichTextRun{{Text: "Top Resource Types"}}},
		})
	}

	if !cfg.Lite && len(locCounts) > 0 {
		endRow := minInt(len(locCounts)+1, 16)
		_ = f.AddChart(sheet, "G18", &excelize.Chart{
			Type: excelize.Bar,
			Series: []excelize.ChartSeries{
				{
					Name:       "Overview!$H$1",
					Categories: fmt.Sprintf("Overview!$G$2:$G$%d", endRow),
					Values:     fmt.Sprintf("Overview!$H$2:$H$%d", endRow),
				},
			},
			Title: excelize.ChartTitle{Paragraph: []excelize.RichTextRun{{Text: "Resources by Location"}}},
		})
	}

	return nil
}

type kvCount struct {
	Key   string
	Count int
}

func countBy(resources []extract.Resource, fn func(extract.Resource) string) []kvCount {
	m := make(map[string]int)
	for _, r := range resources {
		m[fn(r)]++
	}
	out := make([]kvCount, 0, len(m))
	for k, v := range m {
		out = append(out, kvCount{Key: k, Count: v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Key < out[j].Key
	})
	return out
}

func writeBreakdown(f *excelize.File, sheet string, startCol int, h1, h2 string, items []kvCount, limit, headerStyle int) {
	c1, _ := excelize.CoordinatesToCellName(startCol, 1)
	c2, _ := excelize.CoordinatesToCellName(startCol+1, 1)
	_ = f.SetCellValue(sheet, c1, h1)
	_ = f.SetCellValue(sheet, c2, h2)
	_ = f.SetCellStyle(sheet, c1, c2, headerStyle)

	for i, item := range items {
		if i >= limit {
			break
		}
		kCell, _ := excelize.CoordinatesToCellName(startCol, i+2)
		vCell, _ := excelize.CoordinatesToCellName(startCol+1, i+2)
		_ = f.SetCellValue(sheet, kCell, item.Key)
		_ = f.SetCellValue(sheet, vCell, item.Count)
	}
}

func writeSheet(f *excelize.File, name string, cols []string, rows [][]any, headerStyle int) error {
	if _, err := f.NewSheet(name); err != nil {
		return err
	}
	if len(cols) == 0 {
		return nil
	}

	// Precompute bounded column widths from headers + first 500 rows (keeps O(1) width scan on 75k+ row sheets)
	maxWidths := make([]int, len(cols))
	for c, h := range cols {
		maxWidths[c] = len(h) + 4
	}
	sampleLimit := minInt(len(rows), 500)
	for rIdx := 0; rIdx < sampleLimit; rIdx++ {
		row := rows[rIdx]
		for cIdx := 0; cIdx < len(cols) && cIdx < len(row); cIdx++ {
			if l := len(fmt.Sprint(row[cIdx])) + 3; l > maxWidths[cIdx] {
				maxWidths[cIdx] = l
			}
		}
	}

	sw, err := f.NewStreamWriter(name)
	if err != nil {
		return fmt.Errorf("create stream writer for %q: %w", name, err)
	}

	for c, w := range maxWidths {
		if w < 12 {
			w = 12
		}
		if w > 55 {
			w = 55
		}
		if err := sw.SetColWidth(c+1, c+1, float64(w)); err != nil {
			return fmt.Errorf("set col width on %q: %w", name, err)
		}
	}

	headerRow := make([]any, len(cols))
	for c, h := range cols {
		headerRow[c] = excelize.Cell{StyleID: headerStyle, Value: h}
	}
	if err := sw.SetRow("A1", headerRow); err != nil {
		return fmt.Errorf("write header row on %q: %w", name, err)
	}

	for rIdx, row := range rows {
		cell, _ := excelize.CoordinatesToCellName(1, rIdx+2)
		if len(row) > len(cols) {
			row = row[:len(cols)]
		}
		if err := sw.SetRow(cell, row); err != nil {
			return fmt.Errorf("write row %d on %q: %w", rIdx+2, name, err)
		}
	}

	if err := sw.Flush(); err != nil {
		return fmt.Errorf("flush stream writer on %q: %w", name, err)
	}

	_ = f.SetPanes(name, &excelize.Panes{
		Freeze:      true,
		Split:       false,
		XSplit:      0,
		YSplit:      1,
		TopLeftCell: "A2",
		ActivePane:  "bottomLeft",
	})

	lastRow := len(rows) + 1
	endCell, _ := excelize.CoordinatesToCellName(len(cols), lastRow)
	_ = f.AutoFilter(name, "A1:"+endCell, nil)
	return nil
}

func subscriptionRows(data *extract.InventoryData) [][]any {
	rows := make([][]any, 0, len(data.Subscriptions))
	for _, s := range data.Subscriptions {
		rows = append(rows, []any{s.ID, s.DisplayName, s.State, s.TenantID, s.QuotaID, s.SpendingLimit})
	}
	return rows
}

func quotaRows(data *extract.InventoryData) [][]any {
	rows := make([][]any, 0, len(data.VMQuotas))
	for _, q := range data.VMQuotas {
		rows = append(rows, []any{q.SubscriptionName, q.SubscriptionID, q.Location, q.Name, q.CurrentValue, q.Limit, fmt.Sprintf("%.1f%%", q.UsagePercent)})
	}
	return rows
}

func advisoryRows(data *extract.InventoryData) [][]any {
	rows := make([][]any, 0, len(data.Advisories))
	for _, a := range data.Advisories {
		rows = append(rows, []any{
			subNameOrID(a.SubscriptionID, data),
			a.ResourceGroup,
			a.Category,
			a.Impact,
			a.ImpactedValue,
			a.Problem,
			a.Solution,
		})
	}
	return rows
}

func securityRows(data *extract.InventoryData) [][]any {
	rows := make([][]any, 0, len(data.SecurityAssessments))
	for _, s := range data.SecurityAssessments {
		rows = append(rows, []any{
			subNameOrID(s.SubscriptionID, data),
			s.ResourceGroup,
			s.DisplayName,
			s.Status,
			s.Severity,
			s.ResourceID,
		})
	}
	return rows
}

func policyRows(data *extract.InventoryData) [][]any {
	rows := make([][]any, 0, len(data.Policies))
	for _, p := range data.Policies {
		rows = append(rows, []any{
			subNameOrID(p.SubscriptionID, data),
			p.ResourceGroup,
			p.PolicyDefinitionName,
			p.PolicyAssignmentName,
			p.ComplianceState,
			p.ResourceID,
		})
	}
	return rows
}

func costRows(data *extract.InventoryData) [][]any {
	rows := make([][]any, 0, len(data.Costs))
	for _, c := range data.Costs {
		rows = append(rows, []any{c.SubscriptionName, c.SubscriptionID, c.ResourceGroup, c.ServiceName, c.Cost, c.Currency})
	}
	return rows
}

func subNameOrID(subID string, data *extract.InventoryData) string {
	if data != nil && data.SubscriptionNames != nil {
		if name, ok := data.SubscriptionNames[strings.ToLower(subID)]; ok && name != "" {
			return name
		}
	}
	return subID
}

func strVal(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
