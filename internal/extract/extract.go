package extract

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"golang.org/x/sync/errgroup"

	"github.com/mace-ltd/azure-resource-inventory-go/internal/azure"
	"github.com/mace-ltd/azure-resource-inventory-go/internal/config"
	"github.com/mace-ltd/azure-resource-inventory-go/internal/telemetry"
)

// ExtractAll runs subscription discovery, concurrent ARG queries, and concurrent REST enrichment.
func ExtractAll(ctx context.Context, client *azure.Client, cfg *config.Config, tel *telemetry.Telemetry) (*InventoryData, error) {
	data := &InventoryData{
		TenantID:          cfg.TenantID,
		SubscriptionNames: make(map[string]string),
		VMSKUs:            make(map[string]VMSKU),
		StorageDetails:    make(map[string]StorageDetail),
	}

	// 1. Discover Subscriptions
	var subs []Subscription
	var err error
	if tel != nil {
		ctxSub, span := tel.Tracer.Start(ctx, "ari.extract.subscriptions")
		subs, err = DiscoverSubscriptions(ctxSub, client, cfg.SubscriptionIDs, cfg.ManagementGroup)
		span.End()
	} else {
		subs, err = DiscoverSubscriptions(ctx, client, cfg.SubscriptionIDs, cfg.ManagementGroup)
	}
	if err != nil {
		return nil, fmt.Errorf("discover subscriptions: %w", err)
	}
	data.Subscriptions = subs
	if len(subs) == 0 {
		return data, nil
	}

	subIDs := make([]string, 0, len(subs))
	for _, s := range subs {
		subIDs = append(subIDs, s.ID)
		data.SubscriptionNames[strings.ToLower(s.ID)] = s.DisplayName
		if data.TenantID == "" && s.TenantID != "" {
			data.TenantID = s.TenantID
		}
	}
	addMetric(ctx, tel, "subscriptions", len(subs))
	debugLog(cfg, "Discovered %d enabled subscriptions", len(subs))

	// 2. Pipelined concurrent ARG + REST extraction:
	//    - FetchCosts starts immediately alongside ARG (only needs subscription list / MG scope).
	//    - VM SKUs, VM Quotas, and Storage metrics launch as soon as ARG resources returns,
	//      overlapping with advisor/policy/security ARG paging.
	g, gctx := errgroup.WithContext(ctx)

	if cfg.IncludeCosts {
		g.Go(func() error {
			data.Costs = FetchCosts(gctx, client, subs, cfg.ManagementGroup, cfg.Concurrency)
			addMetric(gctx, tel, "costs", len(data.Costs))
			debugLog(cfg, "REST costs: %d rows", len(data.Costs))
			return nil
		})
	}

	g.Go(func() error {
		res, err := QueryARG[Resource](gctx, client, subIDs, BuildResourcesQuery(cfg))
		if err != nil {
			return fmt.Errorf("ARG resources: %w", err)
		}
		data.Resources = res
		addMetric(gctx, tel, "resources", len(res))
		debugLog(cfg, "ARG resources: %d", len(res))

		// Immediately start resource-dependent REST enrichment while governance ARG queries continue.
		rg, rgctx := errgroup.WithContext(gctx)
		if cfg.QuotaUsage {
			rg.Go(func() error {
				data.VMQuotas = FetchVMQuotas(rgctx, client, res, data.SubscriptionNames, cfg.Concurrency)
				addMetric(rgctx, tel, "vm_quotas", len(data.VMQuotas))
				debugLog(cfg, "REST VM quotas: %d", len(data.VMQuotas))
				return nil
			})
		}
		if !cfg.SkipVMDetails {
			rg.Go(func() error {
				data.VMSKUs = FetchVMSKUs(rgctx, client, res, cfg.Concurrency)
				debugLog(cfg, "REST VM SKUs: %d", len(data.VMSKUs))
				return nil
			})
		}
		if !cfg.SkipAPIs && !cfg.SkipVMDetails {
			rg.Go(func() error {
				data.StorageDetails = FetchStorageDetails(rgctx, client, res, cfg.Concurrency)
				debugLog(cfg, "REST storage details: %d", len(data.StorageDetails))
				return nil
			})
		}
		_ = rg.Wait()
		return nil
	})

	g.Go(func() error {
		containers, err := QueryARG[ResourceContainer](gctx, client, subIDs, "resourcecontainers")
		if err != nil {
			return fmt.Errorf("ARG resourcecontainers: %w", err)
		}
		data.ResourceContainers = containers
		addMetric(gctx, tel, "resourcecontainers", len(containers))
		debugLog(cfg, "ARG resourcecontainers: %d", len(containers))
		return nil
	})

	if !cfg.SkipAdvisory {
		g.Go(func() error {
			const q = "advisorresources | project subscriptionId, resourceGroup, category=tostring(properties.category), impact=tostring(properties.impact), impactedValue=tostring(properties.impactedValue), problem=tostring(properties.shortDescription.problem), solution=tostring(properties.shortDescription.solution)"
			adv, err := QueryARG[Advisory](gctx, client, subIDs, q)
			if err != nil {
				return fmt.Errorf("ARG advisorresources: %w", err)
			}
			data.Advisories = adv
			addMetric(gctx, tel, "advisories", len(adv))
			debugLog(cfg, "ARG advisorresources: %d", len(adv))
			return nil
		})
	}

	if cfg.SecurityCenter {
		g.Go(func() error {
			q := "securityresources | where type == 'microsoft.security/assessments'"
			if cfg.OnlyUnhealthy {
				q += " and tostring(properties.status.code) =~ 'Unhealthy'"
			}
			q += " | project subscriptionId, resourceGroup, displayName=tostring(properties.displayName), status=tostring(properties.status.code), severity=tostring(properties.metadata.severity), resourceId=tostring(properties.resourceDetails.Id)"
			sec, err := QueryARG[SecurityAssessment](gctx, client, subIDs, q)
			if err != nil {
				return fmt.Errorf("ARG securityresources: %w", err)
			}
			data.SecurityAssessments = sec
			addMetric(gctx, tel, "security_assessments", len(sec))
			debugLog(cfg, "ARG securityresources: %d", len(sec))
			return nil
		})
	}

	if !cfg.SkipPolicy {
		g.Go(func() error {
			q := "policyresources | where type == 'microsoft.policyinsights/policystates'"
			if cfg.OnlyNonCompliant {
				q += " and tostring(properties.complianceState) =~ 'NonCompliant'"
			}
			q += " | project subscriptionId, resourceGroup, policyDefinitionName=tostring(properties.policyDefinitionName), policyAssignmentName=tostring(properties.policyAssignmentName), complianceState=tostring(properties.complianceState), resourceId=tostring(properties.resourceId)"
			pol, err := QueryARG[PolicyItem](gctx, client, subIDs, q)
			if err != nil {
				return fmt.Errorf("ARG policyresources: %w", err)
			}
			data.Policies = pol
			addMetric(gctx, tel, "policies", len(pol))
			debugLog(cfg, "ARG policyresources: %d", len(pol))
			return nil
		})
	}

	g.Go(func() error {
		// Non-fatal if tenant has no backup vaults or permissions.
		bkp, err := QueryARG[Resource](gctx, client, subIDs, "recoveryservicesresources")
		if err == nil {
			data.BackupItems = bkp
			addMetric(gctx, tel, "backup_items", len(bkp))
			debugLog(cfg, "ARG recoveryservicesresources: %d", len(bkp))
		}
		return nil
	})

	if err := g.Wait(); err != nil {
		return nil, err
	}

	return data, nil
}

func debugLog(cfg *config.Config, format string, args ...any) {
	if cfg != nil && cfg.Debug {
		fmt.Printf("[DEBUG %s] %s\n", time.Now().UTC().Format("15:04:05"), fmt.Sprintf(format, args...))
	}
}

func addMetric(ctx context.Context, tel *telemetry.Telemetry, kind string, count int) {
	if tel == nil || tel.Instruments == nil || count == 0 {
		return
	}
	tel.Instruments.ResourcesExtracted.Add(ctx, int64(count), metric.WithAttributes(attribute.String("kind", kind)))
}
