package parser_test

import (
	"os"
	"testing"

	"github.com/tiroq/macdiag/internal/parser"
)

func TestParseSwapUsage(t *testing.T) {
	data, err := os.ReadFile("../../testdata/parser/swapusage/basic.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, err := parser.ParseSwapUsage(data)
	if err != nil {
		t.Fatalf("ParseSwapUsage error: %v", err)
	}
	const MB = 1024 * 1024
	if got.TotalBytes != 2048*MB {
		t.Errorf("TotalBytes: got %d, want %d", got.TotalBytes, 2048*MB)
	}
	if got.UsedBytes != 512*MB {
		t.Errorf("UsedBytes: got %d, want %d", got.UsedBytes, 512*MB)
	}
	if got.FreeBytes != 1536*MB {
		t.Errorf("FreeBytes: got %d, want %d", got.FreeBytes, 1536*MB)
	}
}

func TestParseSwapUsageError(t *testing.T) {
	_, err := parser.ParseSwapUsage([]byte("no swap info here"))
	if err == nil {
		t.Error("expected error for invalid input")
	}
}
