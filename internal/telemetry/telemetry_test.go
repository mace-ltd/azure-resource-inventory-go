package telemetry

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func TestInitAndRecordPhase(t *testing.T) {
	var buf bytes.Buffer
	ctx := context.Background()

	tel, err := Init(ctx, Config{
		ServiceVersion: "test-1.0",
		Writer:         &buf,
	})
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	if err := tel.RecordPhase(ctx, "extract", func(ctx context.Context) error {
		tel.Instruments.ResourcesExtracted.Add(ctx, 42)
		return nil
	}); err != nil {
		t.Fatalf("RecordPhase failed: %v", err)
	}

	wantErr := errors.New("boom")
	if err := tel.RecordPhase(ctx, "fail_phase", func(ctx context.Context) error {
		return wantErr
	}); !errors.Is(err, wantErr) {
		t.Fatalf("expected boom error, got %v", err)
	}

	if err := tel.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}

	summaries := tel.Summaries()
	if len(summaries) != 2 {
		t.Fatalf("expected 2 phase summaries, got %d", len(summaries))
	}
	if summaries[0].Phase != "extract" || summaries[1].Phase != "fail_phase" {
		t.Errorf("unexpected phase order: %+v", summaries)
	}

	out := buf.String()
	if !strings.Contains(out, "ari.extract") {
		t.Errorf("expected exported trace span 'ari.extract' in output")
	}
	if !strings.Contains(out, "ari.phase.duration") {
		t.Errorf("expected exported metric 'ari.phase.duration' in output")
	}
}
