package parser_test

import (
	"os"
	"testing"

	"github.com/tiroq/macdiag/internal/parser"
)

func TestParsePMSetAC(t *testing.T) {
	data, err := os.ReadFile("../../testdata/parser/pmset/ac.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, err := parser.ParsePMSet(data)
	if err != nil {
		t.Fatalf("ParsePMSet error: %v", err)
	}
	if !got.OnAC {
		t.Error("expected OnAC=true")
	}
	if got.BatteryPct != 100 {
		t.Errorf("BatteryPct: got %f, want 100", got.BatteryPct)
	}
}

func TestParsePMSetBattery(t *testing.T) {
	data, err := os.ReadFile("../../testdata/parser/pmset/battery.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, err := parser.ParsePMSet(data)
	if err != nil {
		t.Fatalf("ParsePMSet error: %v", err)
	}
	if got.OnAC {
		t.Error("expected OnAC=false for battery power")
	}
	if got.BatteryPct != 78 {
		t.Errorf("BatteryPct: got %f, want 78", got.BatteryPct)
	}
}
