package plan

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tiroq/macdiag/internal/app/cleanup/native"
)

const (
	testChain    = "ac/d0/79/8e2e802794c20395ea425384cf18cdc04667bb1d5e018c8e58"
	testChainTwo = "11/22/33/445566778899aabbccddeeff00112233445566778899aabbccee"
)

// dirInode is a stable stand-in for a directory inode.
func dirInode(relative string) uint64 {
	const offset, prime = 14695981039346656037, 1099511628211
	value := uint64(offset)
	for _, b := range []byte(relative) {
		value ^= uint64(b)
		value *= prime
	}
	if value == 0 {
		return 1
	}
	return value
}

func testArtifact(relative string, allocated uint64) native.CacheTarget {
	parts := strings.Split(relative, "/")
	parent := strings.Join(parts[:len(parts)-1], "/")
	return native.CacheTarget{
		RelativePath:    relative,
		FileType:        "regular",
		Device:          1,
		Inode:           dirInode("file:" + relative),
		ParentDevice:    1,
		ParentInode:     dirInode(parent),
		LinkCount:       1,
		Size:            allocated,
		Allocated:       allocated,
		ModTimeUnixNano: 1700000000000000000,
	}
}

func testReport(cache string, targets ...native.CacheTarget) native.PipReport {
	directories := make(map[string]native.CacheDirectory)
	for _, target := range targets {
		for _, ancestor := range native.PathAncestors(target.RelativePath) {
			directories[ancestor] = native.CacheDirectory{
				RelativePath: ancestor, Device: 1, Inode: dirInode(ancestor),
			}
		}
	}
	report := native.PipReport{
		SchemaVersion:      native.SchemaVersion,
		AdapterID:          native.PipAdapterID,
		AdapterVersion:     native.PipAdapterVersion,
		Product:            native.PipProduct,
		State:              native.StateDetected,
		CacheRoot:          cache,
		CacheCanonicalRoot: cache,
		CacheDevice:        1,
		Targets:            targets,
	}
	for _, dir := range directories {
		report.Directories = append(report.Directories, dir)
	}
	return report
}

