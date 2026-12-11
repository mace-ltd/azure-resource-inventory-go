package extract

import (
	"context"
	"fmt"
	"strings"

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

	// 2. Concurrent Azure Resource Graph queries
	g, gctx := errgroup.WithContext(ctx)

	g.Go(func() error {
		res, err := QueryARG[Resource](gctx, client, subIDs, BuildResourcesQuery(cfg))
		if err != nil {
			return fmt.Errorf("ARG resources: %w", err)
		}
		data.Resources = res
		addMetric(gctx, tel, "resources", len(res))
		return nil
	})

	g.Go(func() error {
		containers, err := QueryARG[ResourceContainer](gctx, client, subIDs, "resourcecontainers")
		if err != nil {
			return fmt.Errorf("ARG resourcecontainers: %w", err)
		}
		data.ResourceContainers = containers
		addMetric(gctx, tel, "resourcecontainers", len(containers))
		return nil
	})

	if !cfg.SkipAdvisory {
		g.Go(func() error {
			adv, err := QueryARG[Advisory](gctx, client, subIDs, "advisorresources")
			if err != nil {
				return fmt.Errorf("ARG advisorresources: %w", err)
			}
			data.Advisories = adv
			addMetric(gctx, tel, "advisories", len(adv))
			return nil
		})
	}

	if cfg.SecurityCenter {
		g.Go(func() error {
			sec, err := QueryARG[SecurityAssessment](gctx, client, subIDs, "securityresources | where type == 'microsoft.security/assessments'")
			if err != nil {
				return fmt.Errorf("ARG securityresources: %w", err)
			}
			data.SecurityAssessments = sec
			addMetric(gctx, tel, "security_assessments", len(sec))
			return nil
		})
	}

	if !cfg.SkipPolicy {
		g.Go(func() error {
			pol, err := QueryARG[PolicyItem](gctx, client, subIDs, "policyresources | where type == 'microsoft.policyinsights/policystates'")
			if err != nil {
				return fmt.Errorf("ARG policyresources: %w", err)
			}
			data.Policies = pol
			addMetric(gctx, tel, "policies", len(pol))
			return nil
		})
	}

	g.Go(func() error {
		// Non-fatal if tenant has no backup vaults or permissions.
		bkp, err := QueryARG[Resource](gctx, client, subIDs, "recoveryservicesresources")
		if err == nil {
			data.BackupItems = bkp
			addMetric(gctx, tel, "backup_items", len(bkp))
		}
		return nil
	})

	if err := g.Wait(); err != nil {
		return nil, err
	}

	// 3. Concurrent REST Enrichment (depends on Resources/Subscriptions)
	rg, rgctx := errgroup.WithContext(ctx)

	if cfg.IncludeCosts {
		rg.Go(func() error {
			data.Costs = FetchCosts(rgctx, client, subs, cfg.Concurrency)
			addMetric(rgctx, tel, "costs", len(data.Costs))
			return nil
		})
	}

	if cfg.QuotaUsage {
		rg.Go(func() error {
			data.VMQuotas = FetchVMQuotas(rgctx, client, data.Resources, data.SubscriptionNames, cfg.Concurrency)
			addMetric(rgctx, tel, "vm_quotas", len(data.VMQuotas))
			return nil
		})
	}

	if !cfg.SkipVMDetails {
		rg.Go(func() error {
			data.VMSKUs = FetchVMSKUs(rgctx, client, data.Resources, cfg.Concurrency)
			return nil
		})
	}

	if !cfg.SkipAPIs && !cfg.SkipVMDetails {
		rg.Go(func() error {
			data.StorageDetails = FetchStorageDetails(rgctx, client, data.Resources, cfg.Concurrency)
			return nil
		})
	}

	_ = rg.Wait()
	return data, nil
}

func addMetric(ctx context.Context, tel *telemetry.Telemetry, kind string, count int) {
	if tel == nil || tel.Instruments == nil || count == 0 {
		return
	}
	tel.Instruments.ResourcesExtracted.Add(ctx, int64(count), metric.WithAttributes(attribute.String("kind", kind)))
}
