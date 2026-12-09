package storage

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHardlinksAndSymlinks(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "original")
	if err := os.WriteFile(p, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(p, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("not scanned"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	outdir := t.TempDir()
	if err := os.WriteFile(filepath.Join(outdir, "hidden"), []byte("not scanned"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outdir, filepath.Join(root, "dirlink")); err != nil {
		t.Fatal(err)
	}
	// Darwin's /var is a symlink; canonicalize only the fixture root.
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	f := Scan(context.Background(), root, 100)
	if f.State != Complete || f.LogicalBytes != 5 || f.UniqueFiles != 1 || f.HardlinkAliases != 1 || f.MultiplyLinkedFiles != 1 || f.SkippedSymlinks != 2 {
		t.Fatalf("unexpected footprint: %+v", f)
	}
	if estimate(ConditionalSafe, f).State != ReclaimUnknown {
		t.Fatal("linked candidate should have an unknown reclaim estimate")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal(err)
	}
}

func TestSparseAndProtected(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(root, "Docker.raw")
	fh, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err = fh.Truncate(32 << 30); err != nil {
		fh.Close()
		t.Fatal(err)
	}
	if err = fh.Close(); err != nil {
		t.Fatal(err)
	}
	f := Scan(context.Background(), p, 100)
	if f.State != Complete || f.LogicalBytes != 32<<30 || f.AllocatedBytes > f.LogicalBytes {
		t.Fatalf("%+v", f)
	}
	e := estimate(Protected, f)
	if e.State != ReclaimExcluded || e.MinBytes != nil || e.MaxBytes != nil {
		t.Fatalf("protected candidate must be excluded without byte values: %+v", e)
	}
}

func TestUnknownAndPartial(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if f := Scan(context.Background(), filepath.Join(root, "missing"), 10); f.State != Missing {
		t.Fatalf("%+v", f)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	if f := Scan(context.Background(), link, 10); f.State != Unknown {
		t.Fatalf("%+v", f)
	}
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	f := Scan(context.Background(), root, 1)
	if f.State != Partial || estimate(ConditionalSafe, f).State != ReclaimUnknown {
		t.Fatalf("%+v", f)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if f := Scan(ctx, root, 100); f.State != Partial {
		t.Fatalf("%+v", f)
	}
}

func TestPermissionDeniedIsPartial(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read mode 000 directories")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(root, "blocked")
	if err := os.Mkdir(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocked, "secret"), []byte("hidden"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(blocked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(blocked, 0700) })
	f := Scan(context.Background(), root, 100)
	if f.State != Partial || f.Errors == 0 || f.UniqueFiles != 0 || f.LogicalBytes != 0 {
		t.Fatalf("inaccessible data must not read as empty: %+v", f)
	}
}

func TestConditionalEstimate(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "cache"), make([]byte, 4096), 0600); err != nil {
		t.Fatal(err)
	}
	f := Scan(context.Background(), root, 100)
	e := estimate(ConditionalSafe, f)
	if f.State != Complete || e.State != ReclaimEstimated || e.MinBytes == nil || *e.MinBytes != 0 || e.MaxBytes == nil || *e.MaxBytes != f.AllocatedBytes {
		t.Fatalf("unexpected estimate: %+v %+v", f, e)
	}
}

func TestAPFSAccounting(t *testing.T) {
	list := []byte(`{"Containers":[{"ContainerReference":"disk3","CapacityCeiling":245100000000,"CapacityFree":3000000000,"Volumes":[{"DeviceIdentifier":"disk3s5","Roles":["Data"],"CapacityInUse":188500000000},{"DeviceIdentifier":"disk3s6","Roles":["VM"],"CapacityInUse":15000000000}]}]}`)
	info := []byte(`{"APFSContainerReference":"disk3"}`)
	r := parseAPFS(list, info)
	if r.State != Complete || r.DataContainer != "disk3" || r.PurgeableBytes != nil || *r.Containers[0].CapacityFree != 3000000000 {
		t.Fatalf("%+v", r)
	}
	if r := parseAPFS(list, nil); r.State != Partial {
		t.Fatalf("%+v", r)
	}
	if r := parseAPFS([]byte("{}"), info); r.State != Unknown {
		t.Fatalf("%+v", r)
	}
	badCapacity := []byte(`{"Containers":[{"ContainerReference":"disk3","CapacityCeiling":100,"CapacityFree":200,"Volumes":[]}]}`)
	if r := parseAPFS(badCapacity, info); r.State != Partial || r.Containers[0].CapacityUsed != nil {
		t.Fatalf("%+v", r)
	}
	missingVolumeCapacity := []byte(`{"Containers":[{"ContainerReference":"disk3","CapacityCeiling":100,"CapacityFree":40,"Volumes":[{"DeviceIdentifier":"disk3s5","Roles":["Data"]}]}]}`)
	if r := parseAPFS(missingVolumeCapacity, info); r.State != Partial {
		t.Fatalf("%+v", r)
	}
}

func TestProfileAndRegistry(t *testing.T) {
	for _, name := range []string{"Default", "Profile 3"} {
		if !chromeProfile(name) {
			t.Fatal(name)
		}
	}
	for _, name := range []string{"Guest Profile", "Profile ../Other", "Profile bogus"} {
		if chromeProfile(name) {
			t.Fatal(name)
		}
	}
	seen := map[string]bool{}
	for _, rule := range Registry() {
		if seen[rule.ID] || rule.Version != 1 || !rule.MetadataOnly {
			t.Fatalf("invalid rule: %+v", rule)
		}
		seen[rule.ID] = true
		if rule.Risk == ConditionalSafe && len(rule.Preconditions) == 0 {
			t.Fatalf("missing preconditions: %+v", rule)
		}
	}
}

func TestCandidateIdentityStableAndRootSpecific(t *testing.T) {
	base := rule("chrome.profile_cache", "Chrome", "cache", "", ConditionalSafe, "cache-only review")
	variants := []string{
		"~/Library/Caches/Google/Chrome/Default/Cache",
		"~/Library/Caches/Google/Chrome/Default/Code Cache",
		"~/Library/Caches/Google/Chrome/Profile 1/Cache",
		"~/Library/Application Support/Google/Chrome/Default/Cache",
	}
	seen := map[string]string{}
	for _, template := range variants {
		r := base
		r.PathTemplate = template
		id := candidateID(r)
		if again := candidateID(r); again != id {
			t.Fatalf("candidate id not stable: %q != %q", id, again)
		}
		if strings.Contains(id, "/") || strings.Contains(id, "Library") {
			t.Fatalf("candidate id leaks a path: %q", id)
		}
		if previous, exists := seen[id]; exists {
			t.Fatalf("candidate id collision for %q and %q: %q", previous, template, id)
		}
		seen[id] = template
	}
}

func TestCandidateIDAllocationCollisions(t *testing.T) {
	base := candidateID(rule("brew.cache", "Homebrew", "developer", "~/Library/Caches/Homebrew", ConditionalSafe, "brew cleanup -n -s"))
	allocate := func() []string {
		seen := candidateIDs{}
		return []string{seen.allocate(base), seen.allocate(base), seen.allocate(base)}
	}
	first := allocate()
	second := allocate()
	if first[0] != base || first[1] != base+".2" || first[2] != base+".3" {
		t.Fatalf("unexpected allocation: %v", first)
	}
	if first[0] == first[1] || first[1] == first[2] || first[0] == first[2] {
		t.Fatalf("candidate ids not unique: %v", first)
	}
	for i := range first {
		if first[i] != second[i] {
			t.Fatalf("allocation not deterministic: %v != %v", first, second)
		}
	}
}

func TestDiscoveryState(t *testing.T) {
	cases := []struct {
		name      string
		states    []State
		cancelled bool
		want      State
	}{
		{"absent optional products stay complete", []State{Complete, Missing, Missing}, false, Complete},
		{"one partial scan", []State{Complete, Partial}, false, Partial},
		{"permission error alongside complete", []State{Complete, Unknown}, false, Partial},
		{"all unknown", []State{Unknown, Unknown}, false, Unknown},
		{"no candidates examined", nil, false, Unknown},
		{"cancellation", []State{Complete}, true, Partial},
	}
	for _, tc := range cases {
		if got := discoveryState(tc.states, tc.cancelled); got != tc.want {
			t.Fatalf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestAnalyzeInvalidHome(t *testing.T) {
	for _, home := range []string{"relative/path", "/"} {
		r := Analyze(context.Background(), home)
		if r.DiscoveryState != Unknown || len(r.Candidates) != 0 {
			t.Fatalf("home %q: %+v", home, r)
		}
	}
}

func TestAnalyzeCancelledDiscovery(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := Analyze(ctx, t.TempDir())
	if r.DiscoveryState != Unknown {
		t.Fatalf("cancelled discovery must not read complete: %+v", r)
	}
}

func TestDiscoverCandidateIDsStableAcrossScans(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	templates := []string{
		"~/Library/Caches/Google/Chrome/Default/Cache",
		"~/Library/Caches/Google/Chrome/Default/Code Cache",
		"~/Library/Caches/Google/Chrome/Profile 1/Cache",
		"~/Library/Application Support/Google/Chrome/Default/Cache",
	}
	rules := make([]Rule, 0, len(templates)+1)
	for _, template := range templates {
		if err := os.MkdirAll(resolve(home, template), 0o700); err != nil {
			t.Fatal(err)
		}
		rules = append(rules, rule("chrome.profile_cache", "Chrome", "cache", template, ConditionalSafe, "cache-only review"))
	}
	rules = append(rules, rule("cloud.storage", "File Provider", "cloud", "~/Library/CloudStorage", Protected, "none"))
	first, states, exclusions := discover(context.Background(), home, rules)
	if discoveryState(states, false) != Complete || len(exclusions) == 0 {
		t.Fatalf("unexpected coverage: %q %v", discoveryState(states, false), exclusions)
	}
	second, _, _ := discover(context.Background(), home, rules)
	if len(first) != len(second) {
		t.Fatalf("candidate count changed: %d != %d", len(first), len(second))
	}
	seen := map[string]bool{}
	for i := range first {
		a, b := first[i], second[i]
		if a.ID != b.ID || a.Rule.ID != b.Rule.ID || a.Rule.PathTemplate != b.Rule.PathTemplate {
			t.Fatalf("candidate identity changed: %+v != %+v", a, b)
		}
		if seen[a.ID] {
			t.Fatalf("duplicate candidate id: %q", a.ID)
		}
		seen[a.ID] = true
		if strings.Contains(a.ID, home) || strings.Contains(a.ID, "/") {
			t.Fatalf("candidate id leaks the home path: %q", a.ID)
		}
	}
}

func TestReclaimJSONStates(t *testing.T) {
	assert := func(name string, e Estimate, want ReclaimState, wantBytes bool) {
		raw, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		if doc["state"] != string(want) {
			t.Fatalf("%s: state=%v, want %s: %s", name, doc["state"], want, raw)
		}
		_, hasMin := doc["min_bytes"]
		_, hasMax := doc["max_bytes"]
		if hasMin != wantBytes || hasMax != wantBytes {
			t.Fatalf("%s: unexpected byte fields: %s", name, raw)
		}
	}
	assert("excluded", estimate(Protected, Footprint{State: Complete}), ReclaimExcluded, false)
	assert("unknown", estimate(Review, Footprint{State: Complete}), ReclaimUnknown, false)
	assert("estimated", estimate(ConditionalSafe, Footprint{State: Complete, AllocatedBytes: 4096}), ReclaimEstimated, true)
}

func TestByteAccountingBoundaries(t *testing.T) {
	const max = ^uint64(0)
	if !canAddBytes(max-1, 1) || !canAddBytes(max, 0) {
		t.Fatal("valid sums rejected")
	}
	if canAddBytes(max, 1) || canAddBytes(max-1, 2) {
		t.Fatal("overflowing sums accepted")
	}
	if _, ok := allocatedBytes(-1); ok {
		t.Fatal("negative block count accepted")
	}
	safeBlocks := int64(max / bytesPerBlock)
	got, ok := allocatedBytes(safeBlocks)
	if !ok || got != uint64(safeBlocks)*bytesPerBlock {
		t.Fatalf("largest safe allocation rejected: %d %v", got, ok)
	}
	if _, ok := allocatedBytes(safeBlocks + 1); ok {
		t.Fatal("overflowing block count accepted")
	}
}

func readStorageFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestAPFSFixtureMultipleContainers(t *testing.T) {
	r := parseAPFS(readStorageFixture(t, "apfs-list.json"), readStorageFixture(t, "apfs-data-info.json"))
	if r.State != Complete || r.DataContainer != "disk5" || len(r.Containers) != 2 {
		t.Fatalf("%+v", r)
	}
	if r.Containers[1].CapacityUsed == nil || *r.Containers[1].CapacityUsed != 245107195904-4294967296 {
		t.Fatalf("data container used bytes not derived: %+v", r.Containers[1])
	}
	if len(r.Containers[1].Volumes) != 3 || r.Containers[1].Volumes[1].Roles[0] != "Data" {
		t.Fatalf("volume metadata lost: %+v", r.Containers[1].Volumes)
	}
}

func TestAPFSMissingCapacityIsPartial(t *testing.T) {
	list := []byte(`{"Containers":[{"ContainerReference":"disk5","CapacityCeiling":100,"Volumes":[{"DeviceIdentifier":"disk5s1","Roles":["Data"],"CapacityInUse":10}]}]}`)
	r := parseAPFS(list, []byte(`{"APFSContainerReference":"disk5"}`))
	if r.State != Partial || r.Containers[0].CapacityUsed != nil {
		t.Fatalf("%+v", r)
	}
}

func TestAPFSFreeExceedsCeilingIsPartial(t *testing.T) {
	list := []byte(`{"Containers":[{"ContainerReference":"disk5","CapacityCeiling":100,"CapacityFree":200,"Volumes":[]}]}`)
	r := parseAPFS(list, []byte(`{"APFSContainerReference":"disk5"}`))
	if r.State != Partial || r.Containers[0].CapacityUsed != nil {
		t.Fatalf("%+v", r)
	}
}

func TestAPFSUnknownContainerReferenceIsPartial(t *testing.T) {
	list := []byte(`{"Containers":[{"ContainerReference":"disk5","CapacityCeiling":100,"CapacityFree":40,"Volumes":[]}]}`)
	r := parseAPFS(list, []byte(`{"APFSContainerReference":"disk9"}`))
	if r.State != Partial || r.DataContainer != "" {
		t.Fatalf("%+v", r)
	}
}

func TestAPFSInvalidInputIsUnknown(t *testing.T) {
	info := []byte(`{"APFSContainerReference":"disk5"}`)
	for name, list := range map[string][]byte{
		"invalid json":     []byte(`{"Containers":`),
		"raw plist":        []byte(`<plist version="1.0"><dict/></plist>`),
		"empty document":   []byte(`{}`),
		"empty containers": []byte(`{"Containers":[]}`),
	} {
		if r := parseAPFS(list, info); r.State != Unknown {
			t.Fatalf("%s: %+v", name, r)
		}
	}
}
