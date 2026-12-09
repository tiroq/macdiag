package cleanup

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeOptionsDefaultsToSafeWithoutComponents(t *testing.T) {
	opts := normalizeOptions(Options{})

	if opts.Level != LevelSafe {
		t.Fatalf("expected safe level, got %q", opts.Level)
	}
	if opts.DoDocker || opts.DoOllama || opts.DoHomebrew || opts.DoChrome || opts.DoXcode || opts.DoSystem {
		t.Fatalf("expected no components to be enabled implicitly")
	}
	if opts.DoDevCaches {
		t.Fatalf("expected developer caches to remain disabled unless selected")
	}
}

func TestNormalizeOptionsLevelWithoutComponentsDoesNotEnableAnything(t *testing.T) {
	opts := normalizeOptions(Options{Level: LevelDev, HasLevel: true})

	if opts.DoDocker || opts.DoOllama || opts.DoHomebrew || opts.DoChrome || opts.DoXcode || opts.DoSystem {
		t.Fatalf("expected levels to not auto-enable components")
	}
	if opts.DoDevCaches {
		t.Fatalf("expected developer caches to remain disabled")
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

func TestCleanupHuggingFaceCachePreservesHandyModels(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	hfDir := filepath.Join(home, ".cache/huggingface")
	hubDir := filepath.Join(hfDir, "hub")
	handyModel := filepath.Join(hubDir, "models--handy-computer--nemotron")
	otherModel := filepath.Join(hubDir, "models--someone--other")
	otherEntry := filepath.Join(hubDir, "datasets--someone--dataset")

	mustMkdirAll(t, filepath.Join(handyModel, "snapshots"))
	mustMkdirAll(t, otherModel)
	mustMkdirAll(t, otherEntry)
	mustWriteFile(t, filepath.Join(handyModel, "snapshots", "weights.gguf"), "x")
	mustWriteFile(t, filepath.Join(otherModel, "weights.bin"), "x")
	mustWriteFile(t, filepath.Join(hfDir, "token"), "secret")

	a := &app{opts: Options{Output: io.Discard, Stderr: io.Discard}}
	a.cleanupHuggingFaceCache()

	if _, err := os.Stat(handyModel); err != nil {
		t.Fatalf("expected handy model to be preserved: %v", err)
	}
	if _, err := os.Stat(otherModel); !os.IsNotExist(err) {
		t.Fatalf("expected non-handy model to be removed, err=%v", err)
	}
	if _, err := os.Stat(otherEntry); !os.IsNotExist(err) {
		t.Fatalf("expected non-handy hub entry to be removed, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(hfDir, "token")); !os.IsNotExist(err) {
		t.Fatalf("expected top-level huggingface file to be removed, err=%v", err)
	}
}

func TestCleanupHuggingFaceCacheRemovesAllWhenNoHandyModels(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	hfDir := filepath.Join(home, ".cache/huggingface")
	hubDir := filepath.Join(hfDir, "hub")
	otherModel := filepath.Join(hubDir, "models--someone--other")

	mustMkdirAll(t, otherModel)
	mustWriteFile(t, filepath.Join(otherModel, "weights.bin"), "x")

	a := &app{opts: Options{Output: io.Discard, Stderr: io.Discard}}
	a.cleanupHuggingFaceCache()

	if _, err := os.Stat(hfDir); !os.IsNotExist(err) {
		t.Fatalf("expected huggingface cache to be removed when no handy models exist, err=%v", err)
	}
}

func TestCheckAndFixNpmOwnershipWarnsInNonInteractiveMode(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	npmDir := filepath.Join(home, ".npm")
	mustMkdirAll(t, filepath.Join(npmDir, "_cacache"))

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	r := &testRunner{shellOutput: filepath.Join(npmDir, "_cacache", "index-v5") + "\n"}
	a := &app{
		opts: Options{Output: stdout, Stderr: stderr, Input: strings.NewReader("")},
		r:    r,
	}

	a.checkAndFixNpmOwnership(context.Background())

	if !strings.Contains(stdout.String(), "npm cache has files not owned by you") {
		t.Fatalf("expected ownership warning, got %q", stdout.String())
	}
	if r.called("chown") {
		t.Fatalf("did not expect chown in non-interactive mode")
	}
}

func TestCheckAndFixNpmOwnershipNoopWhenAllOwned(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	npmDir := filepath.Join(home, ".npm")
	mustMkdirAll(t, filepath.Join(npmDir, "_cacache"))

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	r := &testRunner{}
	a := &app{
		opts: Options{Output: stdout, Stderr: stderr, Input: strings.NewReader("")},
		r:    r,
	}

	a.checkAndFixNpmOwnership(context.Background())

	if strings.Contains(stdout.String(), "not owned by you") {
		t.Fatalf("did not expect ownership warning, got %q", stdout.String())
	}
	if r.called("chown") {
		t.Fatalf("did not expect chown when no mismatched ownership was detected")
	}
}

type testRunner struct {
	commands    []string
	shellOutput string
}

func (r *testRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	r.commands = append(r.commands, name+" "+strings.Join(args, " "))

	if name == "sh" && len(args) >= 2 && args[0] == "-c" && strings.Contains(args[1], "find ") && strings.Contains(args[1], " ! -uid ") {
		return []byte(r.shellOutput), nil
	}

	return nil, nil
}

func (r *testRunner) called(name string) bool {
	prefix := name + " "
	for _, cmd := range r.commands {
		if strings.HasPrefix(cmd, prefix) {
			return true
		}
	}
	return false
}

func mustMkdirAll(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %q: %v", dir, err)
	}
}

func mustWriteFile(t *testing.T, path string, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatalf("write %q: %v", path, err)
	}
}
