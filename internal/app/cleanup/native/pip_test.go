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

type fakePip struct {
	cacheByExecutable map[string]string
	prefix            string
	pipVersion        string
	noPip             bool
	failCache         bool
	calls             []string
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
	default:
		return nil, errors.New("unexpected command " + key)
	}
}

type pipFixture struct {
	root   string
	home   string
	cache  string
	python string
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

func (f *pipFixture) wheel(t *testing.T, hash, name string, size int) string {
	t.Helper()
	dir := filepath.Join(f.cache, "wheels", hash)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func (f *pipFixture) scan(t *testing.T, fake *fakePip) PipReport {
	t.Helper()
	fake.cacheByExecutable = map[string]string{f.python: f.cache}
	if fake.pipVersion == "" {
		fake.pipVersion = "25.0"
	}
	return NewPipAdapter(PipOptions{
		Interpreters: []string{f.python},
		Command:      fake.run,
		Now:          func() time.Time { return time.Unix(1700000000, 0) },
	}).Scan(context.Background())
}

func TestPipScanInventoriesWheelsOnly(t *testing.T) {
	f := newPipFixture(t)
	f.wheel(t, "abcdef01", "demo-1.0-py3-none-any.whl", 4096)
	f.wheel(t, "12345678", "other-2.0-py3-none-any.whl", 2048)
	notes := filepath.Join(f.cache, "wheels", "abcdef01", "notes.txt")
	if err := os.WriteFile(notes, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(f.root, "outside-link")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.cache, "wheels", "abcdef01", "linked.whl")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	httpDir := filepath.Join(f.cache, "http-v2", "aa")
	if err := os.MkdirAll(httpDir, 0o755); err != nil {
		t.Fatal(err)
	}
	httpFile := filepath.Join(httpDir, "http-body")
	if err := os.WriteFile(httpFile, make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}

	report := f.scan(t, &fakePip{})
	if report.State != StateDetected {
		t.Fatalf("state = %s, blockers = %v", report.State, report.Blockers)
	}
	if len(report.Targets) != 2 {
		t.Fatalf("targets = %d, want 2", len(report.Targets))
	}
	got := map[string]bool{}
	for _, target := range report.Targets {
		got[target.RelativePath] = true
		if !strings.HasPrefix(target.RelativePath, "wheels/") {
			t.Fatalf("target outside wheels: %s", target.RelativePath)
		}
	}
	if !got["wheels/abcdef01/demo-1.0-py3-none-any.whl"] || !got["wheels/12345678/other-2.0-py3-none-any.whl"] {
		t.Fatalf("unexpected targets: %v", got)
	}
	if report.HTTPCacheRoot == "" {
		t.Fatalf("http cache should be recorded as preserved")
	}
	for _, target := range report.Targets {
		if strings.Contains(target.Path, "http-v2") {
			t.Fatalf("http cache must never be inventoried")
		}
	}
	if len(report.Blocked) != 1 || !strings.Contains(report.Blocked[0].Reason, "symlink") {
		t.Fatalf("symlink should be blocked: %+v", report.Blocked)
	}
	foundNote := false
	for _, object := range report.UnknownObjects {
		if object.RelativePath == "wheels/abcdef01/notes.txt" {
			foundNote = true
		}
	}
	if !foundNote {
		t.Fatalf("notes.txt should be reported unknown: %+v", report.UnknownObjects)
	}
}

func TestPipScanMarksTransientMarkers(t *testing.T) {
	f := newPipFixture(t)
	f.wheel(t, "abcdef01", "demo-1.0-py3-none-any.whl", 4096)
	if err := os.MkdirAll(filepath.Join(f.cache, "wheels", "ffffffff.lock"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.cache, "wheels", "abcdef01", "active.tmp"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	report := f.scan(t, &fakePip{})
	if !report.ActiveTransactions {
		t.Fatalf("transient markers must set active transactions: %+v", report.Blocked)
	}
}

func TestPipScanBlocksHardlinkedWheel(t *testing.T) {
	f := newPipFixture(t)
	first := f.wheel(t, "abcdef01", "demo-1.0-py3-none-any.whl", 4096)
	second := filepath.Join(filepath.Dir(first), "alias.whl")
	if err := os.Link(first, second); err != nil {
		t.Fatal(err)
	}
	report := f.scan(t, &fakePip{})
	if len(report.Targets) != 0 {
		t.Fatalf("hardlinked wheels must not be targets: %+v", report.Targets)
	}
	if len(report.Blocked) != 2 {
		t.Fatalf("both aliases should be blocked: %+v", report.Blocked)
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
		fake := &fakePip{pipVersion: "25.0", cacheByExecutable: map[string]string{
			python: first, other: second,
		}}
		report := NewPipAdapter(PipOptions{Interpreters: []string{python, other}, Command: fake.run}).Scan(context.Background())
		if report.State != StateAmbiguous {
			t.Fatalf("state = %s, want ambiguous; blockers = %v", report.State, report.Blockers)
		}
	})

	t.Run("home root rejected", func(t *testing.T) {
		fake := &fakePip{pipVersion: "25.0", cacheByExecutable: map[string]string{python: root}}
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
		fake := &fakePip{pipVersion: "25.0", prefix: prefix, cacheByExecutable: map[string]string{python: cache}}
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
		fake := &fakePip{pipVersion: "25.0", cacheByExecutable: map[string]string{python: cache}}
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
	f.wheel(t, "abcdef01", "demo-1.0-py3-none-any.whl", 4096)
	before := snapshotTree(t, f.cache)
	f.scan(t, &fakePip{})
	after := snapshotTree(t, f.cache)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("pip scan mutated the cache\nbefore=%v\nafter=%v", before, after)
	}
}
