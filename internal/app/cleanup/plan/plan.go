// Package plan turns verified pip wheel-cache inventory into an immutable,
// bounded cleanup plan and executes only that plan after revalidation.
package plan

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/tiroq/macdiag/internal/app/cleanup/native"
)

const (
	// SchemaVersion identifies the serialized plan contract.
	SchemaVersion = 1
	// PolicyVersion identifies executor safety semantics.
	PolicyVersion = "1"
	// DefaultTTL bounds how long a plan may be applied.
	DefaultTTL = 15 * time.Minute
	// MaxTargets bounds one plan independently of inventory budgets.
	MaxTargets = 10000
	// maxPlanBytes bounds a plan read from disk.
	maxPlanBytes = 16 << 20
)

var (
	// ErrPlanInvalid marks tampered, malformed or unsupported plans.
	ErrPlanInvalid = errors.New("cleanup plan is invalid")
	// ErrPlanExpired marks a plan outside its validity window.
	ErrPlanExpired = errors.New("cleanup plan is expired")
	// ErrPlanProduct rejects planning for an unsupported product.
	ErrPlanProduct = errors.New("cleanup planning is not supported for this product")
	// ErrPlanLimit marks plans exceeding bounded size.
	ErrPlanLimit = errors.New("cleanup plan exceeds its bounded size")
)

var planIDPattern = regexp.MustCompile(`^plan-[0-9a-f]{16}$`)

