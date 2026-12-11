// Package plan turns verified pip wheel-cache inventory into an immutable,
// bounded cleanup plan and executes only that plan after revalidation.
package plan

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/tiroq/macdiag/internal/app/cleanup/native"
)

const (
	// SchemaVersion identifies the serialized plan contract. Version 2 records
	// nested cache paths and their directory identity chains.
	SchemaVersion = 2
	// PolicyVersion identifies pip executor safety semantics. Policy 2 requires
	// nested-path ancestor revalidation and native pip inventory evidence.
	PolicyVersion = "2"
	// ChromePolicyVersion identifies chrome executor safety semantics. Policy 1
	// requires a verified Chrome cache root, a strict generated-cache entry
	// shape and browser inactivity at apply.
	ChromePolicyVersion = "1"
	// VSCodePolicyVersion identifies VS Code executor safety semantics. Policy 1
	// requires a verified Microsoft VS Code user-data root, strict generated
	// code-cache/VSIX shapes and editor inactivity at apply.
	VSCodePolicyVersion = "1"
	// HomebrewPolicyVersion identifies Homebrew executor safety semantics.
	// Policy 1 requires one verified cache root, content-addressed downloads
	// only and Homebrew inactivity at apply.
	HomebrewPolicyVersion = "1"
	// DefaultTTL bounds how long a plan may be applied.
	DefaultTTL = 15 * time.Minute
	// MaxTargets bounds one pip plan independently of inventory budgets.
	MaxTargets = 10000
	// MaxChromeTargets bounds one Chrome plan. Chrome's generated caches hold
	// roughly 110k entry files on a long-lived profile, so the bound is larger
	// while staying a bound.
	MaxChromeTargets = 150000
	// MaxVSCodeTargets bounds one VS Code plan. 150k of the longest supported
	// entry path stays below the plan byte ceiling; an adversarial blocked
	// list can still exceed it, in which case Save fails before execution.
	MaxVSCodeTargets = 150000
	// MaxHomebrewTargets bounds one Homebrew plan. A downloads directory with
	// more completed artifacts than this is not planned.
	MaxHomebrewTargets = 20000
	// HomebrewBatchSize bounds revalidation between Homebrew removals. One
	// downloads/ directory read per 32 unlinks stays linear in practice while
	// bounding the residual window after a marker appears.
	HomebrewBatchSize = 32
	// VSCodeBatchSize bounds revalidation between VS Code removal batches.
	VSCodeBatchSize = 256
	// ChromeBatchSize bounds how many Chrome targets between ancestor and
	// marker revalidation passes. A 100k-entry leaf re-read once per 256
	// unlinks stays linear; the cost of the residual window is bounded to 256
	// removals after a directory stops being marker-free.
	ChromeBatchSize = 256
	// planByteCeiling is the largest plan document Load reads before deciding
	// on the product-specific limit.
	planByteCeiling = 64 << 20
	maxPipPlanBytes = 16 << 20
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
	// ErrNoEligibleTargets marks a verified inventory with nothing removable.
	// An empty plan is a no-op, never a successful cleanup.
	ErrNoEligibleTargets = errors.New("no eligible cleanup targets")
)

var planIDPattern = regexp.MustCompile(`^plan-[0-9a-f]{16}$`)

// productPolicy is the per-product execution policy. A plan is executable only
// when its product, policy version and target shapes match one entry here.
type productPolicy struct {
	version       string
	preconditions []string
	maxTargets    int
	maxPlanBytes  int64
	// validTarget accepts exactly the removable path shapes of the product.
	// Discovery and execution share it so a path never passes one and not the
	// other.
	validTarget func(string) bool
	validDir    func(string) bool
	ancestors   func(string) []string
	activity    func(context.Context) (bool, error)
	verifyRoot  func(context.Context, string) (bool, error)
	// batchSize is the number of targets between ancestor and marker
	// revalidation passes. Pip wheels live in tiny per-hash directories, so
	// every unlink is revalidated; a Chrome cache leaf holds ~100k entries, so
	// revalidating per target would re-read the whole leaf per unlink.
	batchSize int
}

