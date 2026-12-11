package native

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"
)

type brewFixture struct {
	root   string
	prefix string
	cellar string
	repo   string
	cache  string
	brew   string
}

func newBrewFixture(t *testing.T, name string) *brewFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve fixture root: %v", err)
	}
	f := &brewFixture{
		root:   root,
		prefix: filepath.Join(root, name),
		cellar: filepath.Join(root, name, "Cellar"),
		repo:   filepath.Join(root, name, "Homebrew"),
		cache:  filepath.Join(root, "cache-"+name),
	}
	f.brew = filepath.Join(f.prefix, "bin", "brew")
	for _, dir := range []string{filepath.Dir(f.brew), f.cellar, f.repo, f.cache} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	if err := os.WriteFile(f.brew, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("write brew: %v", err)
	}
	return f
}

func (f *brewFixture) cacheFile(t *testing.T, name string, size int) string {
	t.Helper()
	path := filepath.Join(f.cache, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir cache parent: %v", err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatalf("write cache file: %v", err)
	}
	return path
}

// downloadsFile writes a file into the real Homebrew downloads directory.
func (f *brewFixture) downloadsFile(t *testing.T, name string, size int) string {
	t.Helper()
	return f.cacheFile(t, filepath.Join("downloads", name), size)
}

func brewDownloadName(index int, base string) string {
	return fmt.Sprintf("%064x--%s", index+1, base)
}

type fakeBrewCommands struct {
	fixtures   map[string]*brewFixture
	versions   map[string]string
	failArg    map[string]error
	timeoutArg map[string]bool
	calls      []string
}

func newFakeBrew(fixtures ...*brewFixture) *fakeBrewCommands {
	fake := &fakeBrewCommands{
		fixtures:   make(map[string]*brewFixture),
		versions:   make(map[string]string),
		failArg:    make(map[string]error),
		timeoutArg: make(map[string]bool),
	}
	for _, fixture := range fixtures {
		fake.fixtures[fixture.brew] = fixture
		fake.versions[fixture.brew] = "7.0.19"
		if resolved, err := filepath.EvalSymlinks(fixture.brew); err == nil {
			fake.fixtures[resolved] = fixture
			fake.versions[resolved] = "7.0.19"
		}
	}
	return fake
}

func (f *fakeBrewCommands) setVersion(brew, version string) {
	f.versions[brew] = version
	if resolved, err := filepath.EvalSymlinks(brew); err == nil {
		f.versions[resolved] = version
	}
}

