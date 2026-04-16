package parser_test

import (
	"os"
	"testing"

	"github.com/tiroq/macdiag/internal/parser"
)

func TestParseTop(t *testing.T) {
	data, err := os.ReadFile("../../testdata/parser/top/basic.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, err := parser.ParseTop(data)
	if err != nil {
		t.Fatalf("ParseTop error: %v", err)
	}
	if len(got.Processes) == 0 {
		t.Fatal("expected at least one process")
	}
	// First process should be WebContent with PID 12345
	first := got.Processes[0]
	if first.PID != 12345 {
		t.Errorf("PID: got %d, want 12345", first.PID)
	}
	if first.CPUPercent != 45.2 {
		t.Errorf("CPUPercent: got %f, want 45.2", first.CPUPercent)
	}
}

func TestParseTopEmpty(t *testing.T) {
	got, err := parser.ParseTop([]byte("Processes: 0 total\n"))
	if err != nil {
		t.Fatalf("ParseTop error: %v", err)
	}
	if len(got.Processes) != 0 {
		t.Errorf("expected 0 processes, got %d", len(got.Processes))
	}
}
