package native

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func vscodeFixture(t *testing.T) (string, string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(home, vscodeBundleName)
	manifest := filepath.Join(app, "Contents", "Resources", "app")
	if err := os.MkdirAll(manifest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(manifest, "package.json"), []byte(`{"name":"Code","version":"1.150.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return home, app
}

func vscodeOptions(home, app string) VSCodeOptions {
	return VSCodeOptions{
		Home:    home,
		AppPath: app,
		BundleID: func(context.Context, string) (string, error) {
			return VSCodeBundleIdentifier, nil
		},
		Processes: func(context.Context) ([]VSCodeProcess, error) { return nil, nil },
	}
}

type vscodeCacheFixture struct {
	home     string
	app      string
	userData string
	commit   string
}

func newVSCodeCacheFixture(t *testing.T) *vscodeCacheFixture {
	t.Helper()
	home, app := vscodeFixture(t)
	f := &vscodeCacheFixture{
		home: home, app: app,
		userData: filepath.Join(home, filepath.FromSlash(vscodeUserDataSuffix)),
		commit:   strings.Repeat("a", 40),
	}
	for _, dir := range []string{
		filepath.Join(f.userData, VSCodeDataCacheName, f.commit, "chrome", "js"),
		filepath.Join(f.userData, VSCodeDataCacheName, f.commit, "chrome", "wasm"),
		filepath.Join(f.userData, VSCodeVSIXCacheName),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func writeFile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f *vscodeCacheFixture) scan(t *testing.T, opts VSCodeOptions) VSCodeReport {
	t.Helper()
	if opts.Home == "" {
		opts = vscodeOptions(f.home, f.app)
	}
	return NewVSCodeAdapter(opts).Scan(context.Background())
}

func TestVSCodeCacheEntryPathRejectsReservedNames(t *testing.T) {
	commit := strings.Repeat("a", 40)
	cases := []struct {
		relative string
		eligible bool
	}{
		{"CachedExtensionVSIXs/golang.go-0.58.0", true},
		{"CachedExtensionVSIXs/ms-python.python-2026.14.0-darwin-arm64", true},
		{"CachedExtensionVSIXs/ms-python.python-2026.14.0-darwin-arm64.sigzip", false},
		{"CachedExtensionVSIXs/ms-python.python-2026.14.0-darwin-arm64.SIGZIP", false},
		{"CachedExtensionVSIXs/ms-python.python-2026.14.0-darwin-arm64.tmp", false},
		{"CachedExtensionVSIXs/ms-python.python-2026.14.0-darwin-arm64.part", false},
		{"CachedExtensionVSIXs/ms-python.python-2026.14.0-darwin-arm64.lock", false},
		{"CachedExtensionVSIXs/ms-python.python-2026.14.0-darwin-arm64.incomplete", false},
		{"CachedExtensionVSIXs/golang.go-0.58.0.sigzip", false},
		{"CachedExtensionVSIXs/.in-flight", false},
		{"CachedExtensionVSIXs/.trash/old.vsix", false},
		{"CachedData/" + commit + "/chrome/js/0000000000000001_0", true},
		{"CachedData/" + commit + "/chrome/js/index", false},
		{"CachedData/" + commit + "/chrome/js/0000000000000001_0.sigzip", false},
	}
	for _, tc := range cases {
		if got := IsVSCodeCacheEntryPath(tc.relative); got != tc.eligible {
			t.Errorf("IsVSCodeCacheEntryPath(%q) = %t, want %t", tc.relative, got, tc.eligible)
		}
	}
}

func TestVSCodeScanInventoriesOnlyGeneratedCaches(t *testing.T) {
	f := newVSCodeCacheFixture(t)
	js := filepath.Join(f.userData, VSCodeDataCacheName, f.commit, "chrome", "js")
	wasm := filepath.Join(f.userData, VSCodeDataCacheName, f.commit, "chrome", "wasm")
	writeFile(t, filepath.Join(js, "0000000000000001_0"), 4096)
	writeFile(t, filepath.Join(js, "0000000000000002_s"), 1024)
	writeFile(t, filepath.Join(js, "index"), 24)
	if err := os.MkdirAll(filepath.Join(js, "index-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(js, "index-dir", "the-real-index"), 64)
	writeFile(t, filepath.Join(wasm, "0000000000000003_0"), 2048)
	vsix := filepath.Join(f.userData, VSCodeVSIXCacheName)
	writeFile(t, filepath.Join(vsix, "golang.go-0.58.0"), 8192)
	writeFile(t, filepath.Join(vsix, ".3f0c6c9e"), 10)
	writeFile(t, filepath.Join(vsix, "golang.go-0.58.0.sigzip"), 20)
	writeFile(t, filepath.Join(vsix, "ms-python.python-2026.14.0-darwin-arm64.sigzip"), 20)
	if err := os.MkdirAll(filepath.Join(vsix, ".trash"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(vsix, ".trash", "old"), 10)
	if err := os.MkdirAll(filepath.Join(vsix, "unexpected-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Unexpected CachedData children stay preserved and explicit.
	if err := os.MkdirAll(filepath.Join(f.userData, VSCodeDataCacheName, "not-a-commit"), 0o755); err != nil {
		t.Fatal(err)
	}

	report := f.scan(t, VSCodeOptions{})
	if report.State != StateDetected {
		t.Fatalf("state = %s: %v", report.State, report.Blockers)
	}
	if report.AppVersion != "1.150.0" || report.AppBundleID != VSCodeBundleIdentifier {
		t.Fatalf("app metadata: %+v", report)
	}
	if len(report.Targets) != 4 {
		t.Fatalf("targets = %d: %+v", len(report.Targets), targetPaths(report.Targets))
	}
	paths := targetPaths(report.Targets)
	for _, target := range report.Targets {
		if !IsVSCodeCacheEntryPath(target.RelativePath) {
			t.Fatalf("target %q fails the shared path gate", target.RelativePath)
		}
	}
	if !paths["CachedData/"+f.commit+"/chrome/js/0000000000000001_0"] ||
		!paths["CachedData/"+f.commit+"/chrome/wasm/0000000000000003_0"] ||
		!paths["CachedExtensionVSIXs/golang.go-0.58.0"] {
		t.Fatalf("missing targets: %v", paths)
	}
	if paths["CachedData/"+f.commit+"/chrome/js/index"] || paths["CachedExtensionVSIXs/.3f0c6c9e"] ||
		paths["CachedExtensionVSIXs/ms-python.python-2026.14.0-darwin-arm64.sigzip"] {
		t.Fatalf("metadata, signature archive or in-flight download became a target: %v", paths)
	}
	if len(report.Directories) != 6 {
		t.Fatalf("directories = %d: %+v", len(report.Directories), report.Directories)
	}
	for _, cache := range report.Caches {
		if cache.Name == VSCodeDataCacheName && (cache.Targets != 3 || cache.Allocated == 0) {
			t.Fatalf("CachedData inventory: %+v", cache)
		}
		if cache.Name == VSCodeVSIXCacheName && cache.Targets != 1 {
			t.Fatalf("VSIX inventory: %+v", cache)
		}
	}
	if len(report.UnknownObjects) == 0 {
		t.Fatal("preserved objects must be explicit")
	}
	if !containsString(report.PreservedScope, "CachedExtensionVSIXs/.trash and in-flight dot-prefixed downloads") {
		t.Fatalf("preserved scope missing trash rule: %v", report.PreservedScope)
	}
	if len(report.ProtectedRoots) == 0 {
		t.Fatal("protected roots missing")
	}
}

func targetPaths(targets []CacheTarget) map[string]bool {
	paths := make(map[string]bool, len(targets))
	for _, target := range targets {
		paths[target.RelativePath] = true
	}
	return paths
}

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

func TestVSCodeScanRejectsUnsupportedVariant(t *testing.T) {
	f := newVSCodeCacheFixture(t)
	opts := vscodeOptions(f.home, f.app)
	opts.BundleID = func(context.Context, string) (string, error) { return "com.microsoft.VSCodeInsiders", nil }
	report := f.scan(t, opts)
	if report.State != StateUnsupported {
		t.Fatalf("state = %s, want unsupported", report.State)
	}
	if len(report.Targets) != 0 {
		t.Fatalf("unsupported variant produced targets: %v", targetPaths(report.Targets))
	}
}

func TestVSCodeScanMissingInstallation(t *testing.T) {
	home := t.TempDir()
	report := NewVSCodeAdapter(VSCodeOptions{
		Home: home, AppPath: filepath.Join(home, "absent.app"),
		BundleID: func(context.Context, string) (string, error) { return VSCodeBundleIdentifier, nil },
	}).Scan(context.Background())
	if report.State != StateMissing || report.AppInstalled {
		t.Fatalf("missing installation: %+v", report)
	}
}

func TestVSCodeScanReportsActiveEditor(t *testing.T) {
	f := newVSCodeCacheFixture(t)
	opts := vscodeOptions(f.home, f.app)
	opts.Processes = func(context.Context) ([]VSCodeProcess, error) {
		return []VSCodeProcess{{PID: 42, Command: "/Applications/Visual Studio Code.app/Contents/MacOS/Code"}}, nil
	}
	report := f.scan(t, opts)
	if !report.AppActive || len(report.Blockers) == 0 {
		t.Fatalf("active editor not reported: %+v", report)
	}
}

func TestVSCodeSymlinkCachesAreNotTraversed(t *testing.T) {
	f := newVSCodeCacheFixture(t)
	outside := filepath.Join(f.home, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(outside, "0000000000000001_0"), 4096)
	dataRoot := filepath.Join(f.userData, VSCodeDataCacheName)
	if err := os.RemoveAll(dataRoot); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, dataRoot); err != nil {
		t.Fatal(err)
	}
	report := f.scan(t, VSCodeOptions{})
	if report.State != StatePartial {
		t.Fatalf("state = %s, want partial", report.State)
	}
	if len(report.Targets) != 0 {
		t.Fatalf("symlinked cache root produced targets: %v", targetPaths(report.Targets))
	}
}

func TestVSCodeHardlinkedEntryIsBlocked(t *testing.T) {
	f := newVSCodeCacheFixture(t)
	js := filepath.Join(f.userData, VSCodeDataCacheName, f.commit, "chrome", "js")
	entry := filepath.Join(js, "0000000000000001_0")
	writeFile(t, entry, 512)
	if err := os.Link(entry, filepath.Join(js, "0000000000000002_0")); err != nil {
		t.Fatal(err)
	}
	report := f.scan(t, VSCodeOptions{})
	if len(report.Targets) != 0 {
		t.Fatalf("hardlinked entries became targets: %v", targetPaths(report.Targets))
	}
	if len(report.Blocked) == 0 {
		t.Fatal("hardlinked entries must be blocked explicitly")
	}
}

func TestVSCodeEntryBudgetIsExplicit(t *testing.T) {
	f := newVSCodeCacheFixture(t)
	js := filepath.Join(f.userData, VSCodeDataCacheName, f.commit, "chrome", "js")
	for _, name := range []string{"0000000000000001_0", "0000000000000002_0", "0000000000000003_0", "0000000000000004_0"} {
		writeFile(t, filepath.Join(js, name), 512)
	}
	opts := vscodeOptions(f.home, f.app)
	opts.MaxEntries = 2
	report := f.scan(t, opts)
	if report.State != StatePartial {
		t.Fatalf("state = %s, want partial", report.State)
	}
	if !strings.Contains(strings.Join(report.Blockers, ";"), "entry budget exceeded") {
		t.Fatalf("entry budget blocker missing: %v", report.Blockers)
	}
}

func TestParseVSCodeProcessesExcludesOtherEditors(t *testing.T) {
	output := strings.Join([]string{
		` 10 /Applications/Visual Studio Code.app/Contents/MacOS/Code`,
		` 11 /Applications/Visual Studio Code.app/Contents/Frameworks/Code Helper.app/Contents/MacOS/Code Helper --type=gpu-process`,
		` 12 /Applications/Visual Studio Code - Insiders.app/Contents/MacOS/Code - Insiders`,
		` 13 /Applications/Cursor.app/Contents/MacOS/Cursor`,
		` 14 /Applications/VSCodium.app/Contents/MacOS/Electron`,
		` 15 /Applications/Windsurf.app/Contents/MacOS/Windsurf`,
		` 16 /usr/bin/grep Visual Studio Code.app`,
	}, "\n")
	processes := parseVSCodeProcesses(output, 99)
	if len(processes) != 2 || processes[0].PID != 10 || processes[1].PID != 11 {
		t.Fatalf("processes = %+v", processes)
	}
}

func TestVSCodePathShapes(t *testing.T) {
	commit := strings.Repeat("b", 40)
	validEntry := []string{
		"CachedData/" + commit + "/chrome/js/0000000000000001_0",
		"CachedData/" + commit + "/chrome/wasm/0123456789abcdef_s",
		"CachedExtensionVSIXs/golang.go-0.58.0",
		"CachedExtensionVSIXs/ms-python.python-2026.14.0-darwin-arm64",
	}
	for _, path := range validEntry {
		if !IsVSCodeCacheEntryPath(path) {
			t.Fatalf("valid entry rejected: %s", path)
		}
	}
	invalidEntry := []string{
		"CachedData/" + strings.Repeat("B", 40) + "/chrome/js/0000000000000001_0",
		"CachedData/" + commit + "/chrome/js/index",
		"CachedData/" + commit + "/Cache/Cache_Data/0000000000000001_0",
		"CachedExtensionVSIXs/.3f0c6c9e",
		"CachedExtensionVSIXs/golang.go",
		"CachedExtensionVSIXs/sub/golang.go-0.58.0",
	}
	for _, path := range invalidEntry {
		if IsVSCodeCacheEntryPath(path) {
			t.Fatalf("invalid entry accepted: %s", path)
		}
	}
	validDir := []string{
		"CachedData",
		"CachedData/" + commit,
		"CachedData/" + commit + "/chrome",
		"CachedData/" + commit + "/chrome/js",
		"CachedExtensionVSIXs",
	}
	for _, path := range validDir {
		if !IsVSCodeCacheDirectoryPath(path) {
			t.Fatalf("valid directory rejected: %s", path)
		}
	}
	for _, path := range []string{"CachedData/" + commit + "/chrome/js/x", "User", "CachedExtensionVSIXs/x"} {
		if IsVSCodeCacheDirectoryPath(path) {
			t.Fatalf("invalid directory accepted: %s", path)
		}
	}
}

func TestVSCodeSymlinkEntryIsBlocked(t *testing.T) {
	f := newVSCodeCacheFixture(t)
	outside := filepath.Join(f.home, "outside.bin")
	writeFile(t, outside, 4096)
	js := filepath.Join(f.userData, VSCodeDataCacheName, f.commit, "chrome", "js")
	if err := os.Symlink(outside, filepath.Join(js, "0000000000000001_0")); err != nil {
		t.Fatal(err)
	}
	report := f.scan(t, VSCodeOptions{})
	if len(report.Targets) != 0 {
		t.Fatalf("symlink entry became a target: %v", targetPaths(report.Targets))
	}
	if len(report.Blocked) == 0 {
		t.Fatal("symlink entry must be blocked explicitly")
	}
}

func TestVSCodeScanCancellationIsExplicit(t *testing.T) {
	f := newVSCodeCacheFixture(t)
	writeFile(t, filepath.Join(f.userData, VSCodeDataCacheName, f.commit, "chrome", "js", "0000000000000001_0"), 512)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	report := NewVSCodeAdapter(vscodeOptions(f.home, f.app)).Scan(ctx)
	if report.State != StateUnknown {
		t.Fatalf("cancelled scan state = %s", report.State)
	}
	if !strings.Contains(strings.Join(report.Blockers, ";"), "cancelled") {
		t.Fatalf("cancellation blocker missing: %v", report.Blockers)
	}
}

func TestParseVSCodeProcessesMatchesRenamedBundle(t *testing.T) {
	output := strings.Join([]string{
		` 20 /Applications/Code Copy.app/Contents/MacOS/Code`,
		` 21 /Applications/Code Copy.app/Contents/Frameworks/Code Helper.app/Contents/MacOS/Code Helper --type=renderer`,
		` 22 /Applications/Visual Studio Code - Insiders.app/Contents/MacOS/Code - Insiders`,
		` 23 /Applications/VSCodium.app/Contents/MacOS/VSCodium`,
		` 24 /Applications/VSCodium.app/Contents/Frameworks/Code Helper (Renderer).app/Contents/MacOS/Code Helper (Renderer) --type=renderer`,
		` 25 /Applications/Cursor.app/Contents/Frameworks/Code Helper.app/Contents/MacOS/Code Helper --type=gpu-process`,
	}, "\n")
	processes := parseVSCodeProcesses(output, 99)
	if len(processes) != 2 || processes[0].PID != 20 || processes[1].PID != 21 {
		t.Fatalf("processes = %+v", processes)
	}
}
