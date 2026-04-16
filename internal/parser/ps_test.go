package parser_test

import (
	"os"
	"testing"

	"github.com/tiroq/macdiag/internal/parser"
)

func TestParsePS(t *testing.T) {
	data, err := os.ReadFile("../../testdata/parser/ps/basic.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, err := parser.ParsePS(data)
	if err != nil {
		t.Fatalf("ParsePS error: %v", err)
	}
	if len(got.Processes) == 0 {
		t.Fatal("expected at least one process")
	}
	// First data row is root/launchd
	p := got.Processes[0]
	if p.User != "root" {
		t.Errorf("User: got %q, want %q", p.User, "root")
	}
	if p.PID != 1 {
		t.Errorf("PID: got %d, want 1", p.PID)
	}
}