var pipPolicy = productPolicy{
	version:       PolicyVersion,
	preconditions: pipPreconditions,
	maxTargets:    MaxTargets,
	maxPlanBytes:  maxPipPlanBytes,
	validTarget:   native.IsWheelRelativePath,
	validDir:      native.IsWheelDirectoryPath,
	ancestors:     native.PathAncestors,
	activity:      native.DetectPipActivity,
	verifyRoot:    verifyPipRoot,
	batchSize:     1,
}

var vscodePolicy = productPolicy{
	version:       VSCodePolicyVersion,
	preconditions: vscodePreconditions,
	maxTargets:    MaxVSCodeTargets,
	maxPlanBytes:  planByteCeiling,
	validTarget:   native.IsVSCodeCacheEntryPath,
	validDir:      native.IsVSCodeCacheDirectoryPath,
	ancestors:     native.PathAncestors,
	activity:      native.DetectVSCodeActivity,
	verifyRoot:    verifyVSCodeRoot,
	batchSize:     VSCodeBatchSize,
}

var chromePolicy = productPolicy{
	version:       ChromePolicyVersion,
	preconditions: chromePreconditions,
	maxTargets:    MaxChromeTargets,
	maxPlanBytes:  planByteCeiling,
	validTarget:   native.IsChromeCacheEntryPath,
	validDir:      native.IsChromeCacheDirectoryPath,
	ancestors:     native.PathAncestors,
	activity:      native.DetectChromeActivity,
	verifyRoot:    verifyChromeRoot,
	batchSize:     ChromeBatchSize,
}

var homebrewPolicy = productPolicy{
	version:       HomebrewPolicyVersion,
	preconditions: homebrewPreconditions,
	maxTargets:    MaxHomebrewTargets,
	maxPlanBytes:  planByteCeiling,
	validTarget:   native.IsHomebrewCacheArtifactPath,
	validDir:      native.IsHomebrewDownloadsDirectoryPath,
	ancestors:     native.PathAncestors,
	activity:      native.DetectHomebrewActivity,
	verifyRoot:    verifyHomebrewRoot,
	batchSize:     HomebrewBatchSize,
}

