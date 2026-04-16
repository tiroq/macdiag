package parser_test

import (
	"os"
	"testing"

	"github.com/tiroq/macdiag/internal/parser"
)

func TestParseMemoryPressureNormal(t *testing.T) {
	data, err := os.ReadFile("../../testdata/parser/memory_pressure/normal.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, err := parser.ParseMemoryPressure(data)
	if err != nil {
		t.Fatalf("ParseMemoryPressure error: %v", err)
	}
	if got.Level != "normal" {
		t.Errorf("Level: got %q, want %q", got.Level, "normal")
	}
	if got.Score != 0 {
		t.Errorf("Score: got %d, want 0", got.Score)
	}
}

func TestParseMemoryPressureWarn(t *testing.T) {
	data, err := os.ReadFile("../../testdata/parser/memory_pressure/warn.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, err := parser.ParseMemoryPressure(data)
	if err != nil {
		t.Fatalf("ParseMemoryPressure error: %v", err)
	}
	if got.Level != "warn" {
		t.Errorf("Level: got %q, want %q", got.Level, "warn")
	}
	if got.Score != 55 {
		t.Errorf("Score: got %d, want 55", got.Score)
	}
}

func TestParseMemoryPressureCritical(t *testing.T) {
	data, err := os.ReadFile("../../testdata/parser/memory_pressure/critical.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, err := parser.ParseMemoryPressure(data)
	if err != nil {
		t.Fatalf("ParseMemoryPressure error: %v", err)
	}
	if got.Level != "critical" {
		t.Errorf("Level: got %q, want %q", got.Level, "critical")
	}
}
