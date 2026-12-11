package extract

// Subscription represents an Azure subscription.
type Subscription struct {
	ID             string `json:"subscriptionId"`
	DisplayName    string `json:"displayName"`
	State          string `json:"state"`
	TenantID       string `json:"tenantId"`
	SpendingLimit  string `json:"spendingLimit"`
	QuotaID        string `json:"quotaId"`
}

// Resource represents a generic ARM resource returned by Azure Resource Graph.
type Resource struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Type           string            `json:"type"`
	TenantID       string            `json:"tenantId"`
	Kind           string            `json:"kind"`
	Location       string            `json:"location"`
	ResourceGroup  string            `json:"resourceGroup"`
	SubscriptionID string            `json:"subscriptionId"`
	ManagedBy      string            `json:"managedBy"`
	SKU            map[string]any    `json:"sku"`
	Plan           map[string]any    `json:"plan"`
	Tags           map[string]string `json:"tags"`
	Properties     map[string]any    `json:"properties"`
	Identity       map[string]any    `json:"identity"`
}

// ResourceContainer represents a subscription or resource group from ARG resourcecontainers.
type ResourceContainer struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Type           string            `json:"type"`
	Location       string            `json:"location"`
	ResourceGroup  string            `json:"resourceGroup"`
	SubscriptionID string            `json:"subscriptionId"`
	Tags           map[string]string `json:"tags"`
	Properties     map[string]any    `json:"properties"`
}

// Advisory represents a projected Azure Advisor recommendation.
type Advisory struct {
	SubscriptionID string `json:"subscriptionId"`
	ResourceGroup  string `json:"resourceGroup"`
	Category       string `json:"category"`
	Impact         string `json:"impact"`
	ImpactedValue  string `json:"impactedValue"`
	Problem        string `json:"problem"`
	Solution       string `json:"solution"`
}

// SecurityAssessment represents a projected Defender for Cloud security assessment.
type SecurityAssessment struct {
	SubscriptionID string `json:"subscriptionId"`
	ResourceGroup  string `json:"resourceGroup"`
	DisplayName    string `json:"displayName"`
	Status         string `json:"status"`
	Severity       string `json:"severity"`
	ResourceID     string `json:"resourceId"`
}

// PolicyItem represents a projected Azure Policy compliance state.
type PolicyItem struct {
	SubscriptionID       string `json:"subscriptionId"`
	ResourceGroup        string `json:"resourceGroup"`
	PolicyDefinitionName string `json:"policyDefinitionName"`
	PolicyAssignmentName string `json:"policyAssignmentName"`
	ComplianceState      string `json:"complianceState"`
	ResourceID           string `json:"resourceId"`
}

// CostItem represents aggregated cost by subscription, resource group, and service.
type CostItem struct {
	SubscriptionID   string
	SubscriptionName string
	ResourceGroup    string
	ServiceName      string
	Cost             float64
	Currency         string
}

// VMQuota represents Compute usage/limit for a subscription and location.
type VMQuota struct {
	SubscriptionID   string
	SubscriptionName string
	Location         string
	Name             string
	CurrentValue     int64
	Limit            int64
	UsagePercent     float64
}

// VMSKU represents VM size capabilities (vCPU and Memory GiB).
type VMSKU struct {
	Name      string
	Location  string
	VCPUs     string
	MemoryGiB string
}

// StorageDetail holds enriched UsedCapacity and service properties for a storage account.
type StorageDetail struct {
	UsedCapacityGiB float64
	BlobVersioning  string
	SoftDeleteDays  string
}

// InventoryData aggregates all extracted Azure metadata.
type InventoryData struct {
	TenantID            string
	Subscriptions       []Subscription
	SubscriptionNames   map[string]string
	Resources           []Resource
	ResourceContainers  []ResourceContainer
	Advisories          []Advisory
	SecurityAssessments []SecurityAssessment
	Policies            []PolicyItem
	BackupItems         []Resource
	Costs               []CostItem
	VMQuotas            []VMQuota
	VMSKUs              map[string]VMSKU // key: "<location>|<skuName>"
	StorageDetails      map[string]StorageDetail // key: lowercased resource ID
}
