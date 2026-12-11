# Azure Resource Inventory (Go)

A high-performance Go rewrite of [microsoft/ARI](https://github.com/microsoft/ARI) designed to inventory large multi-subscription Azure tenants in **seconds to minutes** with **low memory overhead** and built-in **OpenTelemetry** instrumentation.

## Why Go?

Compared to the PowerShell implementation:
- **Zero `Start-Job` process explosion**: Uses bounded `errgroup` goroutines (`--concurrency`, default `16`) with `429`/`5xx` `Retry-After` backoff instead of spawning dozens of `pwsh.exe` child processes.
- **Single-pass Excel generation**: Uses [`excelize/v2`](https://github.com/qax-os/excelize) in memory and writes the `.xlsx` file **once**, eliminating repeated ZIP open/re-compress cycles.
- **Pure Go Draw.io XML**: Generates `Organization` and `Network Topology` `.drawio` diagrams directly via `encoding/xml`.
- **OpenTelemetry built in**: Emits per-phase spans (`ari.extract`, `ari.process`, `ari.excel`, `ari.diagram`, `ari.upload`), HTTP request duration/retry histograms, resource counters, and heap allocation gauges.

## Build & Test

```powershell
go test -v ./...
go build -o ari.exe ./cmd/ari
```

## Usage

```powershell
.\ari.exe `
  --tenant-id <TENANT_GUID> `
  --security-center `
  --include-costs `
  --quota-usage `
  --diagram-full-environment `
  --report-dir ./ari-reports
```

### Key Flags

| Flag | Default | Description |
|---|---|---|
| `--tenant-id` | `""` | Microsoft Entra tenant ID (GUID) |
| `--subscription-id` | `""` | Specific subscription ID(s), repeatable or comma-separated |
| `--management-group` | `""` | Management Group ID to scope discovery |
| `--resource-group` | `""` | Filter resources by Resource Group |
| `--include-tags` | `false` | Expand one row per resource tag |
| `--security-center` | `false` | Include Defender for Cloud security assessments |
| `--include-costs` | `false` | Include Month-to-Date Cost Management breakdown |
| `--quota-usage` | `false` | Include Compute VM quota usage |
| `--skip-advisory` | `false` | Skip Azure Advisor recommendations |
| `--skip-policy` | `false` | Skip Azure Policy compliance states |
| `--skip-diagram` | `false` | Skip `.drawio` topology generation |
| `--diagram-full-environment` | `false` | Include all VNets in `.drawio` (not only peered VNets) |
| `--lite` | `false` | Skip native Excel charts on `Overview` |
| `--storage-account` | `""` | Optional Azure Storage account for Entra OAuth upload |
| `--storage-container` | `ari-reports` | Target Blob container |
| `--concurrency` | `16` | Max concurrent Azure REST/ARG workers |
| `--otel-endpoint` | `$OTEL_EXPORTER_OTLP_ENDPOINT` | OTLP/HTTP endpoint for traces & metrics |
| `--otel-stdout` | `false` | Export OTel traces & metrics JSON to stdout |
| `--otel-file` | `""` | Write OTel traces & metrics JSON to a file |

## Attribution

Based on the Azure Resource Inventory concept and schemas from [microsoft/ARI](https://github.com/microsoft/ARI) (MIT License — see [`LICENSE`](LICENSE)).
