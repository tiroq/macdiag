package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const SchemaVersion = 1

type Rule struct {
	ID            string   `json:"id"`
	Version       int      `json:"version"`
	Product       string   `json:"product"`
	Category      string   `json:"category"`
	PathTemplate  string   `json:"path_template"`
	Risk          Risk     `json:"risk"`
	Method        string   `json:"method"`
	Preconditions []string `json:"preconditions"`
	MetadataOnly  bool     `json:"metadata_only"`
}

type Candidate struct {
	ID                    string    `json:"candidate_id"`
	Rule                  Rule      `json:"rule"`
	Path                  string    `json:"path"`
	Footprint             Footprint `json:"footprint"`
	Reclaim               Estimate  `json:"reclaim"`
	PreconditionsVerified bool      `json:"preconditions_verified"`
	ExecutionAllowed      bool      `json:"execution_allowed"`
}

type Report struct {
	SchemaVersion    int         `json:"schema_version"`
	GeneratedAt      time.Time   `json:"generated_at"`
	DiscoveryState   State       `json:"discovery_state"`
	APFS             APFSReport  `json:"apfs"`
	Candidates       []Candidate `json:"candidates"`
	PolicyExclusions []string    `json:"policy_exclusions,omitempty"`
	CoverageNotes    []string    `json:"coverage_notes"`
}

func rule(id, product, category, path string, risk Risk, method string, conditions ...string) Rule {
	return Rule{ID: id, Version: 1, Product: product, Category: category, PathTemplate: path, Risk: risk, Method: method, Preconditions: conditions, MetadataOnly: true}
}

// candidateID is derived from the reusable rule id and the home-relative path
// template, so it stays stable across scans and machines without exposing the
// user's home path. Distinct templates (profiles, leaves, discovery roots)
// yield distinct bases.
func candidateID(r Rule) string {
	sum := sha256.Sum256([]byte(r.ID + "\x00" + r.PathTemplate))
	return r.ID + "-" + hex.EncodeToString(sum[:8])
}

// candidateIDs guarantees uniqueness within a report if two discovered
// candidates share a base identity. Assignment is deterministic for a given
// discovery order.
type candidateIDs map[string]struct{}

func (seen candidateIDs) allocate(base string) string {
	id := base
	for n := 2; ; n++ {
		if _, exists := seen[id]; !exists {
			seen[id] = struct{}{}
			return id
		}
		id = fmt.Sprintf("%s.%d", base, n)
	}
}

// discoveryState distinguishes an absent optional product (Missing) from
// incomplete coverage. Cancellation, permission errors, timeouts and budget
// exhaustion never produce a complete state.
func discoveryState(states []State, cancelled bool) State {
	if len(states) == 0 {
		return Unknown
	}
	complete, incomplete, unknown := 0, 0, 0
	for _, s := range states {
		switch s {
		case Complete:
			complete++
		case Missing, Skipped:
		case Unknown:
			unknown++
		default:
			incomplete++
		}
	}
	if cancelled {
		if complete == 0 && incomplete == 0 {
			return Unknown
		}
		incomplete++
	}
	if incomplete > 0 || (unknown > 0 && complete > 0) {
		return Partial
	}
	if unknown > 0 {
		return Unknown
	}
	return Complete
}

