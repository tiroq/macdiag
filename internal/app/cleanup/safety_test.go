package cleanup

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

type recordingRunner struct {
	calls []string
}

func (r *recordingRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	return nil, nil
}

func testOptions(r *recordingRunner) Options {
	return Options{
		Output: io.Discard,
		Stderr: io.Discard,
		Input:  strings.NewReader(""),
		Runner: r,
	}
}

func TestRunFailsClosedForLegacyMutation(t *testing.T) {
	tests := []struct {
		name string
		opts Options
	}{
		{name: "default", opts: Options{}},
		{name: "safe level", opts: Options{Level: LevelSafe, HasLevel: true}},
		{name: "dev level", opts: Options{Level: LevelDev, HasLevel: true}},
		{name: "aggressive level", opts: Options{Level: LevelAggressive, HasLevel: true}},
		{name: "all level alias", opts: Options{Level: LevelAggressive, HasLevel: true, SkipConfirm: true}},
		{name: "dry-run", opts: Options{DryRun: true}},
		{name: "yes only", opts: Options{SkipConfirm: true}},
		{name: "docker", opts: Options{Level: LevelSafe, DoDocker: true, HasComponent: true}},
		{name: "ollama", opts: Options{Level: LevelAggressive, DoOllama: true, HasComponent: true}},
		{name: "homebrew", opts: Options{Level: LevelAggressive, DoHomebrew: true, HasComponent: true}},
		{name: "chrome", opts: Options{Level: LevelAggressive, DoChrome: true, HasComponent: true}},
		{name: "xcode", opts: Options{Level: LevelAggressive, DoXcode: true, HasComponent: true}},
		{name: "system", opts: Options{Level: LevelAggressive, DoSystem: true, HasComponent: true}},
		{name: "dev caches", opts: Options{Level: LevelSafe, DoDevCaches: true}},
		{name: "all components", opts: Options{
			Level:        LevelAggressive,
			HasLevel:     true,
			HasComponent: true,
			DoDocker:     true,
			DoOllama:     true,
			DoHomebrew:   true,
			DoChrome:     true,
			DoXcode:      true,
			DoSystem:     true,
			DoDevCaches:  true,
			SkipConfirm:  true,
		}},
		{name: "component marker without selector", opts: Options{HasComponent: true}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := &recordingRunner{}
			opts := tc.opts
			base := testOptions(r)
			opts.Output = base.Output
			opts.Stderr = base.Stderr
			opts.Input = base.Input
			opts.Runner = base.Runner

			err := Run(context.Background(), opts)
			if !errors.Is(err, ErrLegacyMutationDisabled) {
				t.Fatalf("expected ErrLegacyMutationDisabled, got %v", err)
			}
			if len(r.calls) != 0 {
				t.Fatalf("expected no commands, got %v", r.calls)
			}
		})
	}
}

func TestRunRejectsEnvironmentAndConfigBypass(t *testing.T) {
	t.Setenv("MACDIAG_ALLOW_CLEANUP", "1")
	t.Setenv("MACDIAG_UNSAFE", "1")
	t.Setenv("MACDIAG_CLEANUP_POLICY", "allow")
	t.Setenv("CI", "true")

	r := &recordingRunner{}
	opts := testOptions(r)
	opts.Level = LevelAggressive
	opts.HasLevel = true
	opts.DoDocker = true
	opts.SkipConfirm = true

	if err := Run(context.Background(), opts); !errors.Is(err, ErrLegacyMutationDisabled) {
		t.Fatalf("expected legacy mutation to stay disabled, got %v", err)
	}
	if len(r.calls) != 0 {
		t.Fatalf("expected no commands, got %v", r.calls)
	}
}

