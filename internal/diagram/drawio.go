package diagram

import (
	"encoding/xml"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/mace-ltd/azure-resource-inventory-go/internal/extract"
)

type mxFile struct {
	XMLName  xml.Name    `xml:"mxfile"`
	Host     string      `xml:"host,attr"`
	Agent    string      `xml:"agent,attr"`
	Diagrams []mxDiagram `xml:"diagram"`
}

type mxDiagram struct {
	ID    string       `xml:"id,attr"`
	Name  string       `xml:"name,attr"`
	Model mxGraphModel `xml:"mxGraphModel"`
}

type mxGraphModel struct {
	Root mxRoot `xml:"root"`
}

type mxRoot struct {
	Cells []mxCell `xml:"mxCell"`
}

type mxCell struct {
	ID       string      `xml:"id,attr"`
	Value    string      `xml:"value,attr,omitempty"`
	Style    string      `xml:"style,attr,omitempty"`
	Vertex   string      `xml:"vertex,attr,omitempty"`
	Edge     string      `xml:"edge,attr,omitempty"`
	Source   string      `xml:"source,attr,omitempty"`
	Target   string      `xml:"target,attr,omitempty"`
	Parent   string      `xml:"parent,attr,omitempty"`
	Geometry *mxGeometry `xml:"mxGeometry,omitempty"`
}

type mxGeometry struct {
	X        int    `xml:"x,attr,omitempty"`
	Y        int    `xml:"y,attr,omitempty"`
	Width    int    `xml:"width,attr,omitempty"`
	Height   int    `xml:"height,attr,omitempty"`
	Relative string `xml:"relative,attr,omitempty"`
	As       string `xml:"as,attr"`
}

// BuildDrawIO generates a two-page Draw.io XML diagram (Organization + Network Topology).
func BuildDrawIO(outputPath string, data *extract.InventoryData, fullEnvironment bool) error {
	orgDiagram := buildOrganizationDiagram(data)
	netDiagram := buildNetworkDiagram(data, fullEnvironment)

	doc := mxFile{
		Host:     "ari-go",
		Agent:    "azure-resource-inventory-go",
		Diagrams: []mxDiagram{orgDiagram, netDiagram},
	}

	raw, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal drawio XML: %w", err)
	}
	content := append([]byte(xml.Header), raw...)
	if err := os.WriteFile(outputPath, content, 0o644); err != nil {
		return fmt.Errorf("write drawio %q: %w", outputPath, err)
	}
	return nil
}

func buildOrganizationDiagram(data *extract.InventoryData) mxDiagram {
	cells := []mxCell{
		{ID: "0"},
		{ID: "1", Parent: "0"},
	}

	tenantLabel := "Azure Tenant"
	if data.TenantID != "" {
		tenantLabel = "Tenant: " + data.TenantID
	}
	cells = append(cells, mxCell{
		ID:     "tenant",
		Value:  tenantLabel,
		Style:  "rounded=1;whiteSpace=wrap;html=1;fillColor=#0078D4;fontColor=#ffffff;fontStyle=1;",
		Vertex: "1",
		Parent: "1",
		Geometry: &mxGeometry{
			X: 40, Y: 20, Width: 320, Height: 50, As: "geometry",
		},
	})

	rgCounts := make(map[string]int)
	for _, r := range data.Resources {
		key := strings.ToLower(r.SubscriptionID) + "|" + strings.ToLower(r.ResourceGroup)
		rgCounts[key]++
	}

	subRGs := make(map[string][]string)
	seenRG := make(map[string]struct{})
	for _, rc := range data.ResourceContainers {
		if strings.EqualFold(rc.Type, "microsoft.resources/subscriptions/resourcegroups") {
			key := strings.ToLower(rc.SubscriptionID) + "|" + strings.ToLower(rc.Name)
			if _, ok := seenRG[key]; !ok {
				seenRG[key] = struct{}{}
				subRGs[strings.ToLower(rc.SubscriptionID)] = append(subRGs[strings.ToLower(rc.SubscriptionID)], rc.Name)
			}
		}
	}

	subs := append([]extract.Subscription{}, data.Subscriptions...)
	sort.Slice(subs, func(i, j int) bool { return subs[i].DisplayName < subs[j].DisplayName })

	x := 40
	for i, s := range subs {
		subCellID := fmt.Sprintf("sub-%d", i)
		cells = append(cells, mxCell{
			ID:     subCellID,
			Value:  fmt.Sprintf("%s\n(%s)", s.DisplayName, s.ID),
			Style:  "rounded=1;whiteSpace=wrap;html=1;fillColor=#E6F2FA;strokeColor=#0078D4;fontStyle=1;",
			Vertex: "1",
			Parent: "1",
			Geometry: &mxGeometry{
				X: x, Y: 120, Width: 240, Height: 60, As: "geometry",
			},
		})
		cells = append(cells, mxCell{
			ID:       fmt.Sprintf("edge-tenant-%d", i),
			Edge:     "1",
			Source:   "tenant",
			Target:   subCellID,
			Parent:   "1",
			Geometry: &mxGeometry{Relative: "1", As: "geometry"},
		})

		rgs := subRGs[strings.ToLower(s.ID)]
		sort.Strings(rgs)
		for j, rg := range rgs {
			rgCellID := fmt.Sprintf("rg-%d-%d", i, j)
			cnt := rgCounts[strings.ToLower(s.ID)+"|"+strings.ToLower(rg)]
			cells = append(cells, mxCell{
				ID:     rgCellID,
				Value:  fmt.Sprintf("%s (%d)", rg, cnt),
				Style:  "rounded=0;whiteSpace=wrap;html=1;fillColor=#F5F5F5;strokeColor=#666666;",
				Vertex: "1",
				Parent: "1",
				Geometry: &mxGeometry{
					X: x + 20, Y: 210 + j*45, Width: 200, Height: 34, As: "geometry",
				},
			})
		}
		x += 280
	}

	return mxDiagram{
		ID:    "org-diagram",
		Name:  "Organization",
		Model: mxGraphModel{Root: mxRoot{Cells: cells}},
	}
}