// Registry is a discovery allowlist, not an execution allowlist. Methods are
// documentation, not commands interpreted by the scanner.
func Registry() []Rule {
	return []Rule{
		rule("brew.cache", "Homebrew", "developer", "~/Library/Caches/Homebrew", ConditionalSafe, "brew cleanup -n -s; review native preview", "no package transaction", "verify actual brew cache path"),
		rule("brew.cellar.intel", "Homebrew", "developer", "/usr/local/Cellar", Review, "native cleanup/installed dependency review", "verify prefix and dependencies"),
		rule("brew.cellar.arm", "Homebrew", "developer", "/opt/homebrew/Cellar", Review, "native cleanup/installed dependency review", "verify prefix and dependencies"),
		rule("chrome.model", "Chrome", "model", "~/Library/Application Support/Google/Chrome/OptGuideOnDeviceModel", Review, "native feature/settings review", "browser stopped", "verify download and feature impact"),
		rule("chrome.updater", "Chrome", "updater", "~/Library/Application Support/Google/GoogleUpdater/crx_cache", Review, "native updater review", "no pending update"),
		rule("vscode.vsix", "VS Code", "cache", "~/Library/Application Support/Code/CachedExtensionVSIXs", ConditionalSafe, "verified cache-only removal", "application and updater stopped"),
		rule("vscode.cacheddata", "VS Code", "cache", "~/Library/Application Support/Code/CachedData", ConditionalSafe, "verified cache-only removal", "application stopped"),
		rule("vscode.shipit", "VS Code", "updater", "~/Library/Caches/com.microsoft.VSCode.ShipIt", Review, "native updater review", "no pending update"),
		rule("vscode.user", "VS Code", "persistent", "~/Library/Application Support/Code/User", Protected, "none"),
		rule("vscode.models", "VS Code", "model", "~/Library/Application Support/Code/chatDictationModels", Review, "application model review", "verify active model"),
		rule("updater.natively", "Natively", "updater", "~/Library/Caches/natively-updater", Review, "native updater review", "identify owner and pending update"),
		rule("trivy.java_db", "Trivy", "database_cache", "~/Library/Caches/java-db", Review, "verify tool ownership; use supported native cleanup", "no scan or update", "verify database can be fetched"),
		rule("trivy.fanal", "Trivy", "database_cache", "~/Library/Caches/fanal", Review, "verify tool ownership; use supported native cleanup", "no scan or update"),
		rule("pip.cache", "pip", "developer", "~/Library/Caches/pip", ConditionalSafe, "native pip cache inspection", "no package transaction", "verify configured cache path"),
		rule("uv.cache", "uv", "developer", "~/.cache/uv", Review, "native cache inspection", "preserve cached environments and linked dependencies"),
		rule("conda.packages", "Conda", "developer", "~/miniconda3/pkgs", Review, "native conda clean dry-run; distinguish tarballs and packages", "verify installation", "protect linked environments"),
		rule("conda.envs", "Conda", "environment", "~/miniconda3/envs", Protected, "none"),
		rule("docker.raw", "Docker Desktop", "disk_image", "~/Library/Containers/com.docker.docker/Data/vms/0/data/Docker.raw", Protected, "never delete disk image; local-daemon inventory separately"),
		rule("apple.container", "Apple Container", "disk_image", "~/Library/Application Support/com.apple.container/snapshots", Protected, "none"),
		rule("copilot.pkg", "Copilot", "runtime", "~/.copilot/pkg", Review, "native version review", "identify active versions"),
		rule("copilot.sessions", "Copilot", "persistent", "~/.copilot/session-state", Protected, "none"),
		rule("codex.runtimes", "Codex", "runtime", "~/.cache/codex-runtimes", Review, "native version review", "identify active versions"),
		rule("codex.sessions", "Codex", "persistent", "~/.codex/sessions", Protected, "none"),
		rule("omp.state", "OMP", "persistent", "~/.omp", Protected, "none"),
		rule("huggingface.hub", "Hugging Face", "model", "~/.cache/huggingface/hub", Review, "native cache inventory and model-specific approval", "protect offline models and active references"),
		rule("telegram.container", "Telegram", "persistent", "~/Library/Group Containers/6N38VWS5BX.ru.keepcoder.Telegram", Manual, "application storage UI only; never delete database or container"),
		rule("logs.iterm", "iTerm", "user_logs", "~/Downloads/iTerm_logs", Review, "retention/export review", "user approves data loss", "no open writer"),
		rule("meeting.recordings", "MeetingTranscriber", "user_recordings", "~/Downloads/MeetingTranscriber", Protected, "none"),
		rule("meeting.models", "MeetingTranscriber", "model", "~/Library/Application Support/MeetingTranscriber", Review, "identify models versus persistent data"),
		rule("system.vm", "macOS", "swap", "/System/Volumes/VM", DiagnosticOnly, "APFS volume accounting only"),
		rule("system.preboot", "macOS", "system", "/System/Volumes/Preboot", DiagnosticOnly, "APFS volume accounting only"),
		rule("system.assets", "macOS", "system", "/System/Volumes/Data/System/Library/AssetsV2", DiagnosticOnly, "system-managed assets; no removal"),
		rule("cloud.storage", "File Provider", "cloud", "~/Library/CloudStorage", Protected, "do not enumerate or hydrate provider tree"),
	}
}