func TestRunAnalyzeOnlyRejectsSelectors(t *testing.T) {
	tests := []struct {
		name string
		opts Options
	}{
		{name: "level", opts: Options{Level: LevelDev}},
		{name: "level marker", opts: Options{Level: LevelSafe, HasLevel: true}},
		{name: "component marker", opts: Options{HasComponent: true}},
		{name: "docker", opts: Options{DoDocker: true}},
		{name: "ollama", opts: Options{DoOllama: true}},
		{name: "homebrew", opts: Options{DoHomebrew: true}},
		{name: "chrome", opts: Options{DoChrome: true}},
		{name: "xcode", opts: Options{DoXcode: true}},
		{name: "system", opts: Options{DoSystem: true}},
		{name: "dev caches", opts: Options{DoDevCaches: true}},
		{name: "dry-run", opts: Options{DryRun: true}},
		{name: "skip confirm", opts: Options{SkipConfirm: true}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := &recordingRunner{}
			opts := testOptions(r)
			opts.AnalyzeOnly = true
			opts.Level = tc.opts.Level
			opts.HasLevel = tc.opts.HasLevel
			opts.HasComponent = tc.opts.HasComponent
			opts.DoDocker = tc.opts.DoDocker
			opts.DoOllama = tc.opts.DoOllama
			opts.DoHomebrew = tc.opts.DoHomebrew
			opts.DoChrome = tc.opts.DoChrome
			opts.DoXcode = tc.opts.DoXcode
			opts.DoSystem = tc.opts.DoSystem
			opts.DoDevCaches = tc.opts.DoDevCaches
			opts.DryRun = tc.opts.DryRun
			opts.SkipConfirm = tc.opts.SkipConfirm

			err := Run(context.Background(), opts)
			if !errors.Is(err, ErrReadOnlySelection) {
				t.Fatalf("expected ErrReadOnlySelection, got %v", err)
			}
			if len(r.calls) != 0 {
				t.Fatalf("expected no commands, got %v", r.calls)
			}
		})
	}
}

func TestRunAnalyzeOnlyDispatchesOnlyReadOnlyCommands(t *testing.T) {
	r := &recordingRunner{}
	opts := testOptions(r)
	opts.AnalyzeOnly = true

	if err := Run(context.Background(), opts); err != nil {
		t.Fatalf("analyze-only run: %v", err)
	}
	if len(r.calls) == 0 {
		t.Fatalf("expected read-only discovery commands")
	}
	assertReadOnlyCalls(t, r.calls)
}

func assertReadOnlyCalls(t *testing.T, calls []string) {
	t.Helper()
	for _, call := range calls {
		fields := strings.Fields(call)
		if len(fields) == 0 {
			t.Fatalf("empty command")
		}
		switch fields[0] {
		case "df", "du", "find", "ls":
		case "sh":
			script := strings.ToLower(call)
			for _, banned := range []string{"rm -", " rm ", "prune", "chown", "delete", "remove", "clean", "stop", "kill"} {
				if strings.Contains(script, banned) {
					t.Fatalf("mutating shell command dispatched: %q", call)
				}
			}
		case "docker":
			readOnly := (len(fields) >= 2 && fields[1] == "info") ||
				(len(fields) >= 3 && fields[1] == "system" && fields[2] == "df")
			if !readOnly {
				t.Fatalf("mutating docker command dispatched: %q", call)
			}
		case "ollama":
			if len(fields) < 2 || fields[1] != "list" {
				t.Fatalf("mutating ollama command dispatched: %q", call)
			}
		default:
			t.Fatalf("unexpected command dispatched during read-only analysis: %q", call)
		}
	}
}

func TestValidateReadOnlyOptionsAllowsPlainAnalysis(t *testing.T) {
	if err := validateReadOnlyOptions(Options{AnalyzeOnly: true, Level: LevelSafe}); err != nil {
		t.Fatalf("plain analysis should be allowed: %v", err)
	}
	if err := validateReadOnlyOptions(Options{AnalyzeOnly: true, Level: LevelDev}); !errors.Is(err, ErrReadOnlySelection) {
		t.Fatalf("dev level should be rejected, got %v", err)
	}
}