func policyFor(product string) (productPolicy, bool) {
	switch product {
	case native.PipProduct:
		return pipPolicy, true
	case native.ChromeProduct:
		return chromePolicy, true
	case native.VSCodeProduct:
		return vscodePolicy, true
	case native.HomebrewAdapterID:
		return homebrewPolicy, true
	}
	return productPolicy{}, false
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

// Directory is one verified ancestor of a target inside the cache root.
type Directory struct {
	RelativePath string `json:"relative_path"`
	Device       uint64 `json:"device"`
	Inode        uint64 `json:"inode"`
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
	Directories   []Directory        `json:"directories"`
	Blocked       []BlockedOperation `json:"blocked_operations"`

	EstimatedReclaimMin uint64 `json:"estimated_reclaim_min_bytes"`
	EstimatedReclaimMax uint64 `json:"estimated_reclaim_max_bytes"`
	ReclaimBasis        string `json:"reclaim_basis"`

	Digest string `json:"digest"`
}

var pipPreconditions = []string{
	"exactly one verified pip cache root produced the plan",
	"plan integrity digest revalidated at apply",
	"plan expiration revalidated at apply",
	"exact plan confirmation supplied at apply",
	"cache root canonical boundary, device and inode revalidated at apply",
	"no concurrent pip activity at apply",
	"every target is listed by installed pip cache inventory (pip cache list --format=abspath)",
	"every target revalidated: regular .whl, link count 1, expected parent, device, inode, size and modification time",
	"every ancestor directory revalidated: real directory, unchanged device and inode, no symlink",
	"only <cache>/wheels/<hex>/.../<file>.whl is removed; no directory, origin.json, HTTP cache, environment, installed package or configuration is touched",
}

var vscodePreconditions = []string{
	"exactly one verified Microsoft Visual Studio Code user-data root produced the plan",
	"installation identity (Code, com.microsoft.VSCode) revalidated at apply",
	"plan integrity digest revalidated at apply",
	"plan expiration revalidated at apply",
	"exact plan confirmation supplied at apply",
	"user-data root canonical boundary, device and inode revalidated at apply",
	"no Microsoft Visual Studio Code process or helper is running at apply; the editor is never quit or signalled",
	"every target is a generated code-cache entry under CachedData/<40 hex>/chrome/js|wasm or an upstream-named cached VSIX directly under CachedExtensionVSIXs",
	"every target revalidated: regular single-link file, expected parent, device, inode, size and modification time",
	"every ancestor directory revalidated: real directory, unchanged device and inode, no symlink",
	"only verified generated cache files are removed; User settings, keybindings, snippets, profiles, workspace and global storage, installed extensions, extension configuration and credentials, local history, backups, open-editor recovery state, AI models, updater and ShipIt caches and project files are untouched",
}

var homebrewPreconditions = []string{
	"exactly one verified Homebrew cache root produced the plan",
	"a supported Homebrew installation still reports that cache root at apply",
	"plan integrity digest revalidated at apply",
	"plan expiration revalidated at apply",
	"exact plan confirmation supplied at apply",
	"cache root canonical boundary, device and inode revalidated at apply",
	"no Homebrew process is running at apply; Homebrew is never signalled, quit or killed",
	"every target is a completed content-addressed download (<64 hex>--<name>) directly under downloads/",
	"every target revalidated: regular single-link file, expected parent, device, inode, size and modification time",
	"every ancestor directory revalidated: real directory, unchanged device and inode, no symlink",
	"no .lock, .tmp, .part or .incomplete marker exists in downloads/ at apply",
	"only that downloaded artifact is removed; Cellar, Caskroom, installed packages, repositories, taps, configuration, active downloads, locks, API metadata and unknown artifacts are untouched",
}

var chromePreconditions = []string{
	"exactly one verified Google Chrome cache root produced the plan",
	"plan integrity digest revalidated at apply",
	"plan expiration revalidated at apply",
	"exact plan confirmation supplied at apply",
	"cache root canonical boundary, device and inode revalidated at apply",
	"no Google Chrome process or helper is running at apply; the browser is never quit or signalled",
	"every target is a generated cache entry (<16 hex>_<stream>) directly inside Cache/Cache_Data or Code Cache/js|wasm",
	"every target revalidated: regular single-link file, expected parent, device, inode, size and modification time",
	"every ancestor directory revalidated: real directory, unchanged device and inode, no symlink",
	"only verified cache entry files are removed; cookies, passwords, history, bookmarks, IndexedDB, Local Storage, Service Workers, extensions, profiles, GPUCache, AI models, Application Support data and cache index files are untouched",
}

// scanInput is the product-neutral subset of an adapter report a plan needs.
type scanInput struct {
	Product        string
	AdapterID      string
	AdapterVersion string
	State          native.State
	Blockers       []string
	Active         bool
	CacheRoot      string
	CanonicalRoot  string
	CacheDevice    uint64
	CacheInode     uint64
	Targets        []native.CacheTarget
	Directories    []native.CacheDirectory
	Blocked        []native.CacheBlocked
}

// Build converts a verified pip report into a plan. It refuses ambiguous,
// incomplete or unsafe reports and never mutates the cache.
func Build(now time.Time, report native.PipReport, ttl time.Duration) (Plan, error) {
	return build(now, scanInput{
		Product:        report.Product,
		AdapterID:      report.AdapterID,
		AdapterVersion: report.AdapterVersion,
		State:          report.State,
		Blockers:       report.Blockers,
		Active:         report.ActiveTransactions,
		CacheRoot:      report.CacheRoot,
		CanonicalRoot:  report.CacheCanonicalRoot,
		CacheDevice:    report.CacheDevice,
		CacheInode:     report.CacheInode,
		Targets:        report.Targets,
		Directories:    report.Directories,
		Blocked:        report.Blocked,
	}, ttl)
}

// BuildVSCode converts a verified Microsoft Visual Studio Code cache report
// into a plan. A running editor is not a viable plan base: its caches change
// under the scan.
func BuildVSCode(now time.Time, report native.VSCodeReport, ttl time.Duration) (Plan, error) {
	return build(now, scanInput{
		Product:        report.Product,
		AdapterID:      report.AdapterID,
		AdapterVersion: report.AdapterVersion,
		State:          report.State,
		Blockers:       report.Blockers,
		Active:         report.AppActive,
		CacheRoot:      report.CacheRoot,
		CanonicalRoot:  report.CanonicalRoot,
		CacheDevice:    report.CacheDevice,
		CacheInode:     report.CacheInode,
		Targets:        report.Targets,
		Directories:    report.Directories,
		Blocked:        report.Blocked,
	}, ttl)
}

// BuildChrome converts a verified Chrome cache report into a plan. A running
// browser is not a viable plan base: its cache changes under the scan.
func BuildChrome(now time.Time, report native.ChromeReport, ttl time.Duration) (Plan, error) {
	return build(now, scanInput{
		Product:        report.Product,
		AdapterID:      report.AdapterID,
		AdapterVersion: report.AdapterVersion,
		State:          report.State,
		Blockers:       report.Blockers,
		Active:         report.BrowserActive,
		CacheRoot:      report.CacheRoot,
		CanonicalRoot:  report.CanonicalRoot,
		CacheDevice:    report.CacheDevice,
		CacheInode:     report.CacheInode,
		Targets:        report.Targets,
		Directories:    report.Directories,
		Blocked:        report.Blocked,
	}, ttl)
}

// BuildHomebrew converts a verified Homebrew report into a plan. It requires
// the adapter's single-root inventory and ignores advisory scan blockers
// (shared cache root, duplicate executable): the report and inventory states
// gate safety instead.
func BuildHomebrew(now time.Time, report native.Report, ttl time.Duration) (Plan, error) {
	inventory := report.Inventory
	if inventory == nil {
		reason := "no single verified Homebrew cache root"
		if len(report.Blockers) > 0 {
			reason += ": " + strings.Join(report.Blockers, "; ")
		}
		return Plan{}, fmt.Errorf("%w: %s", ErrPlanInvalid, reason)
	}
	if inventory.State != native.StateDetected {
		return Plan{}, fmt.Errorf("%w: Homebrew cache inventory state is %s", ErrPlanInvalid, inventory.State)
	}
	return build(now, scanInput{
		Product:        native.HomebrewAdapterID,
		AdapterID:      report.AdapterID,
		AdapterVersion: report.AdapterVersion,
		State:          report.State,
		Active:         inventory.ActiveTransactions,
		CacheRoot:      inventory.Root,
		CanonicalRoot:  inventory.CanonicalRoot,
		CacheDevice:    inventory.Device,
		CacheInode:     inventory.Inode,
		Targets:        inventory.Targets,
		Directories:    inventory.Directories,
		Blocked:        inventory.Blocked,
	}, ttl)
}

func build(now time.Time, in scanInput, ttl time.Duration) (Plan, error) {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	pol, ok := policyFor(in.Product)
	if !ok || in.AdapterID != in.Product {
		return Plan{}, fmt.Errorf("%w: product %q adapter %q", ErrPlanProduct, in.Product, in.AdapterID)
	}
	if in.State != native.StateDetected {
		return Plan{}, fmt.Errorf("%w: %s state is %s: %s", ErrPlanInvalid, in.Product, in.State, strings.Join(in.Blockers, "; "))
	}
	if in.Active {
		return Plan{}, fmt.Errorf("%w: active %s cache activity evidence", ErrPlanInvalid, in.Product)
	}
	if len(in.Blockers) > 0 {
		return Plan{}, fmt.Errorf("%w: %s", ErrPlanInvalid, strings.Join(in.Blockers, "; "))
	}
	if in.CacheRoot == "" || in.CanonicalRoot == "" || !filepath.IsAbs(in.CanonicalRoot) {
		return Plan{}, fmt.Errorf("%w: cache root unresolved", ErrPlanInvalid)
	}
	if filepath.Clean(in.CacheRoot) != filepath.Clean(in.CanonicalRoot) {
		return Plan{}, fmt.Errorf("%w: cache root is not canonical", ErrPlanInvalid)
	}
	if len(in.Targets) > pol.maxTargets {
		return Plan{}, fmt.Errorf("%w: %d targets exceed %d", ErrPlanLimit, len(in.Targets), pol.maxTargets)
	}
	if len(in.Targets) == 0 {
		return Plan{}, fmt.Errorf("%w: verified %s cache inventory contains no removable file", ErrNoEligibleTargets, in.Product)
	}

	reported := make([]Directory, 0, len(in.Directories))
	for _, dir := range in.Directories {
		reported = append(reported, Directory{
			RelativePath: filepath.ToSlash(dir.RelativePath),
			Device:       dir.Device,
			Inode:        dir.Inode,
		})
	}

	p := Plan{
		SchemaVersion:       SchemaVersion,
		CreatedAt:           now.UTC(),
		ExpiresAt:           now.UTC().Add(ttl),
		Product:             in.Product,
		AdapterID:           in.AdapterID,
		AdapterVersion:      in.AdapterVersion,
		PolicyVersion:       pol.version,
		CacheRoot:           in.CacheRoot,
		CacheCanonicalRoot:  in.CanonicalRoot,
		CacheDevice:         in.CacheDevice,
		CacheInode:          in.CacheInode,
		Preconditions:       append([]string{}, pol.preconditions...),
		Targets:             make([]Target, 0, len(in.Targets)),
		Blocked:             make([]BlockedOperation, 0, len(in.Blocked)),
		EstimatedReclaimMin: 0,
		ReclaimBasis:        "conditional upper bound from observed st_blocks*512; APFS free-space delta, clones, snapshots and concurrent activity are not predicted",
	}
	seen := make(map[string]struct{}, len(in.Targets))
	for _, target := range in.Targets {
		if !pol.validTarget(target.RelativePath) {
			return Plan{}, fmt.Errorf("%w: target outside the %s cache shape: %q", ErrPlanInvalid, in.Product, target.RelativePath)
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
	for _, blocked := range in.Blocked {
		p.Blocked = append(p.Blocked, BlockedOperation{RelativePath: blocked.RelativePath, Reason: blocked.Reason})
	}
	directories, err := chainDirectories(p.CacheDevice, p.Targets, reported, pol)
	if err != nil {
		return Plan{}, err
	}
	p.Directories = directories
	if free, err := FreeBytes(in.CanonicalRoot); err == nil {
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

// chainDirectories validates every target's ancestor chain against reported
// directory identities and returns only the directories that contain a target.
// Every ancestor must be present, on the cache device, and the immediate parent
// must match the target's recorded parent identity.
func chainDirectories(cacheDevice uint64, targets []Target, reported []Directory, pol productPolicy) ([]Directory, error) {
	index := make(map[string]Directory, len(reported))
	for _, dir := range reported {
		if !pol.validDir(dir.RelativePath) {
			return nil, fmt.Errorf("%w: directory outside the verified cache shape: %q", ErrPlanInvalid, dir.RelativePath)
		}
		if dir.Device == 0 || dir.Inode == 0 || dir.Device != cacheDevice {
			return nil, fmt.Errorf("%w: directory identity is incomplete or on another device: %q", ErrPlanInvalid, dir.RelativePath)
		}
		if _, duplicate := index[dir.RelativePath]; duplicate {
			return nil, fmt.Errorf("%w: duplicate directory %q", ErrPlanInvalid, dir.RelativePath)
		}
		index[dir.RelativePath] = dir
	}

	used := make(map[string]Directory)
	for _, target := range targets {
		if target.Device != cacheDevice || target.ParentDevice != cacheDevice {
			return nil, fmt.Errorf("%w: target is not on the cache device: %q", ErrPlanInvalid, target.RelativePath)
		}
		ancestors := pol.ancestors(target.RelativePath)
		if len(ancestors) == 0 {
			return nil, fmt.Errorf("%w: target has no directory chain: %q", ErrPlanInvalid, target.RelativePath)
		}
		for _, ancestor := range ancestors {
			dir, ok := index[ancestor]
			if !ok {
				return nil, fmt.Errorf("%w: target ancestor %q is not verified for %q", ErrPlanInvalid, ancestor, target.RelativePath)
			}
			used[ancestor] = dir
		}
		parent := index[ancestors[len(ancestors)-1]]
		if parent.Device != target.ParentDevice || parent.Inode != target.ParentInode {
			return nil, fmt.Errorf("%w: target parent identity does not match the verified directory: %q", ErrPlanInvalid, target.RelativePath)
		}
	}

	directories := make([]Directory, 0, len(used))
	for relative, dir := range used {
		directories = append(directories, Directory{RelativePath: relative, Device: dir.Device, Inode: dir.Inode})
	}
	sort.Slice(directories, func(i, j int) bool { return directories[i].RelativePath < directories[j].RelativePath })
	return directories, nil
}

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
	pol, ok := policyFor(p.Product)
	if !ok || p.AdapterID != p.Product {
		return fmt.Errorf("%w: product %q adapter %q", ErrPlanProduct, p.Product, p.AdapterID)
	}
	if p.PolicyVersion != pol.version {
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
	if len(p.Targets) > pol.maxTargets {
		return fmt.Errorf("%w: %d targets", ErrPlanLimit, len(p.Targets))
	}
	if len(p.Targets) == 0 {
		return fmt.Errorf("%w: plan contains no targets; an empty plan is not executable", ErrPlanInvalid)
	}
	var total uint64
	seen := make(map[string]struct{}, len(p.Targets))
	for _, target := range p.Targets {
		if !pol.validTarget(target.RelativePath) {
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
	directories, err := chainDirectories(p.CacheDevice, p.Targets, p.Directories, pol)
	if err != nil {
		return err
	}
	if len(directories) != len(p.Directories) {
		return fmt.Errorf("%w: plan carries directories that contain no target", ErrPlanInvalid)
	}
	for index := range directories {
		if directories[index] != p.Directories[index] {
			return fmt.Errorf("%w: plan directories are not the verified target ancestors", ErrPlanInvalid)
		}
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
	base, err := stateBaseDir()
	if err != nil {
		return Store{}, err
	}
	return Store{Dir: filepath.Join(base, "plans")}, nil
}

// stateBaseDir is the one trusted MacDiag state directory. A relocated state
// directory never changes which operations a plan authorizes.
func stateBaseDir() (string, error) {
	if base := strings.TrimSpace(os.Getenv("MACDIAG_STATE_DIR")); base != "" {
		if !filepath.IsAbs(base) {
			return "", fmt.Errorf("MACDIAG_STATE_DIR must be absolute")
		}
		return base, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve config dir: %w", err)
	}
	return filepath.Join(base, "macdiag"), nil
}

// ensurePrivateDir creates or verifies one owner-only real directory. A
// pre-existing symlink is rejected before MkdirAll or Chmod could follow it.
func ensurePrivateDir(dir string) error {
	if info, err := os.Lstat(dir); err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: state directory is not a real directory", ErrPlanInvalid)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	created, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !created.IsDir() || created.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: state directory is not a real directory", ErrPlanInvalid)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	return checkStoreDir(dir)
}

// Save writes a plan atomically with owner-only permissions and returns its path.
func (s Store) Save(p Plan) (string, error) {
	if s.Dir == "" {
		return "", fmt.Errorf("%w: empty plan directory", ErrPlanInvalid)
	}
	if err := p.ValidateFormat(); err != nil {
		return "", err
	}
	if err := ensurePrivateDir(s.Dir); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return "", err
	}
	pol, _ := policyFor(p.Product)
	if int64(len(data)) > pol.maxPlanBytes {
		return "", fmt.Errorf("%w: plan document exceeds %d bytes", ErrPlanLimit, pol.maxPlanBytes)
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
	data, err := io.ReadAll(io.LimitReader(file, planByteCeiling+1))
	if err != nil {
		return Plan{}, err
	}
	if len(data) > planByteCeiling {
		return Plan{}, fmt.Errorf("%w: plan file exceeds %d bytes", ErrPlanLimit, planByteCeiling)
	}
	var p Plan
	if err := json.Unmarshal(data, &p); err != nil {
		return Plan{}, fmt.Errorf("%w: decode: %v", ErrPlanInvalid, err)
	}
	if p.PlanID != id {
		return Plan{}, fmt.Errorf("%w: plan id mismatch", ErrPlanInvalid)
	}
	if pol, ok := policyFor(p.Product); ok && int64(len(data)) > pol.maxPlanBytes {
		return Plan{}, fmt.Errorf("%w: plan document exceeds %d bytes", ErrPlanLimit, pol.maxPlanBytes)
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
