package parser_test

import (
	"os"
	"testing"

	"github.com/tiroq/macdiag/internal/parser"
)

func TestParseVMStat(t *testing.T) {
	data, err := os.ReadFile("../../testdata/parser/vmstat/basic.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, err := parser.ParseVMStat(data)
	if err != nil {
		t.Fatalf("ParseVMStat error: %v", err)
	}
	if got.PagesFree != 51234 {
		t.Errorf("PagesFree: got %d, want 51234", got.PagesFree)
	}
	if got.PagesActive != 876543 {
		t.Errorf("PagesActive: got %d, want 876543", got.PagesActive)
	}
	if got.PagesCompressed != 123456 {
		t.Errorf("PagesCompressed: got %d, want 123456", got.PagesCompressed)
	}
	if got.FreeBytes == 0 {
		t.Error("FreeBytes should not be zero")
	}
	if got.TotalBytes == 0 {
		t.Error("TotalBytes should not be zero")
	}
}
