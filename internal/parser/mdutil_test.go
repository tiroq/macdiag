package parser_test

import (
	"os"
	"testing"

	"github.com/tiroq/macdiag/internal/parser"
)

func TestParseMDUtilEnabled(t *testing.T) {
	data, err := os.ReadFile("../../testdata/parser/mdutil/enabled.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, err := parser.ParseMDUtil(data)
	if err != nil {
		t.Fatalf("ParseMDUtil error: %v", err)
	}
	if !got.Enabled {
		t.Error("expected Enabled=true")
	}
}

func TestParseMDUtilDisabled(t *testing.T) {
	data, err := os.ReadFile("../../testdata/parser/mdutil/disabled.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, err := parser.ParseMDUtil(data)
	if err != nil {
		t.Fatalf("ParseMDUtil error: %v", err)
	}
	if got.Enabled {
		t.Error("expected Enabled=false")
	}
}
