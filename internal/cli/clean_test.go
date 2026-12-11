package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/tiroq/macdiag/internal/app/cleanup"
)

var cleanBoolFlags = []string{
	"plan", "safe", "dev", "aggressive", "all",
	"docker", "ollama", "chrome", "brew", "xcode", "system",
	"analyze", "proposals", "json", "dry-run", "yes", "no-color", "verbose",
}

var cleanStringFlags = []string{"product", "apply", "confirm"}

type cleanCallCounts struct {
	discovery     int
	analysis      int
	proposals     int
	plan          int
	apply         int
	lastProduct   string
	lastApplyPlan string
	lastConfirm   string
}

func stubCleanRunners(t *testing.T) *cleanCallCounts {
	t.Helper()
	oldDiscovery := cleanDiscoveryRunner
	oldAnalysis := cleanAnalysisRunner
	oldProposals := cleanProposalsRunner
	oldPlan := cleanPlanRunner
	oldApply := cleanApplyRunner
	calls := &cleanCallCounts{}
	cleanDiscoveryRunner = func(_ *cobra.Command, _ bool) error {
		calls.discovery++
		return nil
	}
	cleanAnalysisRunner = func(_ *cobra.Command, _ cleanFlags) error {
		calls.analysis++
		return nil
	}
	cleanProposalsRunner = func(_ *cobra.Command, product string, _, _ bool) error {
		calls.proposals++
		calls.lastProduct = product
		return nil
	}
	cleanPlanRunner = func(_ *cobra.Command, f cleanFlags) error {
		calls.plan++
		calls.lastProduct = f.Product
		return nil
	}
	cleanApplyRunner = func(_ *cobra.Command, f cleanFlags) error {
		calls.apply++
		calls.lastApplyPlan = f.Apply
		calls.lastConfirm = f.Confirm
		return nil
	}
	t.Cleanup(func() {
		cleanDiscoveryRunner = oldDiscovery
		cleanAnalysisRunner = oldAnalysis
		cleanProposalsRunner = oldProposals
		cleanPlanRunner = oldPlan
		cleanApplyRunner = oldApply
	})
	return calls
}

func executeClean(t *testing.T, args ...string) error {
	t.Helper()
	for _, name := range cleanBoolFlags {
		if err := cleanCmd.Flags().Set(name, "false"); err != nil {
			t.Fatalf("reset --%s: %v", name, err)
		}
		cleanCmd.Flags().Lookup(name).Changed = false
	}
	for _, name := range cleanStringFlags {
		if err := cleanCmd.Flags().Set(name, ""); err != nil {
			t.Fatalf("reset --%s: %v", name, err)
		}
		cleanCmd.Flags().Lookup(name).Changed = false
	}
	if err := cleanCmd.Flags().Parse(args); err != nil {
		return err
	}
	return cleanCmd.RunE(cleanCmd, nil)
}

