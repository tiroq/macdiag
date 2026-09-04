package cli

import (
	"testing"

	"github.com/tiroq/macdiag/internal/app/cleanup"
)

func TestResolveCleanOptionsRejectsMultipleLevels(t *testing.T) {
	_, err := resolveCleanOptions(cleanFlags{Safe: true, Dev: true})
	if err == nil {
		t.Fatalf("expected error for multiple levels")
	}
}

func TestResolveCleanOptionsDefaultsToSafe(t *testing.T) {
	opts, err := resolveCleanOptions(cleanFlags{})
	if err != nil {
		t.Fatalf("resolve options: %v", err)
	}
	if opts.Level != cleanup.LevelSafe {
		t.Fatalf("expected safe level, got %q", opts.Level)
	}
}

func TestResolveCleanOptionsAllMapsToAggressive(t *testing.T) {
	opts, err := resolveCleanOptions(cleanFlags{All: true})
	if err != nil {
		t.Fatalf("resolve options: %v", err)
	}
	if opts.Level != cleanup.LevelAggressive {
		t.Fatalf("expected aggressive level, got %q", opts.Level)
	}
}

func TestResolveCleanOptionsJSONRequiresAnalyze(t *testing.T) {
	_, err := resolveCleanOptions(cleanFlags{JSON: true})
	if err == nil {
		t.Fatalf("expected error for json without analyze")
	}
}

func TestResolveCleanOptionsComponentSelection(t *testing.T) {
	opts, err := resolveCleanOptions(cleanFlags{Docker: true})
	if err != nil {
		t.Fatalf("resolve options: %v", err)
	}
	if !opts.DoDocker {
		t.Fatalf("expected docker to be enabled")
	}
	if opts.DoHomebrew || opts.DoChrome || opts.DoXcode || opts.DoSystem || opts.DoOllama {
		t.Fatalf("expected only selected component in raw options")
	}
	if !opts.HasComponent {
		t.Fatalf("expected has component to be true")
	}
}
