package native

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Realistic pip wheel cache chain: sha224 hex split 2/2/2/50.
const (
	chainOne = "ac/d0/79/8e2e802794c20395ea425384cf18cdc04667bb1d5e018c8e58"
	chainTwo = "11/22/33/445566778899aabbccddeeff00112233445566778899aabbccee"
)

type fakePip struct {
	cacheByExecutable  map[string]string
	nativeByExecutable map[string][]string
	nativeFail         bool
	prefix             string
	pipVersion         string
	noPip              bool
	failCache          bool
	calls              []string
}

func (f *fakePip) run(_ context.Context, executable string, args ...string) ([]byte, error) {
	key := strings.Join(args, " ")
	f.calls = append(f.calls, executable+" "+key)
	switch {
	case strings.HasPrefix(key, "-c "):
		prefix := f.prefix
		if prefix == "" {
			prefix = filepath.Join(filepath.Dir(executable), "prefix")
		}
		return []byte(executable + "\n3.12.0\n" + prefix + "\n" + prefix + "\n" + filepath.Join(prefix, "site-packages") + "\n"), nil
	case key == "-m pip --version":
		if f.noPip {
			return []byte("No module named pip"), errors.New("exit status 1")
		}
		return []byte("pip " + f.pipVersion + " from " + filepath.Join(filepath.Dir(executable), "pip") + " (python 3.12)\n"), nil
	case key == "-m pip cache dir":
		if f.failCache {
			return []byte("cache unavailable"), errors.New("exit status 2")
		}
		cache := f.cacheByExecutable[executable]
		if cache == "" {
			cache = f.cacheByExecutable["default"]
		}
		return []byte(cache + "\n"), nil
	case key == "-m pip cache info":
		return []byte("Locally built wheels location: " + filepath.Join(f.cacheByExecutable[executable], "wheels") + "\nNumber of locally built wheels: 1\n"), nil
	case key == "-m pip cache list --format=abspath":
		if f.nativeFail {
			return []byte("no such option: --format"), errors.New("exit status 2")
		}
		paths := f.nativeByExecutable[executable]
		return []byte(strings.Join(paths, "\n") + "\n"), nil
	default:
		return nil, errors.New("unexpected command " + key)
	}
}

type pipFixture struct {
	root   string
	home   string
	cache  string
	python string
	wheels []string
}

