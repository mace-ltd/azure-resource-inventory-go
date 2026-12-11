package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/mace-ltd/azure-resource-inventory-go/internal/azure"
	"github.com/mace-ltd/azure-resource-inventory-go/internal/config"
	"github.com/mace-ltd/azure-resource-inventory-go/internal/diagram"
	"github.com/mace-ltd/azure-resource-inventory-go/internal/extract"
	"github.com/mace-ltd/azure-resource-inventory-go/internal/inventory"
	"github.com/mace-ltd/azure-resource-inventory-go/internal/report"
	"github.com/mace-ltd/azure-resource-inventory-go/internal/storage"
	"github.com/mace-ltd/azure-resource-inventory-go/internal/telemetry"
)

var version = "0.1.0-go"

func main() {
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	cfg, err := config.ParseFlags(args, os.Stdout)
	if err != nil {
		return err
	}

	ctx := context.Background()
	tel, err := telemetry.Init(ctx, telemetry.Config{
		ServiceVersion: version,
		Endpoint:       cfg.OTelEndpoint,
		Stdout:         cfg.OTelStdout,
		FilePath:       cfg.OTelFile,
	})
	if err != nil {
		return fmt.Errorf("init telemetry: %w", err)
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if sErr := tel.Shutdown(shutdownCtx); sErr != nil {
			fmt.Fprintf(os.Stderr, "warning: telemetry shutdown: %v\n", sErr)
		}
	}()

	rootCtx, rootSpan := tel.Tracer.Start(ctx, "ari.run")
	defer rootSpan.End()

	if err := os.MkdirAll(cfg.ReportDir, 0o755); err != nil {
		return fmt.Errorf("create report dir %q: %w", cfg.ReportDir, err)
	}

	cred, err := azure.NewCredential(cfg.TenantID, cfg.DeviceLogin)
	if err != nil {
		return fmt.Errorf("azure auth: %w", err)
	}
	client := azure.NewClient(cfg, cred, tel.Instruments)

	var data *extract.InventoryData
	if err := tel.RecordPhase(rootCtx, "extract", func(pCtx context.Context) error {
		var exErr error
		data, exErr = extract.ExtractAll(pCtx, client, cfg, tel)
		return exErr
	}); err != nil {
		return err
	}

	if cfg.Debug {
		fmt.Printf("[DEBUG] Extracted %d subscriptions, %d resources, %d advisories, %d security assessments, %d policies, %d costs\n",
			len(data.Subscriptions), len(data.Resources), len(data.Advisories), len(data.SecurityAssessments), len(data.Policies), len(data.Costs))
	}

	var tables []inventory.SheetTable
	if err := tel.RecordPhase(rootCtx, "process", func(pCtx context.Context) error {
		tables = inventory.Process(data, cfg.IncludeTags)
		return nil
	}); err != nil {
		return err
	}

	timestamp := time.Now().UTC().Format("20060102_150405")
	xlsxPath := filepath.Join(cfg.ReportDir, fmt.Sprintf("%s_%s.xlsx", cfg.ReportName, timestamp))
	drawioPath := filepath.Join(cfg.ReportDir, fmt.Sprintf("%s_%s.drawio", cfg.ReportName, timestamp))

	var generated []string
	if err := tel.RecordPhase(rootCtx, "excel", func(pCtx context.Context) error {
		if err := report.BuildExcel(xlsxPath, cfg, data, tables); err != nil {
			return err
		}
		generated = append(generated, xlsxPath)
		return nil
	}); err != nil {
		return err
	}

	if !cfg.SkipDiagram {
		if err := tel.RecordPhase(rootCtx, "diagram", func(pCtx context.Context) error {
			if err := diagram.BuildDrawIO(drawioPath, data, cfg.DiagramFullEnvironment); err != nil {
				return err
			}
			generated = append(generated, drawioPath)
			return nil
		}); err != nil {
			return err
		}
	}

	if cfg.StorageAccount != "" {
		if err := tel.RecordPhase(rootCtx, "upload", func(pCtx context.Context) error {
			uploaded, err := storage.UploadFiles(pCtx, cfg, cred, generated)
			if err != nil {
				return err
			}
			for _, u := range uploaded {
				fmt.Printf("Uploaded: %s/%s/%s\n", cfg.StorageAccount, cfg.StorageContainer, u)
			}
			return nil
		}); err != nil {
			return err
		}
	}

	fmt.Println("\n=== ARI-Go Performance Summary ===")
	var total time.Duration
	for _, s := range tel.Summaries() {
		total += s.Duration
		fmt.Printf("  %-10s %8s  (Heap: %.1f MiB)\n", s.Phase, s.Duration.Round(time.Millisecond), s.HeapAllocMB)
	}
	fmt.Printf("  %-10s %8s\n", "total", total.Round(time.Millisecond))
	for _, p := range generated {
		fmt.Printf("Output: %s\n", p)
	}
	return nil
}
