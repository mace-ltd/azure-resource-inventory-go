package extract

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/mace-ltd/azure-resource-inventory-go/internal/azure"
	"github.com/mace-ltd/azure-resource-inventory-go/internal/config"
)

const argAPIVersion = "2022-10-01"

type argRequest struct {
	Subscriptions []string   `json:"subscriptions,omitempty"`
	Query         string     `json:"query"`
	Options       argOptions `json:"options"`
}

type argOptions struct {
	Top          int    `json:"$top"`
	SkipToken    string `json:"$skipToken,omitempty"`
	ResultFormat string `json:"resultFormat"`
}

type argResponse struct {
	Data      []json.RawMessage `json:"data"`
	SkipToken string            `json:"$skipToken"`
}

// QueryARG executes a paginated Azure Resource Graph query across the provided subscription IDs (chunked <= 1000).
func QueryARG[T any](ctx context.Context, client *azure.Client, subIDs []string, kql string) ([]T, error) {
	if len(subIDs) == 0 {
		return nil, nil
	}

	var all []T
	const maxSubsPerCall = 1000
	for start := 0; start < len(subIDs); start += maxSubsPerCall {
		end := start + maxSubsPerCall
		if end > len(subIDs) {
			end = len(subIDs)
		}
		chunk := subIDs[start:end]

		skipToken := ""
		for {
			req := argRequest{
				Subscriptions: chunk,
				Query:         kql,
				Options: argOptions{
					Top:          1000,
					SkipToken:    skipToken,
					ResultFormat: "objectArray",
				},
			}
			var resp argResponse
			path := "/providers/Microsoft.ResourceGraph/resources?api-version=" + argAPIVersion
			if err := client.DoJSON(ctx, http.MethodPost, path, req, &resp); err != nil {
				return nil, fmt.Errorf("ARG query failed: %w", err)
			}

			for _, raw := range resp.Data {
				var item T
				if err := json.Unmarshal(raw, &item); err != nil {
					return nil, fmt.Errorf("unmarshal ARG row: %w", err)
				}
				all = append(all, item)
			}

			if resp.SkipToken == "" {
				break
			}
			skipToken = resp.SkipToken
		}
	}
	return all, nil
}

// BuildResourcesQuery constructs the KQL query for ARM resources with optional filters.
func BuildResourcesQuery(cfg *config.Config) string {
	var filters []string
	if cfg.ResourceGroup != "" {
		escaped := strings.ReplaceAll(cfg.ResourceGroup, "'", "''")
		filters = append(filters, fmt.Sprintf("resourceGroup =~ '%s'", escaped))
	}
	if cfg.TagKey != "" {
		escapedKey := strings.ReplaceAll(cfg.TagKey, "'", "''")
		if cfg.TagValue != "" {
			escapedVal := strings.ReplaceAll(cfg.TagValue, "'", "''")
			filters = append(filters, fmt.Sprintf("tags['%s'] =~ '%s'", escapedKey, escapedVal))
		} else {
			filters = append(filters, fmt.Sprintf("isnotempty(tags['%s'])", escapedKey))
		}
	}

	kql := "resources"
	if len(filters) > 0 {
		kql += " | where " + strings.Join(filters, " and ")
	}
	return kql
}
