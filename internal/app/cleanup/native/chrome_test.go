package native

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type chromeFixture struct {
	home   string
	root   string
	valid  string
	js     string
	wasm   string
	other  string
	index  string
	store  string
	gpu    string
	linked string
	link   string
}

func newChromeFixture(t *testing.T) *chromeFixture {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve home: %v", err)
	}
	f := &chromeFixture{home: home, root: chromeCacheRoot(home)}
	for _, dir := range []string{
		"Default/Cache/Cache_Data",
		"Default/Cache/No_Vary_Search",
		"Default/Code Cache/js",
		"Default/Code Cache/wasm",
		"Default/Storage/ext",
		"Default/GPUCache",
		"Profile 3/Code Cache/js",
		"System Profile",
	} {
		if err := os.MkdirAll(filepath.Join(f.root, filepath.FromSlash(dir)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f.valid = filepath.Join(f.root, "Default", "Cache", "Cache_Data", "0123456789abcdef_0")
	f.index = filepath.Join(f.root, "Default", "Cache", "Cache_Data", "index")
	f.js = filepath.Join(f.root, "Default", "Code Cache", "js", "0011223344556677_0")
	f.wasm = filepath.Join(f.root, "Default", "Code Cache", "wasm", "8899aabbccddeeff_1")
	f.other = filepath.Join(f.root, "Profile 3", "Code Cache", "js", "fedcba9876543210_0")
	f.linked = filepath.Join(f.root, "Default", "Code Cache", "js", "aaaabbbbccccdddd_0")
	f.link = filepath.Join(f.root, "Default", "Code Cache", "js", "aaaabbbbccccdddd_origin")
	f.store = filepath.Join(f.root, "Default", "Storage", "ext", "state")
	f.gpu = filepath.Join(f.root, "Default", "GPUCache", "data_0")
	for _, path := range []string{f.valid, f.index, f.js, f.wasm, f.other, f.linked, f.store, f.gpu} {
		if err := os.WriteFile(path, make([]byte, 4096), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(f.linked, f.link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f.store, filepath.Join(f.root, "Default", "Cache", "Cache_Data", "9999999999999999_0")); err != nil {
		t.Fatal(err)
	}
	return f
}

func idleChrome(context.Context) ([]ChromeProcess, error) { return nil, nil }

func (f *chromeFixture) options() ChromeOptions {
	return ChromeOptions{
		Home:      f.home,
		AppPath:   filepath.Join(f.home, "Google Chrome.app"),
		Processes: idleChrome,
		Now:       func() time.Time { return time.Unix(1700000000, 0) },
	}
}

func chromeTargets(report ChromeReport) []string {
	paths := make([]string, 0, len(report.Targets))
	for _, target := range report.Targets {
		paths = append(paths, target.RelativePath)
	}
	return paths
}

func TestChromeScanInventoriesOnlyGeneratedCacheEntries(t *testing.T) {
	f := newChromeFixture(t)
	report := NewChromeAdapter(f.options()).Scan(context.Background())
	if report.State != StateDetected {
		t.Fatalf("state = %s blockers=%v", report.State, report.Blockers)
	}
	if report.CanonicalRoot != f.root {
		t.Fatalf("canonical root = %q, want %q", report.CanonicalRoot, f.root)
	}
	got := chromeTargets(report)
	want := map[string]bool{
		"Default/Cache/Cache_Data/0123456789abcdef_0": true,
		"Default/Code Cache/js/0011223344556677_0":    true,
		"Default/Code Cache/wasm/8899aabbccddeeff_1":  true,
		"Profile 3/Code Cache/js/fedcba9876543210_0":  true,
	}
	if len(got) != len(want) {
		t.Fatalf("targets = %v, want %d", got, len(want))
	}
	for _, path := range got {
		if !want[path] {
			t.Fatalf("unexpected target %q", path)
		}
		if !IsChromeCacheEntryPath(path) {
			t.Fatalf("target %q fails the shared path gate", path)
		}
		if strings.Contains(path, "Storage") || strings.Contains(path, "GPUCache") {
			t.Fatalf("preserved data inventoried as target: %q", path)
		}
	}
	var blocked []string
	for _, item := range report.Blocked {
		blocked = append(blocked, item.RelativePath)
	}
	joined := strings.Join(blocked, "\n")
	if !strings.Contains(joined, "aaaabbbbccccdddd_0") {
		t.Fatalf("hardlinked entry must be blocked: %v", blocked)
	}
	if !strings.Contains(joined, "9999999999999999_0") {
		t.Fatalf("symlinked entry must be blocked: %v", blocked)
	}
	var indexUnknown bool
	for _, object := range report.UnknownObjects {
		if object.RelativePath == "Default/Cache/Cache_Data/index" {
			indexUnknown = true
		}
	}
	if !indexUnknown {
		t.Fatalf("cache index must be reported as preserved: %v", report.UnknownObjects)
	}
	if len(report.Profiles) != 2 {
		t.Fatalf("profiles = %+v, want Default and Profile 3", report.Profiles)
	}
	for _, profile := range report.Profiles {
		if profile.Name == "System Profile" {
			t.Fatalf("profile without generated cache leaves must be skipped")
		}
		if profile.Name == "Default" && !strings.Contains(strings.Join(profile.PreservedEntries, ","), "GPUCache") {
			t.Fatalf("GPUCache must be explicitly preserved: %v", profile.PreservedEntries)
		}
	}
	for _, dir := range report.Directories {
		if !IsChromeCacheDirectoryPath(dir.RelativePath) {
			t.Fatalf("directory %q fails the shared path gate", dir.RelativePath)
		}
	}
	if report.BrowserActive {
		t.Fatal("idle fixture must not be reported active")
	}
}

func TestChromeScanSkipsProfilesTheExecutorCannotPlan(t *testing.T) {
	f := newChromeFixture(t)
	hidden := filepath.Join(f.root, ".hidden", "Cache", "Cache_Data")
	if err := os.MkdirAll(hidden, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hidden, "0123456789abcdef_0"), make([]byte, 512), 0o644); err != nil {
		t.Fatal(err)
	}
	report := NewChromeAdapter(f.options()).Scan(context.Background())
	if report.State != StateDetected {
		t.Fatalf("state = %s blockers=%v", report.State, report.Blockers)
	}
	for _, target := range report.Targets {
		if strings.HasPrefix(target.RelativePath, ".hidden/") {
			t.Fatalf("hidden profile target cannot be planned: %q", target.RelativePath)
		}
	}
	for _, profile := range report.Profiles {
		if profile.Name == ".hidden" {
			t.Fatalf("hidden profile inventoried: %+v", profile)
		}
	}
}

func TestChromeScanRequiresBrowserInactivity(t *testing.T) {
	f := newChromeFixture(t)
	opts := f.options()
	opts.Processes = func(context.Context) ([]ChromeProcess, error) {
		return []ChromeProcess{{PID: 42, Command: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"}}, nil
	}
	report := NewChromeAdapter(opts).Scan(context.Background())
	if !report.BrowserActive || len(report.ActiveProcesses) != 1 {
		t.Fatalf("browser activity not detected: %+v", report)
	}
	if !strings.Contains(strings.Join(report.Blockers, ";"), "is running") {
		t.Fatalf("missing activity blocker: %v", report.Blockers)
	}
}

func TestChromeScanFailsClosedWhenProcessProbeFails(t *testing.T) {
	f := newChromeFixture(t)
	opts := f.options()
	opts.Processes = func(context.Context) ([]ChromeProcess, error) {
		return nil, errors.New("ps unavailable")
	}
	report := NewChromeAdapter(opts).Scan(context.Background())
	if report.State != StateUnknown {
		t.Fatalf("state = %s, want unknown", report.State)
	}
	if !strings.Contains(strings.Join(report.Blockers, ";"), "cannot be disproven") {
		t.Fatalf("missing fail-closed blocker: %v", report.Blockers)
	}
}

func TestChromeScanMissingCacheRootIsNotAnError(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	report := NewChromeAdapter(ChromeOptions{Home: home, Processes: idleChrome}).Scan(context.Background())
	if report.State != StateMissing || len(report.Blockers) != 0 || len(report.Targets) != 0 {
		t.Fatalf("missing cache root: %+v", report)
	}
}

func TestChromeScanRejectsSymlinkedCacheRoot(t *testing.T) {
	f := newChromeFixture(t)
	real := filepath.Join(f.home, "real-chrome-cache")
	if err := os.Rename(f.root, real); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, f.root); err != nil {
		t.Fatal(err)
	}
	report := NewChromeAdapter(f.options()).Scan(context.Background())
	if report.State != StateAmbiguous || len(report.Targets) != 0 {
		t.Fatalf("symlinked root must be refused: state=%s targets=%d", report.State, len(report.Targets))
	}
}

func TestChromeScanHonoursEntryBudget(t *testing.T) {
	f := newChromeFixture(t)
	opts := f.options()
	opts.MaxEntries = 1
	report := NewChromeAdapter(opts).Scan(context.Background())
	if report.State != StatePartial {
		t.Fatalf("state = %s, want partial", report.State)
	}
}

func TestChromeCachePathGates(t *testing.T) {
	valid := []string{
		"Default/Cache/Cache_Data/0123456789abcdef_0",
		"Profile 3/Code Cache/js/0123456789abcdef_2",
		"Profile 3/Code Cache/wasm/0123456789abcdef_s",
	}
	invalid := []string{
		"Default/Cache/Cache_Data/0123456789abcdef",
		"Default/Cache/Cache_Data/0123456789ABCDEF_0",
		"Default/Cache/Cache_Data/0123456789abcdef_0/x",
		"Default/Cache/Cache_Data/index",
		"Default/Cache/No_Vary_Search/journal.baj",
		"Default/Storage/ext/state",
		"Default/GPUCache/data_0",
		"Default/image_cache/0123456789abcdef_0",
		"./Cache/Cache_Data/0123456789abcdef_0",
		"Default/../Code Cache/js/0123456789abcdef_0",
		"Default/Cache/Cache_Data/0123456789abcdef_0/../../x",
		"/Default/Cache/Cache_Data/0123456789abcdef_0",
	}
	for _, path := range valid {
		if !IsChromeCacheEntryPath(path) {
			t.Errorf("valid path rejected: %q", path)
		}
	}
	for _, path := range invalid {
		if IsChromeCacheEntryPath(path) {
			t.Errorf("invalid path accepted: %q", path)
		}
	}
	dirs := map[string]bool{
		"Default":                      true,
		"Default/Cache":                true,
		"Default/Cache/Cache_Data":     true,
		"Default/Code Cache":           true,
		"Default/Code Cache/js":        true,
		"Default/Code Cache/wasm":      true,
		"Default/Storage":              false,
		"Default/GPUCache":             false,
		"Default/Cache/No_Vary_Search": false,
		"./Cache":                      false,
	}
	for path, want := range dirs {
		if got := IsChromeCacheDirectoryPath(path); got != want {
			t.Errorf("directory gate(%q) = %t, want %t", path, got, want)
		}
	}
}

func TestParseChromeProcesses(t *testing.T) {
	output := strings.Join([]string{
		"  100 /Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"  101 /Applications/Google Chrome.app/Contents/Frameworks/Google Chrome Framework.framework/Versions/157.0/Helpers/Google Chrome Helper (Renderer).app/Contents/MacOS/Google Chrome Helper (Renderer) --type=renderer",
		"  102 /Applications/Safari.app/Contents/MacOS/Safari",
		"  103 /Applications/MyChrome.app/Contents/MacOS/Google Chrome --flag",
		"  104 /Applications/Google Chrome Canary.app/Contents/MacOS/Google Chrome Canary",
		"  105 /usr/bin/some-tool Google Chrome notes",
		"  106 /Users/someone/bin/Google Chrome --flag",
	}, "\n")
	processes := parseChromeProcesses(output, 100)
	if len(processes) != 2 {
		t.Fatalf("processes = %+v, want the helper and the renamed bundle", processes)
	}
	if processes[0].PID != 101 || processes[1].PID != 103 {
		t.Fatalf("unexpected process identities: %+v", processes)
	}
}

func TestChromeTargetAllocationIsBlockCounted(t *testing.T) {
	f := newChromeFixture(t)
	report := NewChromeAdapter(f.options()).Scan(context.Background())
	var allocated uint64
	for _, target := range report.Targets {
		if target.Allocated == 0 || target.Allocated%512 != 0 {
			t.Fatalf("allocation for %q is not block counted: %d", target.RelativePath, target.Allocated)
		}
		allocated += target.Allocated
	}
	if allocated == 0 {
		t.Fatal("expected nonzero observed allocation")
	}
}