// validTargetPath accepts exactly wheels/<hash>/<name>.whl with no dot
// components. A regex over [^/]+ would still admit "wheels/../x.whl".
func validTargetPath(relative string) bool {
	parts := strings.Split(relative, "/")
	if len(parts) != 3 || parts[0] != "wheels" {
		return false
	}
	for _, part := range parts[1:] {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return len(parts[2]) > len(".whl") && strings.HasSuffix(parts[2], ".whl")
}

// Target is one exact wheel-cache file identity captured at plan time.
type Target struct {
	RelativePath    string `json:"relative_path"`
	FileType        string `json:"file_type"`
	Device          uint64 `json:"device"`
	Inode           uint64 `json:"inode"`
	ParentDevice    uint64 `json:"parent_device"`
	ParentInode     uint64 `json:"parent_inode"`
	LinkCount       uint64 `json:"link_count"`
	Size            uint64 `json:"size"`
	Allocated       uint64 `json:"allocated_bytes"`
	ModTimeUnixNano int64  `json:"mtime_unix_nano"`
}

// BlockedOperation is inventory evidence that is deliberately excluded.
type BlockedOperation struct {
	RelativePath string `json:"relative_path"`
	Reason       string `json:"reason"`
}

// Plan is the immutable unit of authorization. Digest covers every field
// except Digest itself; PlanID is derived from that digest.
type Plan struct {
	SchemaVersion int       `json:"schema_version"`
	PlanID        string    `json:"plan_id"`
	CreatedAt     time.Time `json:"created_at"`
	ExpiresAt     time.Time `json:"expires_at"`

	Product        string `json:"product"`
	AdapterID      string `json:"adapter_id"`
	AdapterVersion string `json:"adapter_version"`
	PolicyVersion  string `json:"policy_version"`

	CacheRoot          string `json:"cache_root"`
	CacheCanonicalRoot string `json:"cache_canonical_root"`
	CacheDevice        uint64 `json:"cache_device"`
	CacheInode         uint64 `json:"cache_inode"`

	FreeBytesBefore *uint64 `json:"free_bytes_before,omitempty"`

	Preconditions []string           `json:"preconditions"`
	Targets       []Target           `json:"targets"`
	Blocked       []BlockedOperation `json:"blocked_operations"`

	EstimatedReclaimMin uint64 `json:"estimated_reclaim_min_bytes"`
	EstimatedReclaimMax uint64 `json:"estimated_reclaim_max_bytes"`
	ReclaimBasis        string `json:"reclaim_basis"`

	Digest string `json:"digest"`
}

var planPreconditions = []string{
	"exactly one verified pip cache root produced the plan",
	"plan integrity digest revalidated at apply",
	"plan expiration revalidated at apply",
	"exact plan confirmation supplied at apply",
	"cache root canonical boundary, device and inode revalidated at apply",
	"no concurrent pip activity at apply",
	"every target revalidated: regular .whl, link count 1, expected parent, device, inode, size and modification time",
	"only <cache>/wheels/<hash>/<file>.whl is removed; no directory, HTTP cache, environment, installed package or configuration is touched",
}

// Build converts a verified pip report into a plan. It refuses ambiguous,
// incomplete or unsafe reports and never mutates the cache.
func Build(now time.Time, report native.PipReport, ttl time.Duration) (Plan, error) {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	if report.Product != native.PipProduct || report.AdapterID != native.PipAdapterID {
		return Plan{}, fmt.Errorf("%w: product %q adapter %q", ErrPlanProduct, report.Product, report.AdapterID)
	}
	if report.State != native.StateDetected {
		return Plan{}, fmt.Errorf("%w: pip state is %s: %s", ErrPlanInvalid, report.State, strings.Join(report.Blockers, "; "))
	}
	if report.ActiveTransactions {
		return Plan{}, fmt.Errorf("%w: active pip cache transaction evidence", ErrPlanInvalid)
	}
	if len(report.Blockers) > 0 {
		return Plan{}, fmt.Errorf("%w: %s", ErrPlanInvalid, strings.Join(report.Blockers, "; "))
	}
	if report.CacheRoot == "" || report.CacheCanonicalRoot == "" || !filepath.IsAbs(report.CacheCanonicalRoot) {
		return Plan{}, fmt.Errorf("%w: cache root unresolved", ErrPlanInvalid)
	}
	if filepath.Clean(report.CacheRoot) != filepath.Clean(report.CacheCanonicalRoot) {
		return Plan{}, fmt.Errorf("%w: cache root is not canonical", ErrPlanInvalid)
	}
	if len(report.Targets) > MaxTargets {
		return Plan{}, fmt.Errorf("%w: %d targets exceed %d", ErrPlanLimit, len(report.Targets), MaxTargets)
	}

	p := Plan{
		SchemaVersion:       SchemaVersion,
		CreatedAt:           now.UTC(),
		ExpiresAt:           now.UTC().Add(ttl),
		Product:             report.Product,
		AdapterID:           report.AdapterID,
		AdapterVersion:      report.AdapterVersion,
		PolicyVersion:       PolicyVersion,
		CacheRoot:           report.CacheRoot,
		CacheCanonicalRoot:  report.CacheCanonicalRoot,
		CacheDevice:         report.CacheDevice,
		CacheInode:          report.CacheInode,
		Preconditions:       append([]string{}, planPreconditions...),
		Targets:             make([]Target, 0, len(report.Targets)),
		Blocked:             make([]BlockedOperation, 0, len(report.Blocked)),
		EstimatedReclaimMin: 0,
		ReclaimBasis:        "conditional upper bound from observed st_blocks*512; APFS free-space delta, clones, snapshots and concurrent activity are not predicted",
	}
	seen := make(map[string]struct{}, len(report.Targets))
	for _, target := range report.Targets {
		if !validTargetPath(target.RelativePath) {
			return Plan{}, fmt.Errorf("%w: target outside wheel cache shape: %q", ErrPlanInvalid, target.RelativePath)
		}
		if target.LinkCount != 1 || target.FileType != "regular" {
			return Plan{}, fmt.Errorf("%w: target identity is not a single-link regular file: %q", ErrPlanInvalid, target.RelativePath)
		}
		if _, duplicate := seen[target.RelativePath]; duplicate {
			return Plan{}, fmt.Errorf("%w: duplicate target %q", ErrPlanInvalid, target.RelativePath)
		}
		seen[target.RelativePath] = struct{}{}
		if target.Allocated > ^uint64(0)-p.EstimatedReclaimMax {
			return Plan{}, fmt.Errorf("%w: reclaim estimate overflow", ErrPlanInvalid)
		}
		p.EstimatedReclaimMax += target.Allocated
		p.Targets = append(p.Targets, Target{
			RelativePath:    target.RelativePath,
			FileType:        target.FileType,
			Device:          target.Device,
			Inode:           target.Inode,
			ParentDevice:    target.ParentDevice,
			ParentInode:     target.ParentInode,
			LinkCount:       target.LinkCount,
			Size:            target.Size,
			Allocated:       target.Allocated,
			ModTimeUnixNano: target.ModTimeUnixNano,
		})
	}
	for _, blocked := range report.Blocked {
		p.Blocked = append(p.Blocked, BlockedOperation{RelativePath: blocked.RelativePath, Reason: blocked.Reason})
	}
	if free, err := FreeBytes(report.CacheCanonicalRoot); err == nil {
		p.FreeBytesBefore = &free
	}

	digest, err := p.computeDigest()
	if err != nil {
		return Plan{}, err
	}
	p.Digest = digest
	p.PlanID = planIDFor(digest)
	return p, nil
}

func planIDFor(digest string) string { return "plan-" + digest[:16] }

// computeDigest hashes the plan with Digest and PlanID blanked, since PlanID is
// derived from the digest. Field order is fixed by the struct, so the encoding
// is deterministic.
func (p Plan) computeDigest() (string, error) {
	copy := p
	copy.Digest = ""
	copy.PlanID = ""
	data, err := json.Marshal(copy)
	if err != nil {
		return "", fmt.Errorf("%w: digest encode: %v", ErrPlanInvalid, err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// ValidateFormat revalidates schema, identity and integrity digest.
func (p Plan) ValidateFormat() error {
	if p.SchemaVersion != SchemaVersion {
		return fmt.Errorf("%w: schema %d", ErrPlanInvalid, p.SchemaVersion)
	}
	if p.Product != native.PipProduct || p.AdapterID != native.PipAdapterID {
		return fmt.Errorf("%w: product %q adapter %q", ErrPlanProduct, p.Product, p.AdapterID)
	}
	if p.PolicyVersion != PolicyVersion {
		return fmt.Errorf("%w: policy version %q", ErrPlanInvalid, p.PolicyVersion)
	}
	if !planIDPattern.MatchString(p.PlanID) {
		return fmt.Errorf("%w: plan id %q", ErrPlanInvalid, p.PlanID)
	}
	if p.CacheRoot == "" || !filepath.IsAbs(p.CacheRoot) || p.CacheCanonicalRoot == "" || !filepath.IsAbs(p.CacheCanonicalRoot) {
		return fmt.Errorf("%w: cache roots are not absolute", ErrPlanInvalid)
	}
	if filepath.Clean(p.CacheCanonicalRoot) != filepath.Clean(p.CacheRoot) {
		return fmt.Errorf("%w: cache root is not canonical", ErrPlanInvalid)
	}
	if len(p.Targets) > MaxTargets {
		return fmt.Errorf("%w: %d targets", ErrPlanLimit, len(p.Targets))
	}
	var total uint64
	seen := make(map[string]struct{}, len(p.Targets))
	for _, target := range p.Targets {
		if !validTargetPath(target.RelativePath) {
			return fmt.Errorf("%w: target shape %q", ErrPlanInvalid, target.RelativePath)
		}
		if target.LinkCount != 1 || target.FileType != "regular" {
			return fmt.Errorf("%w: target identity %q", ErrPlanInvalid, target.RelativePath)
		}
		if _, duplicate := seen[target.RelativePath]; duplicate {
			return fmt.Errorf("%w: duplicate target %q", ErrPlanInvalid, target.RelativePath)
		}
		seen[target.RelativePath] = struct{}{}
		if target.Allocated > ^uint64(0)-total {
			return fmt.Errorf("%w: reclaim total overflow", ErrPlanInvalid)
		}
		total += target.Allocated
	}
	if total != p.EstimatedReclaimMax {
		return fmt.Errorf("%w: reclaim estimate does not match targets", ErrPlanInvalid)
	}
	digest, err := p.computeDigest()
	if err != nil {
		return err
	}
	if digest != p.Digest {
		return fmt.Errorf("%w: integrity digest mismatch", ErrPlanInvalid)
	}
	if p.PlanID != planIDFor(digest) {
		return fmt.Errorf("%w: plan id does not match digest", ErrPlanInvalid)
	}
	return nil
}

// ValidateWindow rejects future, expired and zero-length plans.
func (p Plan) ValidateWindow(now time.Time) error {
	if p.CreatedAt.IsZero() || p.ExpiresAt.IsZero() || !p.ExpiresAt.After(p.CreatedAt) {
		return fmt.Errorf("%w: invalid validity window", ErrPlanInvalid)
	}
	if now.Before(p.CreatedAt) {
		return fmt.Errorf("%w: plan creation time is in the future", ErrPlanInvalid)
	}
	if !now.Before(p.ExpiresAt) {
		return fmt.Errorf("%w: expired at %s", ErrPlanExpired, p.ExpiresAt.UTC().Format(time.RFC3339))
	}
	return nil
}

// Store persists plans in one owner-only directory.
type Store struct {
	Dir string
}

// OpenStore locates the plan directory. MACDIAG_STATE_DIR relocates state only;
// it never changes which operations a plan authorizes.
func OpenStore() (Store, error) {
	if base := strings.TrimSpace(os.Getenv("MACDIAG_STATE_DIR")); base != "" {
		if !filepath.IsAbs(base) {
			return Store{}, fmt.Errorf("MACDIAG_STATE_DIR must be absolute")
		}
		return Store{Dir: filepath.Join(base, "plans")}, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return Store{}, fmt.Errorf("resolve config dir: %w", err)
	}
	return Store{Dir: filepath.Join(base, "macdiag", "plans")}, nil
}

// Save writes a plan atomically with owner-only permissions and returns its path.
func (s Store) Save(p Plan) (string, error) {
	if s.Dir == "" {
		return "", fmt.Errorf("%w: empty plan directory", ErrPlanInvalid)
	}
	if err := p.ValidateFormat(); err != nil {
		return "", err
	}
	// Reject an existing symlink before MkdirAll/Chmod, which would follow it
	// and mutate the link target's permissions.
	if info, err := os.Lstat(s.Dir); err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%w: plan directory is not a real directory", ErrPlanInvalid)
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return "", err
	}
	created, err := os.Lstat(s.Dir)
	if err != nil {
		return "", err
	}
	if !created.IsDir() || created.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: plan directory is not a real directory", ErrPlanInvalid)
	}
	if err := os.Chmod(s.Dir, 0o700); err != nil {
		return "", err
	}
	if err := checkStoreDir(s.Dir); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(s.Dir, ".plan-*.tmp")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return "", err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	final := filepath.Join(s.Dir, p.PlanID+".json")
	if err := os.Rename(tmpName, final); err != nil {
		return "", err
	}
	return final, nil
}

// Load reads a plan by exact ID and refuses symlinks, foreign ownership,
// writable-by-others files, oversized documents and digest mismatches.
func (s Store) Load(id string) (Plan, error) {
	if !planIDPattern.MatchString(id) {
		return Plan{}, fmt.Errorf("%w: plan id %q", ErrPlanInvalid, id)
	}
	if err := checkStoreDir(s.Dir); err != nil {
		return Plan{}, err
	}
	path := filepath.Join(s.Dir, id+".json")
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Plan{}, fmt.Errorf("%w: plan %s is not available (already executed or removed)", ErrPlanInvalid, id)
		}
		return Plan{}, err
	}
	if !info.Mode().IsRegular() {
		return Plan{}, fmt.Errorf("%w: plan file is not a regular file", ErrPlanInvalid)
	}
	if info.Mode().Perm()&0o022 != 0 {
		return Plan{}, fmt.Errorf("%w: plan file is writable by group or others", ErrPlanInvalid)
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Uid != uint32(os.Geteuid()) {
		return Plan{}, fmt.Errorf("%w: plan file owner is not the current user", ErrPlanInvalid)
	}
	file, err := os.Open(path)
	if err != nil {
		return Plan{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxPlanBytes+1))
	if err != nil {
		return Plan{}, err
	}
	if len(data) > maxPlanBytes {
		return Plan{}, fmt.Errorf("%w: plan file exceeds %d bytes", ErrPlanLimit, maxPlanBytes)
	}
	var p Plan
	if err := json.Unmarshal(data, &p); err != nil {
		return Plan{}, fmt.Errorf("%w: decode: %v", ErrPlanInvalid, err)
	}
	if p.PlanID != id {
		return Plan{}, fmt.Errorf("%w: plan id mismatch", ErrPlanInvalid)
	}
	if err := p.ValidateFormat(); err != nil {
		return Plan{}, err
	}
	return p, nil
}

func checkStoreDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: plan directory is not a real directory", ErrPlanInvalid)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%w: plan directory is writable or readable by others", ErrPlanInvalid)
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("%w: plan directory owner is not the current user", ErrPlanInvalid)
	}
	return nil
}

// MarkExecuted prevents a plan from being applied twice.
func (s Store) MarkExecuted(id string) error {
	if !planIDPattern.MatchString(id) {
		return fmt.Errorf("%w: plan id %q", ErrPlanInvalid, id)
	}
	return os.Rename(filepath.Join(s.Dir, id+".json"), filepath.Join(s.Dir, id+".executed"))
}

// FreeBytes reports bytes available to the current user on the volume holding
// path. APFS purgeable space and snapshots are not resolved.
func FreeBytes(path string) (uint64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, err
	}
	blockSize := uint64(stat.Bsize)
	blocks := uint64(stat.Bavail)
	if blockSize != 0 && blocks > ^uint64(0)/blockSize {
		return 0, fmt.Errorf("free-space accounting overflow")
	}
	return blocks * blockSize, nil
}

// Delta returns after-before without wrapping.
func Delta(before, after uint64) int64 {
	if after >= before {
		gap := after - before
		if gap > uint64(^uint64(0)>>1) {
			return int64(^uint64(0) >> 1)
		}
		return int64(gap)
	}
	gap := before - after
	if gap > uint64(^uint64(0)>>1) {
		return -int64(^uint64(0) >> 1)
	}
	return -int64(gap)
}