func TestBuildCreatesBoundedImmutablePlan(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	cache := filepath.Join(string(filepath.Separator), "tmp", "pip-cache")
	report := testReport(cache,
		testArtifact("wheels/"+testChain+"/one-1.0-py3-none-any.whl", 4096),
		testArtifact("wheels/"+testChain+"/two-1.0-py3-none-any.whl", 2048),
	)
	report.Blocked = []native.CacheBlocked{{RelativePath: "wheels/" + testChain + "/a.lock", Reason: "transient"}}

	p, err := Build(now, report, time.Hour)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if p.SchemaVersion != SchemaVersion || p.PolicyVersion != PolicyVersion {
		t.Fatalf("versions: %+v", p)
	}
	if SchemaVersion != 2 || PolicyVersion != "2" {
		t.Fatalf("unsupported plan versions: schema %d policy %q", SchemaVersion, PolicyVersion)
	}
	if p.EstimatedReclaimMin != 0 || p.EstimatedReclaimMax != 6144 {
		t.Fatalf("reclaim = %d..%d", p.EstimatedReclaimMin, p.EstimatedReclaimMax)
	}
	if len(p.Blocked) != 1 || len(p.Preconditions) == 0 {
		t.Fatalf("blocked/preconditions missing: %+v", p)
	}
	if len(p.Directories) != 5 {
		t.Fatalf("directories = %d, want the five ancestors: %+v", len(p.Directories), p.Directories)
	}
	if err := p.ValidateFormat(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if err := p.ValidateWindow(now.Add(time.Minute)); err != nil {
		t.Fatalf("window: %v", err)
	}
	if !planIDPattern.MatchString(p.PlanID) || p.PlanID != planIDFor(p.Digest) {
		t.Fatalf("plan id: %q digest=%q", p.PlanID, p.Digest)
	}
}

func TestBuildRejectsEmptyInventory(t *testing.T) {
	report := testReport("/tmp/pip-cache")
	_, err := Build(time.Now(), report, time.Hour)
	if !errors.Is(err, ErrNoEligibleTargets) {
		t.Fatalf("empty inventory must be an explicit no-op, got %v", err)
	}
}

func TestBuildRejectsUnsafeReports(t *testing.T) {
	cache := filepath.Join(string(filepath.Separator), "tmp", "pip-cache")
	valid := "wheels/" + testChain + "/one-1.0-py3-none-any.whl"
	tests := []struct {
		name   string
		mutate func(*native.PipReport)
	}{
		{name: "wrong product", mutate: func(r *native.PipReport) { r.Product = "homebrew" }},
		{name: "missing product", mutate: func(r *native.PipReport) { r.State = native.StateMissing }},
		{name: "partial inventory", mutate: func(r *native.PipReport) {
			r.State = native.StatePartial
			r.Blockers = []string{"entry budget exceeded"}
		}},
		{name: "active transactions", mutate: func(r *native.PipReport) { r.ActiveTransactions = true }},
		{name: "blockers", mutate: func(r *native.PipReport) { r.Blockers = []string{"cache unreadable"} }},
		{name: "outside wheel shape", mutate: func(r *native.PipReport) {
			r.Targets = []native.CacheTarget{testArtifact("http-v2/aa/body", 1)}
		}},
		{name: "parent traversal", mutate: func(r *native.PipReport) {
			r.Targets = []native.CacheTarget{testArtifact("wheels/ac/d0/../x.whl", 1)}
		}},
		{name: "dot hash dir", mutate: func(r *native.PipReport) {
			r.Targets = []native.CacheTarget{testArtifact("wheels/./x.whl", 1)}
		}},
		{name: "non-hex hash dir", mutate: func(r *native.PipReport) {
			r.Targets = []native.CacheTarget{testArtifact("wheels/AC/d0/79/8e2e/one.whl", 1)}
		}},
		{name: "dotdot filename", mutate: func(r *native.PipReport) {
			r.Targets = []native.CacheTarget{testArtifact("wheels/ac/d0/79/8e2e/..", 1)}
		}},
		{name: "too deep", mutate: func(r *native.PipReport) {
			r.Targets = []native.CacheTarget{testArtifact("wheels/ac/d0/79/8e2e/aa/one.whl", 1)}
		}},
		{name: "hardlink target", mutate: func(r *native.PipReport) {
			target := testArtifact(valid, 1)
			target.LinkCount = 2
			r.Targets = []native.CacheTarget{target}
		}},
		{name: "duplicate", mutate: func(r *native.PipReport) {
			target := testArtifact(valid, 1)
			r.Targets = []native.CacheTarget{target, target}
		}},
		{name: "different canonical root", mutate: func(r *native.PipReport) { r.CacheCanonicalRoot = "/tmp/other-cache" }},
		{name: "missing directory evidence", mutate: func(r *native.PipReport) {
			r.Directories = r.Directories[1:]
		}},
		{name: "parent identity mismatch", mutate: func(r *native.PipReport) {
			r.Targets[0].ParentInode++
		}},
		{name: "directory on another device", mutate: func(r *native.PipReport) {
			r.Directories[0].Device = 2
		}},
		{name: "unverified directory shape", mutate: func(r *native.PipReport) {
			r.Directories[0].RelativePath = "wheels/../ac"
		}},
		{name: "target off cache device", mutate: func(r *native.PipReport) {
			r.Targets[0].Device = 7
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			report := testReport(cache, testArtifact(valid, 1))
			tc.mutate(&report)
			if _, err := Build(time.Now(), report, time.Hour); err == nil {
				t.Fatalf("expected rejection")
			}
		})
	}
}

func TestPlanLimit(t *testing.T) {
	targets := make([]native.CacheTarget, MaxTargets+1)
	for index := range targets {
		targets[index] = testArtifact(fmt.Sprintf("wheels/ab/cd/ef/%02x/%06x.whl", index%256, index), 1)
	}
	report := testReport("/tmp/pip-cache", targets...)
	if _, err := Build(time.Now(), report, time.Hour); !errors.Is(err, ErrPlanLimit) {
		t.Fatalf("expected plan limit, got %v", err)
	}
}

func TestValidateFormatDetectsTampering(t *testing.T) {
	p, err := Build(time.Now(), testReport("/tmp/pip-cache", testArtifact("wheels/"+testChain+"/one-1.0-py3-none-any.whl", 4096)), time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	tampered := p
	tampered.EstimatedReclaimMax++
	if err := tampered.ValidateFormat(); err == nil {
		t.Fatalf("expected estimate tamper rejection")
	}
	tampered = p
	tampered.Targets = append([]Target{}, p.Targets...)
	tampered.Targets[0].Inode++
	if err := tampered.ValidateFormat(); err == nil {
		t.Fatalf("expected target tamper rejection")
	}
	tampered = p
	tampered.PlanID = "plan-ffffffffffffffff"
	if err := tampered.ValidateFormat(); err == nil {
		t.Fatalf("expected plan id tamper rejection")
	}

	// A forged plan can recompute its own digest, so path shape and directory
	// consistency are separate guards from integrity.
	forged := p
	forged.Targets = append([]Target{}, p.Targets...)
	forged.Targets[0].RelativePath = "wheels/../outside.whl"
	digest, err := forged.computeDigest()
	if err != nil {
		t.Fatal(err)
	}
	forged.Digest = digest
	forged.PlanID = planIDFor(digest)
	if err := forged.ValidateFormat(); err == nil {
		t.Fatalf("expected traversal path rejection even with a recomputed digest")
	}

	// The immediate parent identity must agree with the target's recorded
	// parent identity even when the digest is recomputed.
	parentRel := p.Targets[0].RelativePath[:strings.LastIndex(p.Targets[0].RelativePath, "/")]
	parentIndex := -1
	for index, dir := range p.Directories {
		if dir.RelativePath == parentRel {
			parentIndex = index
		}
	}
	if parentIndex < 0 {
		t.Fatalf("parent directory not recorded: %s", parentRel)
	}
	replaced := p
	replaced.Directories = append([]Directory{}, p.Directories...)
	replaced.Directories[parentIndex].Inode++
	digest, err = replaced.computeDigest()
	if err != nil {
		t.Fatal(err)
	}
	replaced.Digest = digest
	replaced.PlanID = planIDFor(digest)
	if err := replaced.ValidateFormat(); err == nil {
		t.Fatalf("expected parent identity rejection even with a recomputed digest")
	}

	// Unrecomputed ancestor tampering is caught by the integrity digest.
	unhashed := p
	unhashed.Directories = append([]Directory{}, p.Directories...)
	unhashed.Directories[0].Inode++
	if err := unhashed.ValidateFormat(); err == nil {
		t.Fatalf("expected ancestor tamper rejection")
	}

	dropped := p
	dropped.Directories = append([]Directory{}, p.Directories[1:]...)
	digest, err = dropped.computeDigest()
	if err != nil {
		t.Fatal(err)
	}
	dropped.Digest = digest
	dropped.PlanID = planIDFor(digest)
	if err := dropped.ValidateFormat(); err == nil {
		t.Fatalf("expected missing ancestor rejection even with a recomputed digest")
	}

	extra := p
	extra.Directories = append(append([]Directory{}, p.Directories...), Directory{RelativePath: "wheels/ff", Device: 1, Inode: 9})
	digest, err = extra.computeDigest()
	if err != nil {
		t.Fatal(err)
	}
	extra.Digest = digest
	extra.PlanID = planIDFor(digest)
	if err := extra.ValidateFormat(); err == nil {
		t.Fatalf("expected unreferenced ancestor rejection even with a recomputed digest")
	}
}

func TestValidateWindow(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	p, err := Build(now, testReport("/tmp/pip-cache", testArtifact("wheels/"+testChain+"/one-1.0-py3-none-any.whl", 1)), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.ValidateWindow(now.Add(-time.Second)); !errors.Is(err, ErrPlanInvalid) {
		t.Fatalf("future plan should be invalid, got %v", err)
	}
	if err := p.ValidateWindow(now.Add(time.Minute)); !errors.Is(err, ErrPlanExpired) {
		t.Fatalf("expired plan should be rejected, got %v", err)
	}
}

func TestStoreRoundTripAndTamper(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	p, err := Build(now, testReport("/tmp/pip-cache", testArtifact("wheels/"+testChain+"/one-1.0-py3-none-any.whl", 1)), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	store := Store{Dir: t.TempDir()}
	path, err := store.Save(p)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("plan perm = %o, want 600", info.Mode().Perm())
	}
	loaded, err := store.Load(p.PlanID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.PlanID != p.PlanID || loaded.Digest != p.Digest {
		t.Fatalf("round trip mismatch")
	}

	tamperedPath := filepath.Join(store.Dir, "plan-0123456789abcdef.json")
	if err := os.WriteFile(tamperedPath, []byte(`{"plan_id":"plan-0123456789abcdef"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load("plan-0123456789abcdef"); err == nil {
		t.Fatalf("malformed plan should be rejected")
	}

	if err := os.Chmod(path, 0o666); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(p.PlanID); err == nil {
		t.Fatalf("group-writable plan should be rejected")
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(tamperedPath, path); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(p.PlanID); err == nil {
		t.Fatalf("symlink plan should be rejected")
	}
}

func TestStoreRejectsIncompatibleSchema(t *testing.T) {
	p, err := Build(time.Now(), testReport("/tmp/pip-cache", testArtifact("wheels/"+testChain+"/one-1.0-py3-none-any.whl", 1)), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	legacy := p
	legacy.SchemaVersion = 1
	legacy.PolicyVersion = "1"
	if err := legacy.ValidateFormat(); err == nil {
		t.Fatalf("legacy schema/policy plan must be invalidated")
	}
	legacy.SchemaVersion = SchemaVersion
	if err := legacy.ValidateFormat(); err == nil {
		t.Fatalf("legacy policy plan must be invalidated")
	}
}

func TestStoreSaveRejectsSymlinkDirectoryWithoutChmod(t *testing.T) {
	root := t.TempDir()
	shared := filepath.Join(root, "shared")
	if err := os.Mkdir(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "plans")
	if err := os.Symlink(shared, link); err != nil {
		t.Fatal(err)
	}
	p, err := Build(time.Now(), testReport("/tmp/pip-cache", testArtifact("wheels/"+testChain+"/one-1.0-py3-none-any.whl", 1)), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	store := Store{Dir: link}
	if _, err := store.Save(p); err == nil {
		t.Fatalf("symlinked plan directory should be rejected")
	}
	info, err := os.Stat(shared)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("symlink target permissions changed to %o", info.Mode().Perm())
	}
}

func TestStoreRejectsInvalidID(t *testing.T) {
	store := Store{Dir: t.TempDir()}
	for _, id := range []string{"", "../plan-0123456789abcdef", "plan-xyz", "/tmp/plan-0123456789abcdef"} {
		if _, err := store.Load(id); err == nil || !strings.Contains(err.Error(), "plan id") {
			t.Fatalf("id %q: expected rejection, got %v", id, err)
		}
	}
}

func TestDelta(t *testing.T) {
	if got := Delta(100, 250); got != 150 {
		t.Fatalf("delta = %d", got)
	}
	if got := Delta(250, 100); got != -150 {
		t.Fatalf("delta = %d", got)
	}
}
