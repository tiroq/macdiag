package cleanup

import "testing"

func TestNormalizeOptionsDefaultEnablesAllMajorComponents(t *testing.T) {
	opts := normalizeOptions(Options{})

	if opts.Level != LevelSafe {
		t.Fatalf("expected safe level, got %q", opts.Level)
	}
	if !opts.DoDocker || !opts.DoOllama || !opts.DoHomebrew || !opts.DoChrome || !opts.DoXcode || !opts.DoSystem {
		t.Fatalf("expected all major components enabled by default")
	}
	if !opts.DoDevCaches {
		t.Fatalf("expected developer caches enabled by default")
	}
}

func TestNormalizeOptionsLevelWithoutComponentsEnablesAllMajorComponents(t *testing.T) {
	opts := normalizeOptions(Options{Level: LevelDev, HasLevel: true})

	if !opts.DoDocker || !opts.DoOllama || !opts.DoHomebrew || !opts.DoChrome || !opts.DoXcode || !opts.DoSystem {
		t.Fatalf("expected all major components enabled when level is set without components")
	}
}

func TestNormalizeOptionsComponentSelectionDoesNotAutoEnableOthers(t *testing.T) {
	opts := normalizeOptions(Options{DoDocker: true, HasComponent: true})

	if !opts.DoDocker {
		t.Fatalf("expected docker enabled")
	}
	if opts.DoOllama || opts.DoHomebrew || opts.DoChrome || opts.DoXcode || opts.DoSystem {
		t.Fatalf("expected unselected components to remain disabled")
	}
}

func TestNormalizeOptionsAnalyzeOnlyDoesNotAutoEnableMajorComponents(t *testing.T) {
	opts := normalizeOptions(Options{AnalyzeOnly: true})

	if opts.DoDocker || opts.DoOllama || opts.DoHomebrew || opts.DoChrome || opts.DoXcode || opts.DoSystem {
		t.Fatalf("expected analyze-only mode to not auto-enable cleanup components")
	}
}