func resolve(home, template string) string {
	if strings.HasPrefix(template, "~/") {
		return filepath.Join(home, strings.TrimPrefix(template, "~/"))
	}
	return template
}

func chromeProfile(name string) bool {
	if name == "Default" {
		return true
	}
	if !strings.HasPrefix(name, "Profile ") {
		return false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(name, "Profile "))
	return err == nil && n >= 0
}

func profileRules(home string) ([]Rule, []string) {
	var rules []Rule
	var notes []string
	for _, base := range []string{"~/Library/Caches/Google/Chrome", "~/Library/Application Support/Google/Chrome"} {
		path := resolve(home, base)
		info, err := checkedRoot(path)
		if err != nil {
			if !os.IsNotExist(err) {
				notes = append(notes, fmt.Sprintf("Chrome discovery incomplete for %s: %v", base, err))
			}
			continue
		}
		if !info.IsDir() || dataless(info) {
			notes = append(notes, "Chrome profile root not safely enumerable: "+base)
			continue
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			notes = append(notes, fmt.Sprintf("Chrome discovery incomplete for %s: %v", base, err))
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || !chromeProfile(e.Name()) {
				continue
			}
			for _, leaf := range []string{"Cache", "Code Cache", "GPUCache"} {
				rules = append(rules, rule("chrome.profile_cache", "Chrome", "cache", base+"/"+e.Name()+"/"+leaf, ConditionalSafe, "cache-only review", "all browser processes stopped", "preserve service workers, site storage and profile data"))
			}
			if strings.Contains(base, "Application Support") {
				for _, leaf := range []string{"Service Worker", "IndexedDB", "File System", "Extensions"} {
					rules = append(rules, rule("chrome.profile_data", "Chrome", "persistent", base+"/"+e.Name()+"/"+leaf, Protected, "none"))
				}
			}
		}
	}
	return rules, notes
}

func discover(ctx context.Context, home string, rules []Rule) ([]Candidate, []State, []string) {
	ids := candidateIDs{}
	candidates := make([]Candidate, 0, len(rules))
	states := make([]State, 0, len(rules))
	var exclusions []string
	for _, rule := range rules {
		path := resolve(home, rule.PathTemplate)
		f := Footprint{State: Skipped, Notes: []string{"excluded from recursive scan by policy"}}
		switch rule.ID {
		case "cloud.storage", "system.vm", "system.preboot", "system.assets":
			exclusions = append(exclusions, rule.ID+": recursive discovery excluded by policy")
		default:
			if ctx.Err() != nil {
				f = Footprint{State: Unknown, Notes: []string{ctx.Err().Error()}}
			} else {
				f = ScanWithBudget(ctx, path)
			}
		}
		candidates = append(candidates, Candidate{ID: ids.allocate(candidateID(rule)), Rule: rule, Path: path, Footprint: f, Reclaim: estimate(rule.Risk, f)})
		states = append(states, f.State)
	}
	return candidates, states, exclusions
}

func Analyze(ctx context.Context, home string) Report {
	r := Report{SchemaVersion: SchemaVersion, GeneratedAt: time.Now().UTC(), Candidates: []Candidate{},
		CoverageNotes: []string{"Metadata-only discovery; no cleanup performed. Not a whole-machine inventory.", "Per-candidate bytes are not additive: APFS clones, hardlinks, overlaps and snapshots can retain extents.", "Conditional-safe rules require independent precondition checks; no action is authorized.", "Cloud provider trees are not traversed. Reduced allocation does not prove sparseness.", "Docker daemon contents, purgeable bytes, snapshot-exclusive extents and deleted-open files are not measured."}}
	if !filepath.IsAbs(home) || filepath.Clean(home) == "/" {
		r.DiscoveryState = Unknown
		r.CoverageNotes = append(r.CoverageNotes, "invalid or missing home directory; discovery skipped")
		return r
	}
	r.APFS = ReadAPFS(ctx)
	profiles, notes := profileRules(home)
	r.CoverageNotes = append(r.CoverageNotes, notes...)
	candidates, states, exclusions := discover(ctx, home, append(Registry(), profiles...))
	r.Candidates = candidates
	r.PolicyExclusions = exclusions
	states = append(states, r.APFS.State)
	r.DiscoveryState = discoveryState(states, ctx.Err() != nil)
	return r
}
