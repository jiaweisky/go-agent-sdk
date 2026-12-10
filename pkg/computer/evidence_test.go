package computer

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestLedgerDeduplicates(t *testing.T) {
	ledger := NewLedger(1000)
	obs := Observation{Kind: EvidenceRead, App: "Fake", Source: "computer_observe", Text: "same text"}

	ledger.Record(obs)
	ledger.Record(obs)

	if items := ledger.Items(); len(items) != 1 {
		t.Fatalf("items = %d, want 1 after dedupe", len(items))
	}
}

func TestLedgerRedactsSecrets(t *testing.T) {
	ledger := NewLedger(1000)
	ledger.Record(Observation{Kind: EvidenceOCR, App: "Fake", Text: "password: hunter2 and token=abc123"})

	items := ledger.Items()
	if len(items) != 1 {
		t.Fatalf("items = %d", len(items))
	}
	if strings.Contains(items[0].Text, "hunter2") || strings.Contains(items[0].Text, "abc123") {
		t.Fatalf("secret leaked: %q", items[0].Text)
	}
	if !strings.Contains(items[0].Text, "[redacted]") {
		t.Fatalf("expected redaction marker: %q", items[0].Text)
	}
}

func TestLedgerCapsText(t *testing.T) {
	ledger := NewLedger(200)
	for i := 0; i < 10; i++ {
		ledger.Record(Observation{
			Kind: EvidenceRead, App: "Fake", Source: "computer_observe",
			Text: fmt.Sprintf("obs %d %s", i, strings.Repeat("x", 60)),
		})
	}

	items := ledger.Items()
	if len(items) == 0 || len(items) >= 10 {
		t.Fatalf("items = %d, want a bounded subset", len(items))
	}
	if len(ledger.Text()) > 400 {
		t.Fatalf("text length = %d, want bounded", len(ledger.Text()))
	}
}

func TestControllerRecordsEvidence(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if _, err := controller.Act(context.Background(), "n2", "press", nil); err != nil {
		t.Fatalf("Act: %v", err)
	}

	var read, action bool
	for _, obs := range controller.ledger.Items() {
		switch obs.Source {
		case "computer_observe":
			read = true
		case "computer_act":
			action = true
		}
	}

	if !read || !action {
		t.Fatalf("evidence read=%v action=%v, want both", read, action)
	}

	sources := controller.ledger.Sources()
	if sources["computer_observe"] == 0 || sources["computer_act"] == 0 {
		t.Fatalf("sources = %v", sources)
	}
}