func (f *fakeBrewCommands) run(ctx context.Context, executable string, args ...string) ([]byte, error) {
	arg := strings.Join(args, " ")
	f.calls = append(f.calls, executable+" "+arg)
	if f.timeoutArg[arg] {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if err := f.failArg[arg]; err != nil {
		return []byte("native failure"), err
	}
	fixture, ok := f.fixtures[executable]
	if !ok {
		return nil, fmt.Errorf("unexpected executable %s", executable)
	}
	switch arg {
	case "--prefix":
		return []byte(fixture.prefix + "\n"), nil
	case "--cellar":
		return []byte(fixture.cellar + "\n"), nil
	case "--repository":
		return []byte(fixture.repo + "\n"), nil
	case "--cache":
		return []byte(fixture.cache + "\n"), nil
	case "--version":
		return []byte("Homebrew " + f.versions[executable] + "\nHomebrew/homebrew-core (git revision)\n"), nil
	default:
		return nil, fmt.Errorf("unexpected argument %q", arg)
	}
}

func adapterFor(t *testing.T, fake *fakeBrewCommands, fixtures ...*brewFixture) *HomebrewAdapter {
	t.Helper()
	paths := make([]string, 0, len(fixtures))
	caches := make([]string, 0, len(fixtures))
	for _, fixture := range fixtures {
		paths = append(paths, fixture.brew)
		caches = append(caches, fixture.cache)
	}
	return NewHomebrewAdapter(Options{
		BrewPaths:          paths,
		VerifiedCacheRoots: caches,
		Command:            fake.run,
		CommandTimeout:     200 * time.Millisecond,
		MaxEntries:         10000,
		Now:                func() time.Time { return time.Unix(1700000000, 0) },
	})
}

func proposalsByRule(report Report, rule string) []CleanupProposal {
	var matches []CleanupProposal
	for _, proposal := range report.Proposals {
		if proposal.RuleID == rule {
			matches = append(matches, proposal)
		}
	}
	return matches
}

func TestHomebrewMultipleInstallationsAndConfiguredCache(t *testing.T) {
	intel := newBrewFixture(t, "intel")
	arm := newBrewFixture(t, "arm")
	intel.cacheFile(t, "alpha--1.0.tar.gz", 4096)
	arm.cacheFile(t, "beta--2.0.bottle.tar.gz", 8192)
	intelFile := filepath.Join(intel.cellar, "alpha", "1.0", "bin", "alpha")
	if err := os.MkdirAll(filepath.Dir(intelFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(intelFile, make([]byte, 1234), 0o755); err != nil {
		t.Fatal(err)
	}

	fake := newFakeBrew(intel, arm)
	report := adapterFor(t, fake, intel, arm).Scan(context.Background())

	if report.State != StateDetected {
		t.Fatalf("report state = %s, want detected; blockers=%v", report.State, report.Blockers)
	}
	if len(report.Installations) != 2 {
		t.Fatalf("installations = %d, want 2", len(report.Installations))
	}
	for _, installation := range report.Installations {
		if installation.CacheRoot == installation.Prefix {
			t.Fatalf("cache was not taken from configured brew --cache: %+v", installation)
		}
		if installation.CacheState != StateDetected {
			t.Fatalf("cache state = %s, blockers=%v", installation.CacheState, installation.Blockers)
		}
		var cacheEvidence string
		for _, evidence := range installation.Evidence {
			if evidence.Key == "cache_root" {
				cacheEvidence = evidence.Value
			}
		}
		if cacheEvidence == "" || cacheEvidence != installation.CacheRoot {
			t.Fatalf("cache root evidence = %q, want %q", cacheEvidence, installation.CacheRoot)
		}
	}
	if len(report.ProtectedRoots) != 2 {
		t.Fatalf("protected roots = %v, want both Cellars", report.ProtectedRoots)
	}
	artifacts := proposalsByRule(report, ruleCacheArtifact)
	if len(artifacts) != 2 {
		t.Fatalf("artifact proposals = %d, want 2", len(artifacts))
	}
	for _, proposal := range artifacts {
		if strings.HasPrefix(proposal.Target.Path, intel.cellar) || strings.HasPrefix(proposal.Target.Path, arm.cellar) {
			t.Fatalf("Cellar content entered proposals: %+v", proposal)
		}
		if proposal.ExecutionAllowed {
			t.Fatal("proposal unexpectedly executable")
		}
	}
	if report.Preview.State != PreviewUnknown {
		t.Fatalf("preview state = %s, want unknown", report.Preview.State)
	}
}

func TestHomebrewSymlinkEscapesAreNotFollowed(t *testing.T) {
	fixture := newBrewFixture(t, "intel")
	fixture.cacheFile(t, "inside--1.0.tar.gz", 1024)
	outside := filepath.Join(fixture.root, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(outside, "secret.bin")
	if err := os.WriteFile(secret, make([]byte, 16384), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../outside", filepath.Join(fixture.cache, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("inside--1.0.tar.gz", filepath.Join(fixture.cache, "internal-link")); err != nil {
		t.Fatal(err)
	}

	report := adapterFor(t, newFakeBrew(fixture), fixture).Scan(context.Background())
	if len(proposalsByRule(report, ruleCacheArtifact)) != 1 {
		t.Fatalf("regular artifact count wrong: %+v", report.Proposals)
	}
	symlinks := proposalsByRule(report, ruleCacheSymlink)
	if len(symlinks) != 2 {
		t.Fatalf("symlink proposals = %d, want 2", len(symlinks))
	}
	escaped := 0
	for _, proposal := range symlinks {
		if proposal.ExecutionAllowed || proposal.OperationType != OperationNone {
			t.Fatalf("symlink was treated as removable: %+v", proposal)
		}
		if strings.Contains(proposal.BlockedReason, "escapes the canonical cache root") {
			escaped++
		}
		if proposal.Target.Path == secret {
			t.Fatal("outside target was followed into inventory")
		}
	}
	if escaped != 1 {
		t.Fatalf("escape classification count = %d, want 1", escaped)
	}
	unknownEscapes := 0
	for _, object := range report.UnknownObjects {
		if object.RelativePath == "escape" && strings.Contains(object.Reason, "escapes") {
			unknownEscapes++
		}
	}
	if unknownEscapes != 1 {
		t.Fatalf("unknown escape objects = %d, want 1", unknownEscapes)
	}
}

func TestHomebrewHardlinksCountOnce(t *testing.T) {
	fixture := newBrewFixture(t, "intel")
	first := fixture.cacheFile(t, "a--1.0.tar.gz", 8192)
	if err := os.Link(first, filepath.Join(fixture.cache, "b--1.0.tar.gz")); err != nil {
		t.Fatal(err)
	}

	report := adapterFor(t, newFakeBrew(fixture), fixture).Scan(context.Background())
	artifacts := proposalsByRule(report, ruleCacheArtifact)
	if len(artifacts) != 2 {
		t.Fatalf("artifact proposals = %d, want 2", len(artifacts))
	}
	var sum uint64
	for _, proposal := range artifacts {
		sum += proposal.ObservedAllocatedBytes
		if proposal.Reclaim.State != "unknown" {
			t.Fatalf("hardlinked file got a reclaim estimate: %+v", proposal.Reclaim)
		}
		if !strings.Contains(proposal.Reclaim.Basis, "multiply-linked") {
			t.Fatalf("hardlink basis missing: %q", proposal.Reclaim.Basis)
		}
	}
	if sum == 0 {
		t.Fatal("observed allocated bytes were not counted for the hardlink pair")
	}
	if sum != artifacts[0].ObservedAllocatedBytes {
		t.Fatalf("hardlink allocated bytes counted more than once: %d vs %d", sum, artifacts[0].ObservedAllocatedBytes)
	}
}

func TestHomebrewUnknownObjectsAreExplicit(t *testing.T) {
	fixture := newBrewFixture(t, "intel")
	fifo := filepath.Join(fixture.cache, "strange.pipe")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}

	report := adapterFor(t, newFakeBrew(fixture), fixture).Scan(context.Background())
	unknown := proposalsByRule(report, ruleCacheUnknown)
	if len(unknown) != 1 {
		t.Fatalf("unknown proposals = %d, want 1", len(unknown))
	}
	if unknown[0].Risk != RiskUnknown || unknown[0].OperationType != OperationNone {
		t.Fatalf("unknown object was classified as removable: %+v", unknown[0])
	}
	if len(report.UnknownObjects) != 1 || report.UnknownObjects[0].Kind != "unknown" {
		t.Fatalf("unknown objects not reported: %+v", report.UnknownObjects)
	}
}

func TestHomebrewActiveTransactionsBlockProposals(t *testing.T) {
	fixture := newBrewFixture(t, "intel")
	fixture.cacheFile(t, "ok--1.0.tar.gz", 1024)
	fixture.cacheFile(t, "pending--2.0.tar.gz.incomplete", 512)
	fixture.cacheFile(t, "locked--3.0.tar.gz.lock", 1)

	report := adapterFor(t, newFakeBrew(fixture), fixture).Scan(context.Background())
	if len(report.Installations) != 1 || !report.Installations[0].ActiveTransactions {
		t.Fatalf("active transaction not detected: %+v", report.Installations)
	}
	if len(proposalsByRule(report, ruleIncompleteDownload)) != 1 {
		t.Fatal("incomplete download not classified")
	}
	if len(proposalsByRule(report, ruleCacheLock)) != 1 {
		t.Fatal("lock file not classified")
	}
	for _, proposal := range report.Proposals {
		if proposal.ExecutionAllowed || proposal.PreconditionsVerified {
			t.Fatalf("proposal passed protection during active transaction: %+v", proposal)
		}
		if !strings.Contains(proposal.BlockedReason, "active package transaction") {
			t.Fatalf("blocked reason missing transaction evidence: %q", proposal.BlockedReason)
		}
	}
}

func TestHomebrewUnsupportedVersionNeverUsesPreview(t *testing.T) {
	fixture := newBrewFixture(t, "intel")
	fixture.cacheFile(t, "alpha--1.0.tar.gz", 1024)
	fake := newFakeBrew(fixture)
	fake.setVersion(fixture.brew, "3.6.0")

	report := adapterFor(t, fake, fixture).Scan(context.Background())
	if report.State != StateUnsupported {
		t.Fatalf("report state = %s, want unsupported", report.State)
	}
	if report.Preview.State != PreviewUnsupported {
		t.Fatalf("preview state = %s, want unsupported", report.Preview.State)
	}
	if len(report.Proposals) != 0 {
		t.Fatalf("unsupported installation was inventoried: %d proposals", len(report.Proposals))
	}
	for _, call := range fake.calls {
		if strings.Contains(call, "cleanup") {
			t.Fatalf("preview command was executed: %s", call)
		}
	}
}

func TestHomebrewMixedSupportedAndUnsupportedInstallationsIsPartial(t *testing.T) {
	supported := newBrewFixture(t, "intel")
	unsupported := newBrewFixture(t, "arm")
	supported.cacheFile(t, "alpha--1.0.tar.gz", 512)
	unsupported.cacheFile(t, "beta--2.0.tar.gz", 512)
	fake := newFakeBrew(supported, unsupported)
	fake.setVersion(unsupported.brew, "3.6.0")

	report := adapterFor(t, fake, supported, unsupported).Scan(context.Background())
	if report.State != StatePartial {
		t.Fatalf("mixed report state = %s, want partial", report.State)
	}
	if len(report.Installations) != 2 {
		t.Fatalf("installations = %d, want 2", len(report.Installations))
	}
}

func TestHomebrewDuplicatePrefixIsAmbiguous(t *testing.T) {
	fixture := newBrewFixture(t, "intel")
	alt := filepath.Join(fixture.prefix, "bin", "brew-alt")
	if err := os.WriteFile(alt, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fake := newFakeBrew(fixture)
	fake.fixtures[alt] = fixture
	fake.versions[alt] = "7.0.19"
	if resolved, err := filepath.EvalSymlinks(alt); err == nil {
		fake.fixtures[resolved] = fixture
		fake.versions[resolved] = "7.0.19"
	}
	adapter := NewHomebrewAdapter(Options{
		BrewPaths: []string{fixture.brew, alt}, VerifiedCacheRoots: []string{fixture.cache}, Command: fake.run,
		CommandTimeout: time.Second, MaxEntries: 100,
	})
	report := adapter.Scan(context.Background())
	if len(report.Installations) != 2 {
		t.Fatalf("installations = %d, want 2", len(report.Installations))
	}
	for _, installation := range report.Installations {
		if installation.State != StateAmbiguous {
			t.Fatalf("state = %s, want ambiguous; blockers=%v", installation.State, installation.Blockers)
		}
	}
	if report.State != StateAmbiguous {
		t.Fatalf("report state = %s, want ambiguous", report.State)
	}
}

func TestHomebrewCommandFailureAndTimeout(t *testing.T) {
	t.Run("version failure", func(t *testing.T) {
		fixture := newBrewFixture(t, "intel")
		fixture.cacheFile(t, "alpha--1.0.tar.gz", 1024)
		fake := newFakeBrew(fixture)
		fake.failArg["--version"] = errors.New("brew failed")
		report := adapterFor(t, fake, fixture).Scan(context.Background())
		if report.State != StateUnknown {
			t.Fatalf("report state = %s, want unknown", report.State)
		}
		if len(report.Proposals) != 0 {
			t.Fatalf("unverified installation was inventoried: %d proposals", len(report.Proposals))
		}
	})

	t.Run("prefix failure", func(t *testing.T) {
		fixture := newBrewFixture(t, "intel")
		fixture.cacheFile(t, "alpha--1.0.tar.gz", 1024)
		fake := newFakeBrew(fixture)
		fake.failArg["--prefix"] = errors.New("boom")
		report := adapterFor(t, fake, fixture).Scan(context.Background())
		if len(report.Proposals) != 0 {
			t.Fatalf("proposals = %d, want 0 after detection failure", len(report.Proposals))
		}
		if report.State != StateUnknown {
			t.Fatalf("report state = %s, want unknown", report.State)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		fixture := newBrewFixture(t, "intel")
		fake := newFakeBrew(fixture)
		fake.timeoutArg["--prefix"] = true
		adapter := NewHomebrewAdapter(Options{
			BrewPaths:      []string{fixture.brew},
			Command:        fake.run,
			CommandTimeout: 20 * time.Millisecond,
			MaxEntries:     100,
		})
		start := time.Now()
		report := adapter.Scan(context.Background())
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("timeout was not enforced: %s", elapsed)
		}
		if len(report.Installations) != 1 || report.Installations[0].State != StateUnknown {
			t.Fatalf("timeout state wrong: %+v", report.Installations)
		}
		if !strings.Contains(strings.Join(report.Installations[0].Blockers, " "), "timed out") {
			t.Fatalf("timeout blocker missing: %v", report.Installations[0].Blockers)
		}
	})
}

func TestHomebrewIncompleteInventoryIsPartial(t *testing.T) {
	fixture := newBrewFixture(t, "intel")
	fixture.cacheFile(t, "readable--1.0.tar.gz", 1024)
	locked := filepath.Join(fixture.cache, "locked-dir")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	fixture.cacheFile(t, "locked-dir/hidden.tar.gz", 2048)
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	fake := newFakeBrew(fixture)
	adapter := NewHomebrewAdapter(Options{
		BrewPaths: []string{fixture.brew}, VerifiedCacheRoots: []string{fixture.cache}, Command: fake.run,
		CommandTimeout: time.Second, MaxEntries: 10000,
	})
	report := adapter.Scan(context.Background())
	if os.Geteuid() != 0 {
		if report.State != StatePartial {
			t.Fatalf("report state = %s, want partial; notes=%v", report.State, report.Blockers)
		}
		if len(proposalsByRule(report, ruleCacheArtifact)) != 1 {
			t.Fatalf("readable artifact lost on partial inventory: %+v", report.Proposals)
		}
	}

	budgetFake := newFakeBrew(fixture)
	budget := NewHomebrewAdapter(Options{
		BrewPaths: []string{fixture.brew}, VerifiedCacheRoots: []string{fixture.cache}, Command: budgetFake.run,
		CommandTimeout: time.Second, MaxEntries: 1,
	})
	budgetReport := budget.Scan(context.Background())
	if budgetReport.State != StatePartial {
		t.Fatalf("budget state = %s, want partial", budgetReport.State)
	}
}

func TestHomebrewProtectedCellarAndUnsafeCacheRoots(t *testing.T) {
	t.Run("cache equals cellar", func(t *testing.T) {
		fixture := newBrewFixture(t, "intel")
		installed := filepath.Join(fixture.cellar, "pkg", "1.0", "bin", "pkg")
		if err := os.MkdirAll(filepath.Dir(installed), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(installed, make([]byte, 4096), 0o755); err != nil {
			t.Fatal(err)
		}
		fixture.cache = fixture.cellar
		report := adapterFor(t, newFakeBrew(fixture), fixture).Scan(context.Background())
		if len(report.Installations) != 1 || report.Installations[0].CacheState != StateUnsupported {
			t.Fatalf("unsafe cache root not rejected: %+v", report.Installations)
		}
		if len(report.Proposals) != 0 {
			t.Fatalf("protected Cellar produced proposals: %+v", report.Proposals)
		}
		if len(report.ProtectedRoots) != 1 || report.ProtectedRoots[0] != fixture.cellar {
			t.Fatalf("Cellar not recorded as protected: %v", report.ProtectedRoots)
		}
	})

	t.Run("cache root symlink", func(t *testing.T) {
		fixture := newBrewFixture(t, "intel")
		target := fixture.cache
		link := filepath.Join(fixture.root, "cache-link")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		fixture.cache = link
		report := adapterFor(t, newFakeBrew(fixture), fixture).Scan(context.Background())
		if report.Installations[0].CacheState != StateAmbiguous {
			t.Fatalf("cache symlink state = %s, want ambiguous", report.Installations[0].CacheState)
		}
		if len(report.Proposals) != 0 {
			t.Fatalf("cache symlink produced proposals: %+v", report.Proposals)
		}
	})

	t.Run("missing cache", func(t *testing.T) {
		fixture := newBrewFixture(t, "intel")
		fixture.cache = filepath.Join(fixture.root, "absent-cache")
		report := adapterFor(t, newFakeBrew(fixture), fixture).Scan(context.Background())
		if report.Installations[0].CacheState != StateMissing {
			t.Fatalf("missing cache state = %s", report.Installations[0].CacheState)
		}
		if len(report.Proposals) != 0 {
			t.Fatalf("missing cache produced proposals: %+v", report.Proposals)
		}
	})
}

type fileState struct {
	Mode       os.FileMode
	Size       int64
	ModTime    int64
	Inode      uint64
	LinkTarget string
}

func snapshotTree(t *testing.T, root string) map[string]fileState {
	t.Helper()
	snapshot := make(map[string]fileState)
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		state := fileState{Mode: info.Mode(), Size: info.Size(), ModTime: info.ModTime().UnixNano()}
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			state.Inode = uint64(stat.Ino)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			state.LinkTarget, _ = os.Readlink(path)
		}
		snapshot[rel] = state
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	return snapshot
}

func TestHomebrewDiscoveryIsZeroMutation(t *testing.T) {
	fixture := newBrewFixture(t, "intel")
	fixture.cacheFile(t, "alpha--1.0.tar.gz", 4096)
	fixture.cacheFile(t, "pending--2.0.tar.gz.incomplete", 512)
	if err := os.Symlink("alpha--1.0.tar.gz", filepath.Join(fixture.cache, "alias")); err != nil {
		t.Fatal(err)
	}
	before := snapshotTree(t, fixture.root)
	fake := newFakeBrew(fixture)

	first := adapterFor(t, fake, fixture).Scan(context.Background())
	second := adapterFor(t, fake, fixture).Scan(context.Background())
	after := snapshotTree(t, fixture.root)

	if !reflect.DeepEqual(before, after) {
		t.Fatalf("discovery mutated the cache tree\nbefore=%v\nafter=%v", before, after)
	}
	for _, call := range fake.calls {
		for _, forbidden := range []string{"cleanup", "autoremove", "prune", "install", "update"} {
			if strings.Contains(call, forbidden) {
				t.Fatalf("forbidden native command executed: %s", call)
			}
		}
	}
	if first.Installations[0].CacheCanonicalRoot != second.Installations[0].CacheCanonicalRoot {
		t.Fatal("canonical cache root unstable")
	}
}

func TestProposalContractAndStableIDs(t *testing.T) {
	fixture := newBrewFixture(t, "intel")
	path := fixture.cacheFile(t, "alpha--1.0.tar.gz", 4096)
	fake := newFakeBrew(fixture)
	report := adapterFor(t, fake, fixture).Scan(context.Background())

	artifacts := proposalsByRule(report, ruleCacheArtifact)
	if len(artifacts) != 1 {
		t.Fatalf("artifact proposals = %d, want 1", len(artifacts))
	}
	proposal := artifacts[0]
	if proposal.ProposalID == "" || proposal.CandidateID == "" || proposal.AdapterID != HomebrewAdapterID || proposal.AdapterVersion != HomebrewAdapterVersion {
		t.Fatalf("identity fields missing: %+v", proposal)
	}
	if proposal.OperationType != OperationRemoveCacheArtifact || proposal.Risk != RiskCacheArtifact {
		t.Fatalf("classification wrong: %+v", proposal)
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	if proposal.Target.Path != canonical || proposal.Target.RelativePath != "alpha--1.0.tar.gz" || proposal.Target.Inode == 0 {
		t.Fatalf("target identity incomplete: %+v", proposal.Target)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	stat := info.Sys().(*syscall.Stat_t)
	expected, _ := allocatedBytes(stat.Blocks)
	if proposal.ObservedAllocatedBytes != expected {
		t.Fatalf("observed allocated = %d, want %d", proposal.ObservedAllocatedBytes, expected)
	}
	if proposal.Reclaim.State != "estimated" || proposal.Reclaim.MinBytes == nil || *proposal.Reclaim.MinBytes != 0 || proposal.Reclaim.MaxBytes == nil || *proposal.Reclaim.MaxBytes != expected {
		t.Fatalf("reclaim estimate wrong: %+v", proposal.Reclaim)
	}
	if len(proposal.Preconditions) == 0 || proposal.PreconditionsVerified {
		t.Fatalf("preconditions must exist and stay unverified: %+v", proposal)
	}
	if proposal.VerificationState != VerificationUnverified {
		t.Fatalf("verification state = %s", proposal.VerificationState)
	}
	if proposal.BlockedReason == "" || proposal.ExecutionAllowed {
		t.Fatalf("proposal is not blocked: %+v", proposal)
	}
	if len(proposal.Evidence) == 0 {
		t.Fatal("proposal has no evidence")
	}
	if strings.Contains(proposal.ProposalID+proposal.CandidateID, fixture.root) {
		t.Fatal("stable ID leaked a machine path")
	}

	second := adapterFor(t, newFakeBrew(fixture), fixture).Scan(context.Background())
	secondArtifact := proposalsByRule(second, ruleCacheArtifact)[0]
	if proposal.ProposalID != secondArtifact.ProposalID || proposal.CandidateID != secondArtifact.CandidateID {
		t.Fatalf("IDs are not stable: %q/%q vs %q/%q",
			proposal.ProposalID, proposal.CandidateID, secondArtifact.ProposalID, secondArtifact.CandidateID)
	}
}

func TestHomebrewMissingInstallation(t *testing.T) {
	root := t.TempDir()
	adapter := NewHomebrewAdapter(Options{
		BrewPaths: []string{filepath.Join(root, "absent", "bin", "brew")},
		Command: func(context.Context, string, ...string) ([]byte, error) {
			t.Fatal("command must not run for missing installation")
			return nil, nil
		},
	})
	report := adapter.Scan(context.Background())
	if report.State != StateMissing {
		t.Fatalf("state = %s, want missing", report.State)
	}
	if len(report.Installations) != 0 || len(report.Proposals) != 0 {
		t.Fatalf("missing installation produced data: %+v", report)
	}
}

func TestParseBrewVersion(t *testing.T) {
	tests := []struct {
		input string
		major int
		ok    bool
	}{
		{"Homebrew 7.0.19-53-gf598d61", 7, true},
		{"Homebrew 4.3.0\nHomebrew/homebrew-core", 4, true},
		{"Homebrew 4.2.0-1", 4, true},
		{"Homebrew", 0, false},
		{"not homebrew 4.2.0", 0, false},
		{"", 0, false},
	}
	for _, test := range tests {
		major, ok := parseBrewVersion(test.input)
		if major != test.major || ok != test.ok {
			t.Errorf("parseBrewVersion(%q) = %d,%t want %d,%t", test.input, major, ok, test.major, test.ok)
		}
	}
}

func TestCacheEntriesSortedByReadDir(t *testing.T) {
	// os.ReadDir guarantees sorted names; this guards deterministic proposal order.
	fixture := newBrewFixture(t, "intel")
	for _, name := range []string{"c--3.tar.gz", "a--1.tar.gz", "b--2.tar.gz"} {
		fixture.cacheFile(t, name, 128)
	}
	report := adapterFor(t, newFakeBrew(fixture), fixture).Scan(context.Background())
	var names []string
	for _, proposal := range proposalsByRule(report, ruleCacheArtifact) {
		names = append(names, proposal.Target.RelativePath)
	}
	sorted := append([]string{}, names...)
	sort.Strings(sorted)
	if !reflect.DeepEqual(names, sorted) {
		t.Fatalf("proposal order = %v, want %v", names, sorted)
	}
	if strings.Join(names, ",") != "a--1.tar.gz,b--2.tar.gz,c--3.tar.gz" {
		t.Fatalf("unexpected cache order: %v", names)
	}
}

func TestWithinContainment(t *testing.T) {
	tests := []struct {
		root, path string
		want       bool
	}{
		{"/", "/", true},
		{"/", "/Users", true},
		{"/a", "/a", true},
		{"/a", "/a/b", true},
		{"/a", "/ab", false},
		{"/a/b", "/a/bc", false},
		{"", "/a", false},
		{"relative", "relative/x", false},
		{"/a", "relative", false},
		{"/a", "/", false},
	}
	for _, test := range tests {
		if got := within(test.root, test.path); got != test.want {
			t.Errorf("within(%q, %q) = %t, want %t", test.root, test.path, got, test.want)
		}
	}
}

func TestHomebrewCacheBoundaryRejections(t *testing.T) {
	scanWith := func(t *testing.T, fixture *brewFixture) Report {
		t.Helper()
		return adapterFor(t, newFakeBrew(fixture), fixture).Scan(context.Background())
	}

	t.Run("filesystem root", func(t *testing.T) {
		fixture := newBrewFixture(t, "intel")
		fixture.cache = "/"
		report := scanWith(t, fixture)
		if report.Installations[0].CacheState != StateUnsupported {
			t.Fatalf("cache state = %s, want unsupported", report.Installations[0].CacheState)
		}
		if len(report.Proposals) != 0 {
			t.Fatalf("filesystem root produced proposals: %+v", report.Proposals)
		}
	})

	t.Run("relative path", func(t *testing.T) {
		fixture := newBrewFixture(t, "intel")
		fixture.cache = "relative/cache"
		report := scanWith(t, fixture)
		if report.Installations[0].CacheState != StateUnsupported {
			t.Fatalf("cache state = %s, want unsupported", report.Installations[0].CacheState)
		}
		if len(report.Proposals) != 0 {
			t.Fatalf("relative cache produced proposals: %+v", report.Proposals)
		}
	})

	t.Run("home and protected directories", func(t *testing.T) {
		for _, path := range []string{"", "Documents", "Library/CloudStorage"} {
			t.Run(path, func(t *testing.T) {
				fixture := newBrewFixture(t, "intel")
				home := filepath.Join(fixture.root, "home")
				for _, dir := range []string{filepath.Join(home, "Documents"), filepath.Join(home, "Library", "CloudStorage")} {
					if err := os.MkdirAll(dir, 0o755); err != nil {
						t.Fatal(err)
					}
				}
				t.Setenv("HOME", home)
				fixture.cache = home
				if path != "" {
					fixture.cache = filepath.Join(home, path)
				}
				report := scanWith(t, fixture)
				if report.Installations[0].CacheState != StateUnsupported {
					t.Fatalf("cache %s state = %s, want unsupported", fixture.cache, report.Installations[0].CacheState)
				}
				if len(report.Proposals) != 0 {
					t.Fatalf("protected directory produced proposals: %+v", report.Proposals)
				}
			})
		}
	})

	t.Run("repository", func(t *testing.T) {
		fixture := newBrewFixture(t, "intel")
		fixture.cache = fixture.repo
		report := scanWith(t, fixture)
		if report.Installations[0].CacheState != StateUnsupported {
			t.Fatalf("cache state = %s, want unsupported", report.Installations[0].CacheState)
		}
	})

	t.Run("custom root without verified scope", func(t *testing.T) {
		fixture := newBrewFixture(t, "intel")
		fixture.cacheFile(t, "alpha--1.0.tar.gz", 128)
		adapter := NewHomebrewAdapter(Options{
			BrewPaths: []string{fixture.brew}, Command: newFakeBrew(fixture).run,
			CommandTimeout: time.Second, MaxEntries: 100,
		})
		report := adapter.Scan(context.Background())
		if report.Installations[0].CacheState != StateUnsupported {
			t.Fatalf("cache state = %s, want unsupported", report.Installations[0].CacheState)
		}
		if len(report.Proposals) != 0 {
			t.Fatalf("unverified custom root was inventoried: %+v", report.Proposals)
		}
	})

	t.Run("symlinked ancestor", func(t *testing.T) {
		fixture := newBrewFixture(t, "intel")
		real := filepath.Join(fixture.root, "real-cache")
		if err := os.MkdirAll(filepath.Join(real, "cache"), 0o755); err != nil {
			t.Fatal(err)
		}
		alias := filepath.Join(fixture.root, "alias")
		if err := os.Symlink(real, alias); err != nil {
			t.Fatal(err)
		}
		fixture.cache = filepath.Join(alias, "cache")
		report := scanWith(t, fixture)
		if report.Installations[0].CacheState != StateUnsupported {
			t.Fatalf("cache state = %s, want unsupported", report.Installations[0].CacheState)
		}
		if !strings.Contains(strings.Join(report.Installations[0].Blockers, " "), "symlink in root ancestry") {
			t.Fatalf("ancestor rejection missing: %v", report.Installations[0].Blockers)
		}
	})

	t.Run("overlaps another installation", func(t *testing.T) {
		first := newBrewFixture(t, "intel")
		second := newBrewFixture(t, "arm")
		first.cache = second.cellar
		report := adapterFor(t, newFakeBrew(first, second), first, second).Scan(context.Background())
		if report.Installations[0].CacheState != StateUnsupported {
			t.Fatalf("overlapping cache state = %s, want unsupported", report.Installations[0].CacheState)
		}
		if len(report.Proposals) != 0 {
			t.Fatalf("overlapping cache produced proposals: %+v", report.Proposals)
		}
	})

	t.Run("unresolved protected root", func(t *testing.T) {
		first := newBrewFixture(t, "intel")
		second := newBrewFixture(t, "arm")
		if err := os.RemoveAll(second.cellar); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(second.root, "absent-cellar"), second.cellar); err != nil {
			t.Fatal(err)
		}
		report := adapterFor(t, newFakeBrew(first, second), first, second).Scan(context.Background())
		if report.Installations[0].CacheState != StateUnsupported {
			t.Fatalf("cache state = %s, want unsupported", report.Installations[0].CacheState)
		}
		if !strings.Contains(strings.Join(report.Installations[0].Blockers, " "), "protected root unresolved") {
			t.Fatalf("unresolved protected root not reported: %v", report.Installations[0].Blockers)
		}
	})
}

func TestHomebrewSharedCacheRootInventoriedOnce(t *testing.T) {
	first := newBrewFixture(t, "intel")
	second := newBrewFixture(t, "arm")
	second.cache = first.cache
	first.cacheFile(t, "alpha--1.0.tar.gz", 2048)

	report := adapterFor(t, newFakeBrew(first, second), first, second).Scan(context.Background())
	artifacts := proposalsByRule(report, ruleCacheArtifact)
	if len(artifacts) != 1 {
		t.Fatalf("artifact proposals = %d, want 1 (shared root counted once): %+v", len(artifacts), report.Proposals)
	}
	if !strings.Contains(strings.Join(report.Blockers, " "), "shared Homebrew cache root") {
		t.Fatalf("shared root not reported: %v", report.Blockers)
	}
	shared := report.Installations[1]
	if !strings.Contains(strings.Join(shared.Blockers, " "), "shared with installation") {
		t.Fatalf("shared installation not marked: %v", shared.Blockers)
	}
}

func TestHomebrewArtifactClassificationRequiresEvidence(t *testing.T) {
	fixture := newBrewFixture(t, "intel")
	fixture.cacheFile(t, "alpha--1.0.tar.gz", 1024)
	fixture.cacheFile(t, "cask--tool--2.0.dmg", 1024)
	fixture.cacheFile(t, "alpha-1.0.tar.gz", 1024)
	fixture.cacheFile(t, "notes.txt", 64)
	fixture.cacheFile(t, "pending--2.0.tar.gz.incomplete", 128)
	fixture.cacheFile(t, "pending--2.0.tar.gz.lock", 1)
	fifo := filepath.Join(fixture.cache, "pipe--1.0.tar.gz")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	if err := os.Symlink("alpha--1.0.tar.gz", filepath.Join(fixture.cache, "alias")); err != nil {
		t.Fatal(err)
	}

	report := adapterFor(t, newFakeBrew(fixture), fixture).Scan(context.Background())
	artifacts := proposalsByRule(report, ruleCacheArtifact)
	if len(artifacts) != 2 {
		t.Fatalf("artifact proposals = %d, want 2: %+v", len(artifacts), report.Proposals)
	}
	unknown := proposalsByRule(report, ruleCacheUnknown)
	if len(unknown) != 3 {
		t.Fatalf("unknown proposals = %d, want 3: %+v", len(unknown), report.Proposals)
	}
	for _, proposal := range unknown {
		if proposal.OperationType != OperationNone || proposal.Risk != RiskUnknown || proposal.ExecutionAllowed {
			t.Fatalf("unrecognized regular file was classified as removable: %+v", proposal)
		}
		if proposal.Target.RelativePath == "alias" {
			t.Fatal("symlink classified as unknown regular file")
		}
	}
	if len(proposalsByRule(report, ruleIncompleteDownload)) != 1 || len(proposalsByRule(report, ruleCacheLock)) != 1 {
		t.Fatalf("lock or incomplete download not preserved: %+v", report.Proposals)
	}
	if len(proposalsByRule(report, ruleCacheSymlink)) != 1 {
		t.Fatalf("symlink not preserved: %+v", report.Proposals)
	}
}

func TestHomebrewInventoryUsesContentAddressedDownloads(t *testing.T) {
	fixture := newBrewFixture(t, "intel")
	bottle := fixture.downloadsFile(t, brewDownloadName(0, "alpha-1.0.tar.gz"), 4096)
	cask := fixture.downloadsFile(t, brewDownloadName(1, "tool-2.0.dmg"), 8192)
	formula := fixture.downloadsFile(t, brewDownloadName(2, "alpha.rb"), 128)
	binary := fixture.downloadsFile(t, brewDownloadName(3, "tool-darwin-x64"), 256)
	incomplete := fixture.downloadsFile(t, brewDownloadName(4, "beta-1.0.tar.gz")+".incomplete", 64)
	lock := fixture.downloadsFile(t, brewDownloadName(5, "gamma-1.0.tar.gz")+".lock", 1)
	if err := os.Symlink("../"+filepath.Base(bottle), filepath.Join(fixture.cache, "alpha--1.0.tar.gz")); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(fixture.cellar, "alpha", "1.0", "bin", "alpha")
	if err := os.MkdirAll(filepath.Dir(installed), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(installed, []byte("installed"), 0o755); err != nil {
		t.Fatal(err)
	}

	report := adapterFor(t, newFakeBrew(fixture), fixture).Scan(context.Background())
	if report.State != StateDetected || report.Inventory == nil {
		t.Fatalf("inventory missing: state=%s blockers=%v", report.State, report.Blockers)
	}
	inventory := report.Inventory
	if inventory.CanonicalRoot != fixture.cache || inventory.Device == 0 || inventory.Inode == 0 {
		t.Fatalf("inventory root identity: %+v", inventory)
	}
	if len(inventory.Targets) != 2 {
		t.Fatalf("targets = %+v, want bottle and cask", inventory.Targets)
	}
	want := map[string]bool{filepath.Base(bottle): true, filepath.Base(cask): true}
	for _, target := range inventory.Targets {
		if !want[filepath.Base(target.Path)] {
			t.Fatalf("unexpected target %q", target.Path)
		}
		if !IsHomebrewCacheArtifactPath(target.RelativePath) {
			t.Fatalf("target fails the shared path gate: %q", target.RelativePath)
		}
		if target.ParentDevice != inventory.Device || target.ParentInode == 0 || target.LinkCount != 1 {
			t.Fatalf("target identity incomplete: %+v", target)
		}
	}
	if len(inventory.Directories) != 1 || inventory.Directories[0].RelativePath != "downloads" ||
		!IsHomebrewDownloadsDirectoryPath(inventory.Directories[0].RelativePath) {
		t.Fatalf("downloads directory identity: %+v", inventory.Directories)
	}
	blocked := make(map[string]string)
	for _, item := range inventory.Blocked {
		blocked[filepath.Base(item.RelativePath)] = item.Reason
	}
	for _, path := range []string{filepath.Base(formula), filepath.Base(binary), filepath.Base(incomplete), filepath.Base(lock)} {
		reason, ok := blocked[path]
		if !ok {
			t.Fatalf("preserved download %q was neither a target nor blocked: %+v", path, inventory.Blocked)
		}
		if reason == "" {
			t.Fatalf("blocked download %q has no reason", path)
		}
	}
	if _, ok := blocked[filepath.Base(bottle)]; ok {
		t.Fatalf("eligible target reported blocked: %+v", inventory.Blocked)
	}
	if !inventory.ActiveTransactions {
		t.Fatal("incomplete download must mark active transactions")
	}
	for _, target := range inventory.Targets {
		if target.Path == installed {
			t.Fatal("Cellar content became an executable target")
		}
	}
}

func TestHomebrewInventoryRequiresOneRoot(t *testing.T) {
	intel := newBrewFixture(t, "intel")
	arm := newBrewFixture(t, "arm")
	intel.downloadsFile(t, brewDownloadName(0, "alpha-1.0.tar.gz"), 512)
	arm.downloadsFile(t, brewDownloadName(1, "beta-2.0.tar.gz"), 512)

	report := adapterFor(t, newFakeBrew(intel, arm), intel, arm).Scan(context.Background())
	if report.Inventory != nil {
		t.Fatalf("multiple distinct roots must not produce one plan inventory: %+v", report.Inventory)
	}
	if !strings.Contains(strings.Join(report.Blockers, " "), "multiple Homebrew cache roots") {
		t.Fatalf("multiple roots not reported: %v", report.Blockers)
	}
}

func TestHomebrewInventorySharedRootCountedOnce(t *testing.T) {
	first := newBrewFixture(t, "intel")
	second := newBrewFixture(t, "arm")
	second.cache = first.cache
	first.downloadsFile(t, brewDownloadName(0, "alpha-1.0.tar.gz"), 512)

	report := adapterFor(t, newFakeBrew(first, second), first, second).Scan(context.Background())
	if report.Inventory == nil {
		t.Fatalf("shared single root must produce an inventory: %v", report.Blockers)
	}
	if len(report.Inventory.Targets) != 1 {
		t.Fatalf("shared root targets counted more than once: %+v", report.Inventory.Targets)
	}
	if !strings.Contains(strings.Join(report.Blockers, " "), "shared Homebrew cache root") {
		t.Fatalf("shared root notice missing: %v", report.Blockers)
	}
}

func TestHomebrewInventoryBlocksHardlinksAndSymlinks(t *testing.T) {
	fixture := newBrewFixture(t, "intel")
	first := fixture.downloadsFile(t, brewDownloadName(0, "alpha-1.0.tar.gz"), 4096)
	second := filepath.Join(fixture.cache, "downloads", brewDownloadName(1, "beta-1.0.tar.gz"))
	if err := os.Link(first, second); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(first, filepath.Join(fixture.cache, "downloads", brewDownloadName(2, "link-1.0.tar.gz"))); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(fixture.root, "outside.bin")
	if err := os.WriteFile(outside, make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(fixture.cache, "downloads", brewDownloadName(3, "escape-1.0.tar.gz"))); err != nil {
		t.Fatal(err)
	}

	report := adapterFor(t, newFakeBrew(fixture), fixture).Scan(context.Background())
	inventory := report.Inventory
	if inventory == nil {
		t.Fatalf("inventory missing: %v", report.Blockers)
	}
	if len(inventory.Targets) != 0 {
		t.Fatalf("hardlinked or symlinked downloads became targets: %+v", inventory.Targets)
	}
	if len(inventory.Blocked) != 4 {
		t.Fatalf("blocked = %+v, want both hardlinks and both symlinks", inventory.Blocked)
	}
	var escaped bool
	for _, item := range inventory.Blocked {
		if strings.Contains(item.Reason, "escapes") {
			escaped = true
		}
	}
	if !escaped {
		t.Fatalf("escape reason missing: %+v", inventory.Blocked)
	}
}

func TestHomebrewInventoryLargeDownloads(t *testing.T) {
	if testing.Short() {
		t.Skip("large inventory")
	}
	fixture := newBrewFixture(t, "intel")
	const total = 2000
	for index := range total {
		fixture.downloadsFile(t, brewDownloadName(index, fmt.Sprintf("pkg-%d.tar.gz", index)), 128)
	}
	report := adapterFor(t, newFakeBrew(fixture), fixture).Scan(context.Background())
	if report.Inventory == nil || len(report.Inventory.Targets) != total {
		t.Fatalf("large inventory targets = %d", len(report.Inventory.Targets))
	}
}

func TestHomebrewProcessParsing(t *testing.T) {
	output := strings.Join([]string{
		"101 /usr/local/bin/brew update",
		"102 /usr/local/Homebrew/Library/Homebrew/brew.rb install wget",
		"103 /Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"104 /tmp/notbrew --cache",
		"105 /opt/homebrew/bin/brew list",
	}, "\n")
	processes := parseHomebrewProcesses(output, 100)
	if len(processes) != 3 {
		t.Fatalf("processes = %+v, want three Homebrew processes", processes)
	}
	if parsed := parseHomebrewProcesses(output, 101); len(parsed) != 2 {
		t.Fatalf("self process counted: %+v", parsed)
	}
}

func TestHomebrewCacheScope(t *testing.T) {
	t.Run("recognized location needs no explicit scope", func(t *testing.T) {
		fixture := newBrewFixture(t, "intel")
		home := filepath.Join(fixture.root, "home")
		cache := filepath.Join(home, "Library", "Caches", "Homebrew")
		if err := os.MkdirAll(cache, 0o755); err != nil {
			t.Fatal(err)
		}
		fixture.cache = cache
		fixture.cacheFile(t, "alpha--1.0.tar.gz", 256)
		t.Setenv("HOME", home)

		adapter := NewHomebrewAdapter(Options{
			BrewPaths: []string{fixture.brew}, Command: newFakeBrew(fixture).run,
			CommandTimeout: time.Second, MaxEntries: 100,
		})
		report := adapter.Scan(context.Background())
		if report.Installations[0].CacheState != StateDetected {
			t.Fatalf("recognized cache state = %s, want detected; blockers=%v", report.Installations[0].CacheState, report.Installations[0].Blockers)
		}
		if len(proposalsByRule(report, ruleCacheArtifact)) != 1 {
			t.Fatalf("recognized cache not inventoried: %+v", report.Proposals)
		}
		var boundary string
		for _, evidence := range report.Installations[0].Evidence {
			if evidence.Key == "cache_boundary" {
				boundary = evidence.Value
			}
		}
		if !strings.Contains(boundary, "recognized Homebrew cache location") {
			t.Fatalf("cache scope not labeled: %q", boundary)
		}
	})

	t.Run("explicitly verified ancestor of recognized cache is rejected", func(t *testing.T) {
		fixture := newBrewFixture(t, "intel")
		home := filepath.Join(fixture.root, "home")
		standard := filepath.Join(home, "Library", "Caches", "Homebrew")
		if err := os.MkdirAll(standard, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("HOME", home)
		fixture.cache = filepath.Join(home, "Library", "Caches")

		report := adapterFor(t, newFakeBrew(fixture), fixture).Scan(context.Background())
		if report.Installations[0].CacheState != StateUnsupported {
			t.Fatalf("cache state = %s, want unsupported", report.Installations[0].CacheState)
		}
		if !strings.Contains(strings.Join(report.Installations[0].Blockers, " "), "include the standard Homebrew cache") {
			t.Fatalf("scope rejection missing: %v", report.Installations[0].Blockers)
		}
	})
}

func TestHomebrewUnresolvedProtectedRootsBlockInventory(t *testing.T) {
	for _, arg := range []string{"--cellar", "--repository"} {
		t.Run(arg, func(t *testing.T) {
			fixture := newBrewFixture(t, "intel")
			fixture.cacheFile(t, "alpha--1.0.tar.gz", 1024)
			fake := newFakeBrew(fixture)
			fake.failArg[arg] = errors.New("query failed")

			report := adapterFor(t, fake, fixture).Scan(context.Background())
			if report.Installations[0].State != StateUnknown {
				t.Fatalf("installation state = %s, want unknown; blockers=%v",
					report.Installations[0].State, report.Installations[0].Blockers)
			}
			if len(report.Proposals) != 0 {
				t.Fatalf("unresolved protected root was inventoried: %+v", report.Proposals)
			}
			if !strings.Contains(strings.Join(report.Installations[0].Blockers, " "), "protected boundary cannot be verified") {
				t.Fatalf("unresolved protected root not reported: %v", report.Installations[0].Blockers)
			}
		})
	}
}

func TestHomebrewUnresolvedHomeRejectsCacheBoundary(t *testing.T) {
	fixture := newBrewFixture(t, "intel")
	fixture.cacheFile(t, "alpha--1.0.tar.gz", 1024)
	t.Setenv("HOME", "")

	report := adapterFor(t, newFakeBrew(fixture), fixture).Scan(context.Background())
	if report.Installations[0].CacheState != StateUnsupported {
		t.Fatalf("cache state = %s, want unsupported", report.Installations[0].CacheState)
	}
	if len(report.Proposals) != 0 {
		t.Fatalf("cache was inventoried without home protection: %+v", report.Proposals)
	}
}

func TestHomebrewDuplicateExecutableInventoriedOnce(t *testing.T) {
	fixture := newBrewFixture(t, "intel")
	fixture.cacheFile(t, "alpha--1.0.tar.gz", 512)
	link := filepath.Join(fixture.root, "brew-link")
	if err := os.Symlink(fixture.brew, link); err != nil {
		t.Fatal(err)
	}
	fake := newFakeBrew(fixture)
	adapter := NewHomebrewAdapter(Options{
		BrewPaths:          []string{fixture.brew, link, fixture.brew},
		VerifiedCacheRoots: []string{fixture.cache},
		Command:            fake.run,
		CommandTimeout:     time.Second,
		MaxEntries:         100,
	})

	report := adapter.Scan(context.Background())
	if len(report.Installations) != 1 {
		t.Fatalf("installations = %d, want 1: %+v", len(report.Installations), report.Installations)
	}
	if len(proposalsByRule(report, ruleCacheArtifact)) != 1 {
		t.Fatalf("duplicate executable double-counted: %+v", report.Proposals)
	}
	if !strings.Contains(strings.Join(report.Blockers, " "), "duplicate Homebrew executable") {
		t.Fatalf("duplicate executable not reported: %v", report.Blockers)
	}
}

func TestHomebrewCrossInstallationHardlinksCountedOnce(t *testing.T) {
	first := newBrewFixture(t, "intel")
	second := newBrewFixture(t, "arm")
	firstFile := first.cacheFile(t, "alpha--1.0.tar.gz", 8192)
	secondFile := filepath.Join(second.cache, "beta--2.0.tar.gz")
	if err := os.Link(firstFile, secondFile); err != nil {
		t.Fatal(err)
	}

	report := adapterFor(t, newFakeBrew(first, second), first, second).Scan(context.Background())
	artifacts := proposalsByRule(report, ruleCacheArtifact)
	if len(artifacts) != 2 {
		t.Fatalf("artifact proposals = %d, want 2: %+v", len(artifacts), report.Proposals)
	}
	var sum, max uint64
	for _, proposal := range artifacts {
		sum += proposal.ObservedAllocatedBytes
		if proposal.ObservedAllocatedBytes > max {
			max = proposal.ObservedAllocatedBytes
		}
		if proposal.Reclaim.State != "unknown" {
			t.Fatalf("hardlinked artifact got a reclaim estimate: %+v", proposal.Reclaim)
		}
	}
	if max == 0 || sum != max {
		t.Fatalf("cross-installation hardlink counted more than once: sum=%d max=%d", sum, max)
	}
}