func newPipFixture(t *testing.T) *pipFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve fixture root: %v", err)
	}
	home := filepath.Join(root, "home")
	python := filepath.Join(root, "bin", "python3")
	if err := os.MkdirAll(filepath.Dir(python), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(python, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	f := &pipFixture{root: root, home: home, cache: filepath.Join(root, "pip-cache"), python: python}
	if err := os.MkdirAll(f.cache, 0o755); err != nil {
		t.Fatal(err)
	}
	return f
}

// wheel writes a wheel under wheels/<chain>/<name>, the layout pip produces.
func (f *pipFixture) wheel(t *testing.T, chain, name string, size int) string {
	t.Helper()
	dir := filepath.Join(f.cache, "wheels", filepath.FromSlash(chain))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	f.wheels = append(f.wheels, path)
	return path
}

func (f *pipFixture) scan(t *testing.T, fake *fakePip) PipReport {
	t.Helper()
	return f.scanOptions(t, fake, PipOptions{})
}

func (f *pipFixture) scanOptions(t *testing.T, fake *fakePip, opts PipOptions) PipReport {
	t.Helper()
	if fake.cacheByExecutable == nil {
		fake.cacheByExecutable = map[string]string{f.python: f.cache}
	}
	if fake.nativeByExecutable == nil {
		fake.nativeByExecutable = map[string][]string{f.python: f.wheels}
	}
	if fake.pipVersion == "" {
		fake.pipVersion = "26.2.2"
	}
	if len(opts.Interpreters) == 0 {
		opts.Interpreters = []string{f.python}
	}
	opts.Command = fake.run
	opts.Now = func() time.Time { return time.Unix(1700000000, 0) }
	return NewPipAdapter(opts).Scan(context.Background())
}

func TestPipScanInventoriesNestedWheels(t *testing.T) {
	f := newPipFixture(t)
	first := f.wheel(t, chainOne, "cryptography-50.0.2-cp312-abi3-macosx_10_12_x86_64.whl", 4096)
	second := f.wheel(t, chainTwo, "other-2.0-py3-none-any.whl", 2048)
	origin := filepath.Join(filepath.Dir(first), "origin.json")
	if err := os.WriteFile(origin, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	midNote := filepath.Join(f.cache, "wheels", "ac", "d0", "notes.txt")
	if err := os.WriteFile(midNote, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(f.root, "outside-link")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(filepath.Dir(first), "linked.whl")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	httpFile := filepath.Join(f.cache, "http-v2", "aa", "http-body")
	if err := os.MkdirAll(filepath.Dir(httpFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(httpFile, make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}

	report := f.scan(t, &fakePip{})
	if report.State != StateDetected {
		t.Fatalf("state = %s, blockers = %v", report.State, report.Blockers)
	}
	if len(report.Targets) != 2 {
		t.Fatalf("targets = %d, want 2: %+v", len(report.Targets), report.Targets)
	}
	want := map[string]bool{
		"wheels/" + chainOne + "/" + filepath.Base(first):  true,
		"wheels/" + chainTwo + "/" + filepath.Base(second): true,
	}
	for _, target := range report.Targets {
		if _, ok := want[target.RelativePath]; !ok {
			t.Fatalf("unexpected target %q", target.RelativePath)
		}
		if !strings.HasPrefix(target.RelativePath, "wheels/ac/d0/79/") &&
			!strings.HasPrefix(target.RelativePath, "wheels/11/22/33/") {
			t.Fatalf("target is not nested: %q", target.RelativePath)
		}
		if strings.Contains(target.Path, "http-v2") {
			t.Fatalf("http cache must never be inventoried")
		}
	}
	if report.HTTPCacheRoot == "" {
		t.Fatalf("http cache should be recorded as preserved")
	}
	if len(report.Blocked) != 1 || !strings.Contains(report.Blocked[0].Reason, "symlink") {
		t.Fatalf("symlink should be blocked: %+v", report.Blocked)
	}
	foundOrigin, foundNote := false, false
	for _, object := range report.UnknownObjects {
		switch object.RelativePath {
		case "wheels/" + chainOne + "/origin.json":
			foundOrigin = object.Kind == "metadata"
		case "wheels/ac/d0/notes.txt":
			foundNote = true
		}
	}
	if !foundOrigin || !foundNote {
		t.Fatalf("origin.json and non-wheel files must be preserved as unknown: %+v", report.UnknownObjects)
	}

	// Every planned ancestor identity is recorded and matches the target parent.
	dirs := map[string]CacheDirectory{}
	for _, dir := range report.Directories {
		dirs[dir.RelativePath] = dir
	}
	for _, ancestor := range []string{"wheels", "wheels/ac", "wheels/ac/d0", "wheels/ac/d0/79", "wheels/" + chainOne} {
		if _, ok := dirs[ancestor]; !ok {
			t.Fatalf("missing directory evidence %q: %+v", ancestor, report.Directories)
		}
	}
	leaf := dirs["wheels/"+chainOne]
	for _, target := range report.Targets {
		if strings.HasPrefix(target.RelativePath, "wheels/"+chainOne+"/") {
			if target.ParentInode != leaf.Inode || target.ParentDevice != leaf.Device {
				t.Fatalf("parent identity mismatch: %+v vs %+v", target, leaf)
			}
		}
	}
}

func TestPipScanRequiresNativeInventoryEvidence(t *testing.T) {
	f := newPipFixture(t)
	f.wheel(t, chainOne, "orphan-1.0-py3-none-any.whl", 4096)
	report := f.scan(t, &fakePip{nativeByExecutable: map[string][]string{f.python: {}}})
	if report.State != StateDetected {
		t.Fatalf("state = %s, blockers = %v", report.State, report.Blockers)
	}
	if len(report.Targets) != 0 {
		t.Fatalf("wheel without native evidence must not be eligible: %+v", report.Targets)
	}
	found := false
	for _, object := range report.UnknownObjects {
		if object.Kind == "unverified" && strings.Contains(object.Reason, "pip cache list") {
			found = true
		}
	}
	if !found {
		t.Fatalf("unverified wheel should be reported unknown: %+v", report.UnknownObjects)
	}
}

func TestPipScanDetectsNativeInventoryDivergence(t *testing.T) {
	f := newPipFixture(t)
	missing := f.wheel(t, chainOne, "vanished-1.0-py3-none-any.whl", 4096)
	listing := append([]string{}, f.wheels...)
	if err := os.Remove(missing); err != nil {
		t.Fatal(err)
	}
	report := f.scan(t, &fakePip{nativeByExecutable: map[string][]string{f.python: listing}})
	if report.State != StatePartial {
		t.Fatalf("state = %s, want partial; blockers = %v", report.State, report.Blockers)
	}
	if len(report.Targets) != 0 {
		t.Fatalf("divergent inventory must not yield targets: %+v", report.Targets)
	}
	found := false
	for _, blocker := range report.Blockers {
		if strings.Contains(blocker, "did not observe") {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing reconciliation blocker: %v", report.Blockers)
	}
}

func TestPipScanMissingWheelRootWithNativeInventory(t *testing.T) {
	f := newPipFixture(t)
	f.wheel(t, chainOne, "gone-1.0-py3-none-any.whl", 4096)
	listing := append([]string{}, f.wheels...)
	if err := os.RemoveAll(filepath.Join(f.cache, "wheels")); err != nil {
		t.Fatal(err)
	}
	report := f.scan(t, &fakePip{nativeByExecutable: map[string][]string{f.python: listing}})
	if report.State != StatePartial {
		t.Fatalf("disappeared wheel root must not look like a complete empty inventory: %s %v", report.State, report.Blockers)
	}
}

func TestPipScanNativeInventoryUnavailable(t *testing.T) {
	f := newPipFixture(t)
	f.wheel(t, chainOne, "demo-1.0-py3-none-any.whl", 4096)
	report := f.scan(t, &fakePip{nativeFail: true})
	if report.State != StateUnknown {
		t.Fatalf("state = %s, want unknown; blockers = %v", report.State, report.Blockers)
	}
	if len(report.Targets) != 0 {
		t.Fatalf("unverifiable native inventory must fail closed")
	}
	if len(report.Blockers) == 0 || !strings.Contains(report.Blockers[0], "native wheel inventory unavailable") {
		t.Fatalf("missing blocker: %v", report.Blockers)
	}
}

func TestPipScanSharedCacheRootCountedOnce(t *testing.T) {
	f := newPipFixture(t)
	f.wheel(t, chainOne, "shared-1.0-py3-none-any.whl", 4096)
	second := filepath.Join(f.root, "bin", "python")
	if err := os.WriteFile(second, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fake := &fakePip{
		cacheByExecutable:  map[string]string{f.python: f.cache, second: f.cache},
		nativeByExecutable: map[string][]string{f.python: f.wheels, second: f.wheels},
	}
	report := f.scanOptions(t, fake, PipOptions{Interpreters: []string{f.python, second}})
	if report.State != StateDetected {
		t.Fatalf("state = %s, blockers = %v", report.State, report.Blockers)
	}
	if len(report.Interpreters) != 2 {
		t.Fatalf("interpreters = %d", len(report.Interpreters))
	}
	if len(report.Targets) != 1 {
		t.Fatalf("shared cache target double-counted: %+v", report.Targets)
	}
	total := ""
	for _, evidence := range report.Evidence {
		if evidence.Key == "native_wheel_total" {
			total = evidence.Value
		}
	}
	if total != "1 distinct wheel file(s) across 2 interpreter(s)" {
		t.Fatalf("native inventory was not reconciled: %q", total)
	}
}

func TestPipScanMarksNestedTransientMarkers(t *testing.T) {
	f := newPipFixture(t)
	f.wheel(t, chainOne, "demo-1.0-py3-none-any.whl", 4096)
	if err := os.WriteFile(filepath.Join(f.cache, "wheels", "ac", "d0", "inflight.lock"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.cache, "wheels", "ac", "d0", "79", "active.tmp"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	report := f.scan(t, &fakePip{})
	if !report.ActiveTransactions {
		t.Fatalf("nested transient markers must set active transactions: %+v", report.Blocked)
	}
}

func TestPipScanBlocksHardlinkedWheel(t *testing.T) {
	f := newPipFixture(t)
	first := f.wheel(t, chainOne, "demo-1.0-py3-none-any.whl", 4096)
	second := filepath.Join(filepath.Dir(first), "alias.whl")
	if err := os.Link(first, second); err != nil {
		t.Fatal(err)
	}
	report := f.scan(t, &fakePip{})
	if len(report.Targets) != 0 {
		t.Fatalf("hardlinked wheels must not be targets: %+v", report.Targets)
	}
	if report.State != StateDetected {
		t.Fatalf("a blocked hardlink must not mark the scan partial: %s %v", report.State, report.Blockers)
	}
	if len(report.Blocked) != 1 || !strings.Contains(report.Blocked[0].Reason, "multiply-linked") {
		t.Fatalf("the native-listed alias should be blocked: %+v", report.Blocked)
	}
	unverified := false
	for _, object := range report.UnknownObjects {
		if object.Kind == "unverified" {
			unverified = true
		}
	}
	if !unverified {
		t.Fatalf("the unlisted alias should stay unknown: %+v", report.UnknownObjects)
	}
}

func TestPipScanRejectsUnverifiedNesting(t *testing.T) {
	f := newPipFixture(t)
	// Five hash levels exceed the verified pip layout; pip never produces it.
	f.wheel(t, chainOne+"/aa", "deep-1.0-py3-none-any.whl", 4096)

	t.Run("unlisted deep wheel stays unknown", func(t *testing.T) {
		report := f.scan(t, &fakePip{nativeByExecutable: map[string][]string{f.python: {}}})
		if report.State != StateDetected {
			t.Fatalf("state = %s, blockers = %v", report.State, report.Blockers)
		}
		if len(report.Targets) != 0 {
			t.Fatalf("unverified nesting must not be eligible: %+v", report.Targets)
		}
		found := false
		for _, object := range report.UnknownObjects {
			if object.Kind == "too_deep" {
				found = true
			}
		}
		if !found {
			t.Fatalf("deep directory should be recorded unknown: %+v", report.UnknownObjects)
		}
	})

	t.Run("native path outside verified layout", func(t *testing.T) {
		report := f.scan(t, &fakePip{})
		if report.State != StateUnknown {
			t.Fatalf("state = %s, want unknown; blockers = %v", report.State, report.Blockers)
		}
		if len(report.Targets) != 0 {
			t.Fatalf("unsupported native layout must not yield targets: %+v", report.Targets)
		}
	})
}

func TestPipScanHonoursEntryBudget(t *testing.T) {
	f := newPipFixture(t)
	f.wheel(t, chainOne, "demo-1.0-py3-none-any.whl", 4096)
	report := f.scanOptions(t, &fakePip{}, PipOptions{MaxEntries: 2})
	if report.State != StatePartial {
		t.Fatalf("state = %s, want partial; blockers = %v", report.State, report.Blockers)
	}
	if len(report.Targets) != 0 {
		t.Fatalf("budget exhaustion must not yield a partial target list: %+v", report.Targets)
	}
}

func TestPipScanCancelled(t *testing.T) {
	f := newPipFixture(t)
	f.wheel(t, chainOne, "demo-1.0-py3-none-any.whl", 4096)
	fake := &fakePip{cacheByExecutable: map[string]string{f.python: f.cache}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	report := NewPipAdapter(PipOptions{
		Interpreters: []string{f.python},
		Command:      fake.run,
	}).Scan(ctx)
	if report.State != StateUnknown {
		t.Fatalf("state = %s, want unknown", report.State)
	}
	if len(report.Targets) != 0 {
		t.Fatalf("cancelled scan must not inventory")
	}
}

func TestWheelPathGate(t *testing.T) {
	valid := []string{
		"wheels/" + chainOne + "/demo-1.0-py3-none-any.whl",
		"wheels/ac/d0/demo-1.0-py3-none-any.whl", // older shallower layout
		"wheels/abcdef01/demo-1.0-py3-none-any.whl",
	}
	for _, path := range valid {
		if !IsWheelRelativePath(path) {
			t.Fatalf("expected valid: %q", path)
		}
	}
	invalid := []string{
		"wheels/demo.whl",
		"wheels/../demo.whl",
		"wheels/AC/d0/demo.whl",
		"wheels/ac/./demo.whl",
		"wheels/ac/d0/79/8e2e/aa/demo.whl",
		"wheels/ac/d0/79/8e2e/notes.txt",
		"http-v2/aa/body",
		"/wheels/ac/d0/79/8e2e/demo.whl",
	}
	for _, path := range invalid {
		if IsWheelRelativePath(path) {
			t.Fatalf("expected invalid: %q", path)
		}
	}
	if len(PathAncestors("wheels/ac/d0/79/8e2e/demo.whl")) != 5 {
		t.Fatalf("ancestors: %v", PathAncestors("wheels/ac/d0/79/8e2e/demo.whl"))
	}
}

func TestPipScanAmbiguousAndUnsafe(t *testing.T) {
	home := t.TempDir()
	root, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	python := filepath.Join(root, "bin", "python3")
	if err := os.MkdirAll(filepath.Dir(python), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(python, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Run("ambiguous roots", func(t *testing.T) {
		first := filepath.Join(root, "cache-a")
		second := filepath.Join(root, "cache-b")
		for _, dir := range []string{first, second} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("HOME", root)
		other := filepath.Join(root, "bin", "python")
		if err := os.WriteFile(other, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		fake := &fakePip{pipVersion: "26.2.2", cacheByExecutable: map[string]string{
			python: first, other: second,
		}}
		report := NewPipAdapter(PipOptions{Interpreters: []string{python, other}, Command: fake.run}).Scan(context.Background())
		if report.State != StateAmbiguous {
			t.Fatalf("state = %s, want ambiguous; blockers = %v", report.State, report.Blockers)
		}
	})

	t.Run("home root rejected", func(t *testing.T) {
		fake := &fakePip{pipVersion: "26.2.2", cacheByExecutable: map[string]string{python: root}}
		report := NewPipAdapter(PipOptions{Interpreters: []string{python}, Command: fake.run}).Scan(context.Background())
		if report.State == StateDetected {
			t.Fatalf("home directory must not be a cache root: %+v", report)
		}
	})

	t.Run("python prefix rejected", func(t *testing.T) {
		prefix := filepath.Join(root, "venv")
		cache := filepath.Join(prefix, "cache")
		if err := os.MkdirAll(cache, 0o755); err != nil {
			t.Fatal(err)
		}
		fake := &fakePip{pipVersion: "26.2.2", prefix: prefix, cacheByExecutable: map[string]string{python: cache}}
		report := NewPipAdapter(PipOptions{Interpreters: []string{python}, Command: fake.run}).Scan(context.Background())
		if report.State == StateDetected {
			t.Fatalf("cache inside python prefix must be rejected: %+v", report.Blockers)
		}
	})

	t.Run("homebrew cache rejected", func(t *testing.T) {
		cache := filepath.Join(root, "Library", "Caches", "Homebrew", "pip")
		if err := os.MkdirAll(cache, 0o755); err != nil {
			t.Fatal(err)
		}
		fake := &fakePip{pipVersion: "26.2.2", cacheByExecutable: map[string]string{python: cache}}
		report := NewPipAdapter(PipOptions{Interpreters: []string{python}, Command: fake.run}).Scan(context.Background())
		if report.State == StateDetected {
			t.Fatalf("Homebrew cache must stay read-only: %+v", report)
		}
	})
}

func TestPipScanMissingAndFailures(t *testing.T) {
	f := newPipFixture(t)
	t.Run("no pip module", func(t *testing.T) {
		report := f.scan(t, &fakePip{noPip: true})
		if report.State != StateMissing {
			t.Fatalf("state = %s, want missing", report.State)
		}
	})
	t.Run("cache dir failure", func(t *testing.T) {
		report := f.scan(t, &fakePip{failCache: true})
		if report.State != StateUnknown {
			t.Fatalf("state = %s, want unknown; blockers=%v", report.State, report.Blockers)
		}
		if len(report.Targets) != 0 {
			t.Fatalf("inventory must fail closed")
		}
	})
}

func TestPipActivityLine(t *testing.T) {
	tests := []struct {
		name string
		line string
		want bool
	}{
		{name: "pip script", line: "123 /venv/bin/pip3.12 install demo", want: true},
		{name: "macOS console script", line: "123 /usr/local/Cellar/python@3.15/3.15.2/Frameworks/Python.framework/Versions/3.15/Resources/Python.app/Contents/MacOS/Python /venv/bin/pip3 install demo", want: true},
		{name: "joined module flag", line: "123 /usr/bin/python3 -mpip install demo", want: true},
		{name: "python app module", line: `124 /usr/local/Cellar/python@3.15/3.15.2/Frameworks/Python.framework/Versions/3.15/Resources/Python.app/Contents/MacOS/Python -c import time; time.sleep(4) -m pip`, want: true},
		{name: "python script only", line: "125 python3 demo.py", want: false},
		{name: "self", line: "126 pip3.12 list", want: false},
		{name: "garbage", line: "not-a-pid pip install x", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := pipActivityLine(tc.line, 126); got != tc.want {
				t.Fatalf("got %t, want %t", got, tc.want)
			}
		})
	}
}

func TestPipScanIsReadOnly(t *testing.T) {
	f := newPipFixture(t)
	f.wheel(t, chainOne, "demo-1.0-py3-none-any.whl", 4096)
	before := snapshotTree(t, f.cache)
	f.scan(t, &fakePip{})
	after := snapshotTree(t, f.cache)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("pip scan mutated the cache\nbefore=%v\nafter=%v", before, after)
	}
}
