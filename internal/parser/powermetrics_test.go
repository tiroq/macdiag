package parser_test

import (
	"os"
	"testing"

	"github.com/tiroq/macdiag/internal/parser"
)

func TestParsePowerMetrics(t *testing.T) {
	data, err := os.ReadFile("../../testdata/parser/powermetrics/basic.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, err := parser.ParsePowerMetrics(data)
	if err != nil {
		t.Fatalf("ParsePowerMetrics error: %v", err)
	}
	if got.CPUTempC == nil {
		t.Fatal("expected CPUTempC to be set")
	}
	if *got.CPUTempC != 65.30 {
		t.Errorf("CPUTempC: got %f, want 65.30", *got.CPUTempC)
	}
	if got.PackagePowerW != 8.50 {
		t.Errorf("PackagePowerW: got %f, want 8.50", got.PackagePowerW)
	}
	if got.CPUPowerW != 4.20 {
		t.Errorf("CPUPowerW: got %f, want 4.20", got.CPUPowerW)
	}
}