func buildNetworkDiagram(data *extract.InventoryData, fullEnvironment bool) mxDiagram {
	cells := []mxCell{
		{ID: "0"},
		{ID: "1", Parent: "0"},
	}

	type vnetNode struct {
		res      extract.Resource
		cellID   string
		peerIDs  []string
		prefixes []string
	}

	var vnets []*vnetNode
	vnetByID := make(map[string]*vnetNode)

	for _, r := range data.Resources {
		if !strings.EqualFold(r.Type, "microsoft.network/virtualnetworks") {
			continue
		}
		var peerIDs []string
		if peerings, ok := r.Properties["virtualNetworkPeerings"].([]any); ok {
			for _, p := range peerings {
				pm, _ := p.(map[string]any)
				props, _ := pm["properties"].(map[string]any)
				remote, _ := props["remoteVirtualNetwork"].(map[string]any)
				if rid, ok := remote["id"].(string); ok && rid != "" {
					peerIDs = append(peerIDs, strings.ToLower(rid))
				}
			}
		}
		if !fullEnvironment && len(peerIDs) == 0 {
			continue
		}
		var prefixes []string
		if addrSpace, ok := r.Properties["addressSpace"].(map[string]any); ok {
			if rawPfx, ok := addrSpace["addressPrefixes"].([]any); ok {
				for _, p := range rawPfx {
					prefixes = append(prefixes, fmt.Sprint(p))
				}
			}
		}
		node := &vnetNode{
			res:      r,
			cellID:   fmt.Sprintf("vnet-%d", len(vnets)),
			peerIDs:  peerIDs,
			prefixes: prefixes,
		}
		vnets = append(vnets, node)
		vnetByID[strings.ToLower(r.ID)] = node
	}

	x := 40
	for _, v := range vnets {
		subName := data.SubscriptionNames[strings.ToLower(v.res.SubscriptionID)]
		if subName == "" {
			subName = v.res.SubscriptionID
		}
		label := fmt.Sprintf("VNet: %s\n[%s]\n%s (%s)", v.res.Name, strings.Join(v.prefixes, ", "), subName, v.res.Location)
		subnets, _ := v.res.Properties["subnets"].([]any)
		vnetHeight := 80 + len(subnets)*38
		cells = append(cells, mxCell{
			ID:     v.cellID,
			Value:  label,
			Style:  "swimlane;whiteSpace=wrap;html=1;fillColor=#DAE8FC;strokeColor=#6C8EBF;startSize=55;",
			Vertex: "1",
			Parent: "1",
			Geometry: &mxGeometry{
				X: x, Y: 40, Width: 260, Height: vnetHeight, As: "geometry",
			},
		})

		for sIdx, sn := range subnets {
			sm, _ := sn.(map[string]any)
			sProps, _ := sm["properties"].(map[string]any)
			snName := fmt.Sprint(sm["name"])
			pfx, _ := sProps["addressPrefix"].(string)
			cells = append(cells, mxCell{
				ID:     fmt.Sprintf("%s-sn-%d", v.cellID, sIdx),
				Value:  fmt.Sprintf("%s (%s)", snName, pfx),
				Style:  "rounded=1;whiteSpace=wrap;html=1;fillColor=#FFFFFF;strokeColor=#6C8EBF;",
				Vertex: "1",
				Parent: v.cellID,
				Geometry: &mxGeometry{
					X: 15, Y: 65 + sIdx*34, Width: 230, Height: 28, As: "geometry",
				},
			})
		}
		x += 310
	}

	// Add VNet Peering edges
	seenEdges := make(map[string]struct{})
	edgeIdx := 0
	for _, v := range vnets {
		for _, remoteID := range v.peerIDs {
			target, ok := vnetByID[remoteID]
			if !ok {
				continue
			}
			a, b := v.cellID, target.cellID
			if a > b {
				a, b = b, a
			}
			pairKey := a + "<->" + b
			if _, exists := seenEdges[pairKey]; exists {
				continue
			}
			seenEdges[pairKey] = struct{}{}
			cells = append(cells, mxCell{
				ID:       fmt.Sprintf("peering-%d", edgeIdx),
				Value:    "VNet Peering",
				Style:    "endArrow=classic;startArrow=classic;html=1;strokeColor=#008A00;strokeWidth=2;",
				Edge:     "1",
				Source:   v.cellID,
				Target:   target.cellID,
				Parent:   "1",
				Geometry: &mxGeometry{Relative: "1", As: "geometry"},
			})
			edgeIdx++
		}
	}

	return mxDiagram{
		ID:    "net-diagram",
		Name:  "Network Topology",
		Model: mxGraphModel{Root: mxRoot{Cells: cells}},
	}
}
