package parser_test

import (
	"os"
	"testing"

	"github.com/tiroq/macdiag/internal/parser"
)

func TestParseIOStat(t *testing.T) {
	data, err := os.ReadFile("../../testdata/parser/iostat/basic.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, err := parser.ParseIOStat(data)
	if err != nil {
		t.Fatalf("ParseIOStat error: %v", err)
	}
	// Last data line: 128.00 30 7.50 64.00 8 0.50 -> total MB/s = 7.50 + 0.50 = 8.00
	if got.TotalMBPerSec != 8.0 {
		t.Errorf("TotalMBPerSec: got %f, want 8.0", got.TotalMBPerSec)
	}
}