func TestCleanCommandSafetyMatrix(t *testing.T) {
	calls := stubCleanRunners(t)

	tests := []struct {
		name          string
		args          []string
		wantErr       bool
		wantLegacyErr bool
		wantDiscovery bool
		wantAnalysis  bool
		wantProposals bool
		wantPlan      bool
		wantApply     bool
		wantProduct   string
		wantSubstring string
	}{
		{name: "default clean is discovery", wantDiscovery: true},
		{name: "plan is discovery", args: []string{"--plan"}, wantDiscovery: true},
		{name: "plan json is discovery", args: []string{"--plan", "--json"}, wantDiscovery: true},
		{name: "plan no-color is discovery", args: []string{"--plan", "--no-color"}, wantDiscovery: true},
		{name: "analyze is read-only analysis", args: []string{"--analyze"}, wantAnalysis: true},
		{name: "analyze json is read-only analysis", args: []string{"--analyze", "--json"}, wantAnalysis: true},
		{name: "analyze no-color is read-only analysis", args: []string{"--analyze", "--no-color"}, wantAnalysis: true},
		{name: "proposals is read-only native discovery", args: []string{"--proposals"}, wantProposals: true},
		{name: "proposals json is read-only native discovery", args: []string{"--proposals", "--json"}, wantProposals: true},
		{name: "proposals pip", args: []string{"--proposals", "--product", "pip"}, wantProposals: true, wantProduct: "pip"},
		{name: "proposals homebrew", args: []string{"--proposals", "--product", "homebrew"}, wantProposals: true, wantProduct: "homebrew"},
		{name: "proposals chrome", args: []string{"--proposals", "--product", "chrome"}, wantProposals: true, wantProduct: "chrome"},
		{name: "proposals vscode", args: []string{"--proposals", "--product", "vscode"}, wantProposals: true, wantProduct: "vscode"},
		{name: "plan pip", args: []string{"--plan", "--product", "pip"}, wantPlan: true, wantProduct: "pip"},
		{name: "plan homebrew dispatched to planner", args: []string{"--plan", "--product", "homebrew"}, wantPlan: true, wantProduct: "homebrew"},
		{name: "plan pip json", args: []string{"--plan", "--product", "pip", "--json"}, wantPlan: true, wantProduct: "pip"},
		{name: "plan chrome", args: []string{"--plan", "--product", "chrome"}, wantPlan: true, wantProduct: "chrome"},
		{name: "plan vscode", args: []string{"--plan", "--product", "vscode"}, wantPlan: true, wantProduct: "vscode"},
		{name: "apply with exact confirm", args: []string{"--apply", "plan-0123456789abcdef", "--confirm", "plan-0123456789abcdef"}, wantApply: true},
		{name: "apply without confirm reaches confirmation gate", args: []string{"--apply", "plan-0123456789abcdef"}, wantApply: true},

		{name: "safe rejected", args: []string{"--safe"}, wantErr: true, wantLegacyErr: true, wantSubstring: "--safe"},
		{name: "dev rejected", args: []string{"--dev"}, wantErr: true, wantLegacyErr: true, wantSubstring: "--dev"},
		{name: "aggressive rejected noninteractive", args: []string{"--aggressive"}, wantErr: true, wantLegacyErr: true, wantSubstring: "--aggressive"},
		{name: "all rejected", args: []string{"--all"}, wantErr: true, wantLegacyErr: true, wantSubstring: "--all"},
		{name: "yes rejected", args: []string{"--yes"}, wantErr: true, wantLegacyErr: true, wantSubstring: "--yes"},
		{name: "dry-run rejected", args: []string{"--dry-run"}, wantErr: true, wantLegacyErr: true, wantSubstring: "--dry-run"},

		{name: "docker rejected", args: []string{"--docker"}, wantErr: true, wantLegacyErr: true, wantSubstring: "--docker"},
		{name: "ollama rejected", args: []string{"--ollama"}, wantErr: true, wantLegacyErr: true, wantSubstring: "--ollama"},
		{name: "chrome rejected", args: []string{"--chrome"}, wantErr: true, wantLegacyErr: true, wantSubstring: "--chrome"},
		{name: "brew rejected", args: []string{"--brew"}, wantErr: true, wantLegacyErr: true, wantSubstring: "--brew"},
		{name: "xcode rejected", args: []string{"--xcode"}, wantErr: true, wantLegacyErr: true, wantSubstring: "--xcode"},
		{name: "system rejected", args: []string{"--system"}, wantErr: true, wantLegacyErr: true, wantSubstring: "--system"},

		{name: "multiple components rejected", args: []string{"--docker", "--ollama"}, wantErr: true, wantLegacyErr: true, wantSubstring: "--docker, --ollama"},
		{name: "multiple levels rejected", args: []string{"--safe", "--dev"}, wantErr: true, wantLegacyErr: true, wantSubstring: "--safe, --dev"},
		{name: "aggressive with yes rejected", args: []string{"--aggressive", "--yes"}, wantErr: true, wantLegacyErr: true},
		{name: "plan with aggressive rejected", args: []string{"--plan", "--aggressive"}, wantErr: true, wantLegacyErr: true},
		{name: "plan with yes rejected", args: []string{"--plan", "--yes"}, wantErr: true, wantLegacyErr: true},
		{name: "plan with dry-run rejected", args: []string{"--plan", "--dry-run"}, wantErr: true, wantLegacyErr: true},
		{name: "analyze with component rejected", args: []string{"--analyze", "--docker"}, wantErr: true, wantLegacyErr: true},
		{name: "analyze with yes rejected", args: []string{"--analyze", "--yes"}, wantErr: true, wantLegacyErr: true},
		{name: "plan with analyze rejected", args: []string{"--plan", "--analyze"}, wantErr: true},
		{name: "proposals with plan rejected", args: []string{"--proposals", "--plan"}, wantErr: true},
		{name: "json alone rejected", args: []string{"--json"}, wantErr: true, wantSubstring: "--json requires --analyze, --plan, --proposals or --apply"},
		{name: "unknown option rejected", args: []string{"--definitely-not-a-flag"}, wantErr: true},

		{name: "unsupported product rejected", args: []string{"--proposals", "--product", "docker"}, wantErr: true, wantSubstring: "unsupported cleanup product"},
		{name: "product without mode rejected", args: []string{"--product", "pip"}, wantErr: true, wantSubstring: "--product requires"},
		{name: "product with apply rejected", args: []string{"--apply", "plan-0123456789abcdef", "--product", "pip"}, wantErr: true, wantSubstring: "cannot override"},
		{name: "confirm alone rejected", args: []string{"--confirm", "plan-0123456789abcdef"}, wantErr: true, wantSubstring: "--confirm requires"},
		{name: "apply with json allowed", args: []string{"--apply", "plan-0123456789abcdef", "--json"}, wantApply: true},
		{name: "apply with plan rejected", args: []string{"--apply", "plan-0123456789abcdef", "--plan"}, wantErr: true, wantSubstring: "mutually exclusive"},
		{name: "apply with legacy yes rejected", args: []string{"--apply", "plan-0123456789abcdef", "--yes"}, wantErr: true, wantLegacyErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			*calls = cleanCallCounts{}

			err := executeClean(t, tc.args...)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error")
				}
				if tc.wantLegacyErr && !errors.Is(err, cleanup.ErrLegacyMutationDisabled) {
					t.Fatalf("expected legacy mutation error, got %v", err)
				}
				if tc.wantSubstring != "" && !strings.Contains(err.Error(), tc.wantSubstring) {
					t.Fatalf("expected error to mention %q, got %v", tc.wantSubstring, err)
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if calls.discovery != boolToInt(tc.wantDiscovery) {
				t.Fatalf("discovery calls = %d, want %d", calls.discovery, boolToInt(tc.wantDiscovery))
			}
			if calls.analysis != boolToInt(tc.wantAnalysis) {
				t.Fatalf("analysis calls = %d, want %d", calls.analysis, boolToInt(tc.wantAnalysis))
			}
			if calls.proposals != boolToInt(tc.wantProposals) {
				t.Fatalf("proposals calls = %d, want %d", calls.proposals, boolToInt(tc.wantProposals))
			}
			if calls.plan != boolToInt(tc.wantPlan) {
				t.Fatalf("plan calls = %d, want %d", calls.plan, boolToInt(tc.wantPlan))
			}
			if calls.apply != boolToInt(tc.wantApply) {
				t.Fatalf("apply calls = %d, want %d", calls.apply, boolToInt(tc.wantApply))
			}
			if tc.wantProduct != "" && calls.lastProduct != tc.wantProduct {
				t.Fatalf("product = %q, want %q", calls.lastProduct, tc.wantProduct)
			}
			if tc.wantApply && calls.lastApplyPlan != "plan-0123456789abcdef" {
				t.Fatalf("apply plan = %q", calls.lastApplyPlan)
			}
			if tc.wantErr && (calls.discovery != 0 || calls.analysis != 0 || calls.proposals != 0 || calls.plan != 0 || calls.apply != 0) {
				t.Fatalf("blocked command dispatched work: %+v", calls)
			}
		})
	}
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func TestValidateCleanFlagsDoesNotDependOnCobraState(t *testing.T) {
	if err := validateCleanFlags(cleanFlags{}); err != nil {
		t.Fatalf("empty flags should be read-only discovery: %v", err)
	}
	if err := validateCleanFlags(cleanFlags{Proposals: true, JSON: true}); err != nil {
		t.Fatalf("proposals+json should be allowed: %v", err)
	}
	if err := validateCleanFlags(cleanFlags{Proposals: true, Product: "pip"}); err != nil {
		t.Fatalf("pip proposals should be allowed: %v", err)
	}
	if err := validateCleanFlags(cleanFlags{Plan: true, Product: "pip", JSON: true}); err != nil {
		t.Fatalf("pip plan+json should be allowed: %v", err)
	}
	if err := validateCleanFlags(cleanFlags{Plan: true, JSON: true}); err != nil {
		t.Fatalf("plan+json should be allowed: %v", err)
	}
	if err := validateCleanFlags(cleanFlags{Analyze: true, JSON: true}); err != nil {
		t.Fatalf("analyze+json should be allowed: %v", err)
	}
	if err := validateCleanFlags(cleanFlags{Docker: true}); !errors.Is(err, cleanup.ErrLegacyMutationDisabled) {
		t.Fatalf("expected component selector rejection, got %v", err)
	}
	if err := validateCleanFlags(cleanFlags{Proposals: true, Product: "uv"}); err == nil {
		t.Fatalf("expected unsupported product rejection")
	}
	if err := validateCleanFlags(cleanFlags{Apply: "plan-0123456789abcdef", Confirm: "plan-0123456789abcdef"}); err != nil {
		t.Fatalf("exact apply confirmation should be allowed: %v", err)
	}
}
