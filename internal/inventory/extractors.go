package inventory

import (
	"fmt"
	"strings"

	"github.com/mace-ltd/azure-resource-inventory-go/internal/extract"
)

func buildRegistry() map[string]TypeExtractor {
	return map[string]TypeExtractor{
		"microsoft.compute/virtualmachines": {
			SheetName: "Virtual Machines",
			Columns:   append(append([]string{}, baseColumns...), "VM Size", "vCPUs", "Memory (GiB)", "OS Type", "OS Offer", "Power/Provisioning State", "Availability Zone"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				vmSize := strProp(mapProp(r.Properties, "hardwareProfile"), "vmSize")
				skuKey := strings.ToLower(r.Location) + "|" + strings.ToLower(vmSize)
				var vcpus, mem string
				if data != nil {
					if sku, ok := data.VMSKUs[skuKey]; ok {
						vcpus = sku.VCPUs
						mem = sku.MemoryGiB
					}
				}
				osType := strProp(mapProp(mapProp(r.Properties, "storageProfile"), "osDisk"), "osType")
				osOffer := strProp(mapProp(mapProp(r.Properties, "storageProfile"), "imageReference"), "offer")
				state := strProp(r.Properties, "provisioningState")
				zone := strProp(mapProp(r.Properties, "extended"), "instanceView")
				if zone == "" {
					zone = strProp(r.Properties, "availabilitySet")
				}
				return []any{subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID, vmSize, vcpus, mem, osType, osOffer, state, lastSegment(zone)}
			},
		},
		"microsoft.compute/virtualmachinescalesets": {
			SheetName: "VM Scale Sets",
			Columns:   append(append([]string{}, baseColumns...), "SKU", "Capacity", "Upgrade Policy", "Provisioning State"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					strProp(r.SKU, "name"), strProp(r.SKU, "capacity"),
					strProp(mapProp(r.Properties, "upgradePolicy"), "mode"),
					strProp(r.Properties, "provisioningState"),
				}
			},
		},
		"microsoft.compute/disks": {
			SheetName: "Disks",
			Columns:   append(append([]string{}, baseColumns...), "SKU", "Size (GiB)", "Disk State", "OS Type", "Attached To"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					strProp(r.SKU, "name"), strProp(r.Properties, "diskSizeGB"),
					strProp(r.Properties, "diskState"), strProp(r.Properties, "osType"),
					lastSegment(r.ManagedBy),
				}
			},
		},
		"microsoft.compute/availabilitysets": {
			SheetName: "Availability Sets",
			Columns:   append(append([]string{}, baseColumns...), "SKU", "Fault Domains", "Update Domains"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					strProp(r.SKU, "name"), strProp(r.Properties, "platformFaultDomainCount"), strProp(r.Properties, "platformUpdateDomainCount"),
				}
			},
		},
		"microsoft.storage/storageaccounts": {
			SheetName: "Storage Accounts",
			Columns:   append(append([]string{}, baseColumns...), "Kind", "SKU", "Access Tier", "HTTPS Only", "Min TLS", "Public Access", "Used Capacity (GiB)"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				var usedGiB string
				if data != nil {
					if sd, ok := data.StorageDetails[strings.ToLower(r.ID)]; ok && sd.UsedCapacityGiB > 0 {
						usedGiB = fmt.Sprintf("%.2f", sd.UsedCapacityGiB)
					}
				}
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					r.Kind, strProp(r.SKU, "name"), strProp(r.Properties, "accessTier"),
					boolProp(r.Properties, "supportsHttpsTrafficOnly"),
					strProp(r.Properties, "minimumTlsVersion"),
					strProp(r.Properties, "publicNetworkAccess"),
					usedGiB,
				}
			},
		},
		"microsoft.network/virtualnetworks": {
			SheetName: "Virtual Networks",
			Columns:   append(append([]string{}, baseColumns...), "Address Space", "DNS Servers", "Subnets", "Peerings", "DDoS Protection"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				prefixes := strSliceProp(mapProp(r.Properties, "addressSpace"), "addressPrefixes")
				dns := strSliceProp(mapProp(r.Properties, "dhcpOptions"), "dnsServers")
				subnets := sliceProp(r.Properties, "subnets")
				peerings := sliceProp(r.Properties, "virtualNetworkPeerings")
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					strings.Join(prefixes, ", "), strings.Join(dns, ", "),
					len(subnets), len(peerings), boolProp(r.Properties, "enableDdosProtection"),
				}
			},
		},
		"microsoft.network/networksecuritygroups": {
			SheetName: "NSGs",
			Columns:   append(append([]string{}, baseColumns...), "Security Rules", "Subnets", "NICs"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					len(sliceProp(r.Properties, "securityRules")),
					len(sliceProp(r.Properties, "subnets")),
					len(sliceProp(r.Properties, "networkInterfaces")),
				}
			},
		},
		"microsoft.network/publicipaddresses": {
			SheetName: "Public IPs",
			Columns:   append(append([]string{}, baseColumns...), "SKU", "IP Address", "Allocation", "Version"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					strProp(r.SKU, "name"), strProp(r.Properties, "ipAddress"),
					strProp(r.Properties, "publicIPAllocationMethod"), strProp(r.Properties, "publicIPAddressVersion"),
				}
			},
		},
		"microsoft.network/loadbalancers": {
			SheetName: "Load Balancers",
			Columns:   append(append([]string{}, baseColumns...), "SKU", "Frontend IPs", "Backend Pools", "Rules"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					strProp(r.SKU, "name"),
					len(sliceProp(r.Properties, "frontendIPConfigurations")),
					len(sliceProp(r.Properties, "backendAddressPools")),
					len(sliceProp(r.Properties, "loadBalancingRules")),
				}
			},
		},
		"microsoft.network/applicationgateways": {
			SheetName: "App Gateways",
			Columns:   append(append([]string{}, baseColumns...), "SKU", "Tier", "Capacity", "Operational State"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				sku := mapProp(r.Properties, "sku")
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					strProp(sku, "name"), strProp(sku, "tier"), strProp(sku, "capacity"),
					strProp(r.Properties, "operationalState"),
				}
			},
		},
		"microsoft.network/azurefirewalls": {
			SheetName: "Azure Firewalls",
			Columns:   append(append([]string{}, baseColumns...), "SKU Tier", "Threat Intel Mode", "Firewall Policy"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					strProp(mapProp(r.Properties, "sku"), "tier"),
					strProp(r.Properties, "threatIntelMode"),
					lastSegment(strProp(mapProp(r.Properties, "firewallPolicy"), "id")),
				}
			},
		},
		"microsoft.network/privateendpoints": {
			SheetName: "Private Endpoints",
			Columns:   append(append([]string{}, baseColumns...), "Subnet", "Provisioning State"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					lastSegment(strProp(mapProp(r.Properties, "subnet"), "id")),
					strProp(r.Properties, "provisioningState"),
				}
			},
		},
		"microsoft.network/networkinterfaces": {
			SheetName: "Network Interfaces",
			Columns:   append(append([]string{}, baseColumns...), "Private IP", "Accelerated Networking", "VM"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				var privIP string
				ipCfgs := sliceProp(r.Properties, "ipConfigurations")
				if len(ipCfgs) > 0 {
					if m, ok := ipCfgs[0].(map[string]any); ok {
						privIP = strProp(mapProp(m, "properties"), "privateIPAddress")
					}
				}
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					privIP, boolProp(r.Properties, "enableAcceleratedNetworking"),
					lastSegment(strProp(mapProp(r.Properties, "virtualMachine"), "id")),
				}
			},
		},
		"microsoft.keyvault/vaults": {
			SheetName: "Key Vaults",
			Columns:   append(append([]string{}, baseColumns...), "SKU", "RBAC Enabled", "Soft Delete", "Purge Protection", "Public Access"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					strProp(mapProp(r.Properties, "sku"), "name"),
					boolProp(r.Properties, "enableRbacAuthorization"),
					boolProp(r.Properties, "enableSoftDelete"),
					boolProp(r.Properties, "enablePurgeProtection"),
					strProp(r.Properties, "publicNetworkAccess"),
				}
			},
		},
		"microsoft.sql/servers": {
			SheetName: "SQL Servers",
			Columns:   append(append([]string{}, baseColumns...), "Version", "FQDN", "Min TLS", "Public Access"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					strProp(r.Properties, "version"),
					strProp(r.Properties, "fullyQualifiedDomainName"),
					strProp(r.Properties, "minimalTlsVersion"),
					strProp(r.Properties, "publicNetworkAccess"),
				}
			},
		},
		"microsoft.sql/servers/databases": {
			SheetName: "SQL Databases",
			Columns:   append(append([]string{}, baseColumns...), "SKU", "Tier", "Status", "Max Size (Bytes)"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					strProp(r.SKU, "name"), strProp(r.SKU, "tier"),
					strProp(r.Properties, "status"), strProp(r.Properties, "maxSizeBytes"),
				}
			},
		},
		"microsoft.web/sites": {
			SheetName: "App Services",
			Columns:   append(append([]string{}, baseColumns...), "Kind", "State", "Default Hostname", "HTTPS Only"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					r.Kind, strProp(r.Properties, "state"),
					strProp(r.Properties, "defaultHostName"), boolProp(r.Properties, "httpsOnly"),
				}
			},
		},
		"microsoft.web/serverfarms": {
			SheetName: "App Service Plans",
			Columns:   append(append([]string{}, baseColumns...), "Kind", "SKU", "Tier", "Workers"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					r.Kind, strProp(r.SKU, "name"), strProp(r.SKU, "tier"), strProp(r.SKU, "capacity"),
				}
			},
		},
		"microsoft.containerservice/managedclusters": {
			SheetName: "AKS Clusters",
			Columns:   append(append([]string{}, baseColumns...), "Kubernetes Version", "SKU", "Node Resource Group", "FQDN"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					strProp(r.Properties, "kubernetesVersion"), strProp(r.SKU, "tier"),
					strProp(r.Properties, "nodeResourceGroup"), strProp(r.Properties, "fqdn"),
				}
			},
		},
		"microsoft.containerregistry/registries": {
			SheetName: "Container Registries",
			Columns:   append(append([]string{}, baseColumns...), "SKU", "Login Server", "Admin Enabled", "Public Access"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					strProp(r.SKU, "name"), strProp(r.Properties, "loginServer"),
					boolProp(r.Properties, "adminUserEnabled"), strProp(r.Properties, "publicNetworkAccess"),
				}
			},
		},
		"microsoft.operationalinsights/workspaces": {
			SheetName: "Log Analytics",
			Columns:   append(append([]string{}, baseColumns...), "SKU", "Retention (Days)", "Provisioning State"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					strProp(mapProp(r.Properties, "sku"), "name"),
					strProp(r.Properties, "retentionInDays"),
					strProp(r.Properties, "provisioningState"),
				}
			},
		},
		"microsoft.recoveryservices/vaults": {
			SheetName: "Recovery Vaults",
			Columns:   append(append([]string{}, baseColumns...), "SKU", "Public Access", "Provisioning State"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					strProp(r.SKU, "name"), strProp(r.Properties, "publicNetworkAccess"),
					strProp(r.Properties, "provisioningState"),
				}
			},
		},
		"microsoft.databricks/workspaces": {
			SheetName: "Databricks",
			Columns:   append(append([]string{}, baseColumns...), "SKU", "Workspace URL", "Managed RG"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					strProp(r.SKU, "name"), strProp(r.Properties, "workspaceUrl"),
					lastSegment(strProp(r.Properties, "managedResourceGroupId")),
				}
			},
		},
		"microsoft.managedidentity/userassignedidentities": {
			SheetName: "Managed Identities",
			Columns:   append(append([]string{}, baseColumns...), "Client ID", "Principal ID"),
			Extract: func(r extract.Resource, data *extract.InventoryData) []any {
				return []any{
					subDisplayName(r.SubscriptionID, data), r.ResourceGroup, r.Name, r.Location, r.ID,
					strProp(r.Properties, "clientId"), strProp(r.Properties, "principalId"),
				}
			},
		},
	}
}

func extractGeneric(r extract.Resource, data *extract.InventoryData) []any {
	return []any{
		subDisplayName(r.SubscriptionID, data),
		r.ResourceGroup,
		r.Name,
		r.Location,
		r.ID,
		r.Type,
		r.Kind,
		strProp(r.SKU, "name"),
		strProp(r.Properties, "provisioningState"),
	}
}
