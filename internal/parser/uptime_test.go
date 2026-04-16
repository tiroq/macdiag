package parser_test

import (
	"os"
	"testing"

	"github.com/tiroq/macdiag/internal/parser"
)

func TestParseUptime(t *testing.T) {
	data, err := os.ReadFile("../../testdata/parser/uptime/basic.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, err := parser.ParseUptime(data)
	if err != nil {
		t.Fatalf("ParseUptime error: %v", err)
	}
	if got.Load1 != 1.23 {
		t.Errorf("Load1: got %f, want 1.23", got.Load1)
	}
	if got.Load5 != 2.45 {
		t.Errorf("Load5: got %f, want 2.45", got.Load5)
	}
	if got.Load15 != 3.01 {
		t.Errorf("Load15: got %f, want 3.01", got.Load15)
	}
}

func TestParseUptimeError(t *testing.T) {
	_, err := parser.ParseUptime([]byte("no useful data here"))
	if err == nil {
		t.Error("expected error for invalid input")
	}
}
