package plan

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/tiroq/macdiag/internal/app/cleanup/native"
)

// defaultActivityInterval bounds how long one removal run may proceed between
// activity probes. Detection of a browser starting mid-run is therefore
// delayed by at most this interval plus one batch of removals; the probe itself
// costs one /bin/ps spawn.
const defaultActivityInterval = 250 * time.Millisecond

var (
	// ErrConfirmationRequired means the exact plan was not confirmed.
	ErrConfirmationRequired = errors.New("exact cleanup plan confirmation is required")
	// ErrSafetyRejected means revalidation failed before any removal.
	ErrSafetyRejected = errors.New("cleanup execution rejected: safety could not be established")
	// ErrPartialExecution means some planned operations were skipped or failed.
	ErrPartialExecution = errors.New("cleanup execution was partial")
)

// ReportSchemaVersion identifies the serialized execution-report contract.
const ReportSchemaVersion = 1

// Operation records the final state of one planned target.
type Operation struct {
	RelativePath string `json:"relative_path"`
	Status       string `json:"status"`
	Reason       string `json:"reason,omitempty"`
	Allocated    uint64 `json:"allocated_bytes"`
}

// Report is the execution record. Planned allocation is not reclaimed space:
// allocation and APFS free-space delta are reported separately.
type Report struct {
	SchemaVersion int       `json:"schema_version"`
	PlanID        string    `json:"plan_id"`
	PlanDigest    string    `json:"plan_digest,omitempty"`
	PlanCreatedAt time.Time `json:"plan_created_at,omitzero"`
	PlanExpiresAt time.Time `json:"plan_expires_at,omitzero"`

	Product               string    `json:"product"`
	AdapterID             string    `json:"adapter_id"`
	AdapterVersion        string    `json:"adapter_version"`
	PolicyVersion         string    `json:"policy_version"`
	Status                string    `json:"status"`
	StartedAt             time.Time `json:"started_at"`
	FinishedAt            time.Time `json:"finished_at"`
	Planned               int       `json:"planned_operations"`
	PlannedAllocatedBytes uint64    `json:"planned_allocated_bytes"`

	Executed int `json:"executed_operations"`
	Skipped  int `json:"skipped_operations"`
	Failed   int `json:"failed_operations"`

	Operations []Operation        `json:"operations"`
	Blocked    []BlockedOperation `json:"blocked_operations"`
	Preflight  []string           `json:"preflight_errors,omitempty"`

	ObservedAllocatedBytes uint64  `json:"observed_allocated_bytes"`
	FreeBytesBefore        *uint64 `json:"free_bytes_before,omitempty"`
	FreeBytesAfter         *uint64 `json:"free_bytes_after,omitempty"`
	FreeSpaceDelta         *int64  `json:"free_space_delta_bytes,omitempty"`

	Partial bool `json:"partial"`
	// StopReason names the mid-execution condition that stopped remaining
	// operations; every remaining target is reported as skipped.
	StopReason string `json:"stop_reason,omitempty"`
}

// Options configures one apply. Test seams are explicit; production callers
// pass only Confirm and streams.
type Options struct {
	Confirm string
	Input   io.Reader
	Output  io.Writer
	// Store records the plan as executed. Nil uses the default plan directory.
	Store *Store

	// Test seams stay unexported so CLI callers cannot replace safety checks.
	now        func() time.Time
	activity   func(context.Context) (bool, error)
	verifyRoot func(context.Context, string) (bool, error)
	remove     func(root *os.Root, name string) error
}

// Apply revalidates a plan and removes only its verified wheel-cache targets.
// It returns a report for every outcome; a non-nil error accompanies rejected
// and partial executions so callers surface failure.
func Apply(ctx context.Context, p Plan, opts Options) (Report, error) {
	now := time.Now
	if opts.now != nil {
		now = opts.now
	}
	if opts.remove == nil {
		opts.remove = func(root *os.Root, name string) error { return root.Remove(name) }
	}

	report := Report{
		SchemaVersion:         ReportSchemaVersion,
		PlanID:                p.PlanID,
		PlanDigest:            p.Digest,
		PlanCreatedAt:         p.CreatedAt,
		PlanExpiresAt:         p.ExpiresAt,
		Product:               p.Product,
		AdapterID:             p.AdapterID,
		AdapterVersion:        p.AdapterVersion,
		PolicyVersion:         p.PolicyVersion,
		Status:                "rejected",
		StartedAt:             now().UTC(),
		Planned:               len(p.Targets),
		PlannedAllocatedBytes: p.EstimatedReclaimMax,
		Operations:            []Operation{},
		Blocked:               append([]BlockedOperation{}, p.Blocked...),
	}
	reject := func(reason string) (Report, error) {
		report.Preflight = append(report.Preflight, reason)
		report.Status = "rejected"
		report.FinishedAt = now().UTC()
		return report, fmt.Errorf("%w: %s", ErrSafetyRejected, reason)
	}

	if err := p.ValidateFormat(); err != nil {
		return reject(err.Error())
	}
	pol, ok := policyFor(p.Product)
	if !ok {
		return reject("product has no execution policy: " + p.Product)
	}
	if opts.activity == nil {
		opts.activity = pol.activity
	}
	if opts.verifyRoot == nil {
		opts.verifyRoot = pol.verifyRoot
	}
	if err := p.ValidateWindow(now()); err != nil {
		return reject(err.Error())
	}
	confirmed, err := confirmExact(p, opts)
	if err != nil {
		return reject(err.Error())
	}
	if !confirmed {
		return reject(ErrConfirmationRequired.Error())
	}
	if active, err := opts.activity(ctx); err != nil {
		return reject("concurrent package activity cannot be disproven: " + err.Error())
	} else if active {
		return reject("concurrent " + p.Product + " activity detected")
	}
	if ok, err := opts.verifyRoot(ctx, p.CacheCanonicalRoot); err != nil {
		return reject("cache root verification failed: " + err.Error())
	} else if !ok {
		return reject("cache root is no longer a verified " + p.Product + " cache root")
	}

	canonical, err := native.VerifiedDirectoryRoot(p.CacheCanonicalRoot)
	if err != nil {
		return reject("cache root boundary no longer verified: " + err.Error())
	}
	if canonical != p.CacheCanonicalRoot {
		return reject("cache root canonical path changed")
	}
	rootInfo, err := os.Lstat(canonical)
	if err != nil {
		return reject("cache root stat failed: " + err.Error())
	}
	rootStat, ok := rootInfo.Sys().(*syscall.Stat_t)
	if !ok {
		return reject("cache root metadata unavailable")
	}
	if uint64(rootStat.Dev) != p.CacheDevice || uint64(rootStat.Ino) != p.CacheInode {
		return reject("cache root device or inode changed")
	}

	root, err := os.OpenRoot(canonical)
	if err != nil {
		return reject("cache root cannot be pinned: " + err.Error())
	}
	defer root.Close()
	pinned, err := root.Lstat(".")
	if err != nil {
		return reject("pinned cache root stat failed: " + err.Error())
	}
	if stat, ok := pinned.Sys().(*syscall.Stat_t); ok {
		if uint64(stat.Dev) != p.CacheDevice || uint64(stat.Ino) != p.CacheInode {
			return reject("pinned cache root identity changed")
		}
	}

	if free, err := FreeBytes(canonical); err == nil {
		report.FreeBytesBefore = &free
	}

	// Preflight every ancestor and target before any removal: a plan whose
	// identities no longer hold is rejected as a whole.
	directories := make(map[string]Directory, len(p.Directories))
	for _, dir := range p.Directories {
		directories[dir.RelativePath] = dir
	}
	checked := make(map[string]struct{})
	for _, target := range p.Targets {
		for _, ancestor := range pol.ancestors(target.RelativePath) {
			if _, done := checked[ancestor]; done {
				continue
			}
			checked[ancestor] = struct{}{}
			if err := verifyDirectory(root, ancestor, directories, pol); err != nil {
				return reject(fmt.Sprintf("%s: %v", ancestor, err))
			}
			if err := scanMarkers(root, ancestor); err != nil {
				return reject(err.Error())
			}
		}
		if err := verifyTarget(root, target, directories, pol); err != nil {
			return reject(fmt.Sprintf("%s: %v", target.RelativePath, err))
		}
	}

	// A second activity check closes the window between preflight and mutation.
	if active, err := opts.activity(ctx); err != nil {
		return reject("concurrent package activity cannot be disproven: " + err.Error())
	} else if active {
		return reject("concurrent " + p.Product + " activity detected before removal")
	}

	// Removal runs in bounded batches. Ancestor identity and marker scans are
	// done once per batch and directory, so a 100k-entry cache leaf costs one
	// directory pass per batch instead of one per target, and activity is
	// re-probed at a bounded interval so a browser starting mid-run stops the
	// remaining operations. Chrome is never signalled, quit or killed.
	batchSize := pol.batchSize
	if batchSize < 1 {
		batchSize = 1
	}
	lastProbe := now()
	stopReason := ""
	processed := 0
	for start := 0; start < len(p.Targets) && stopReason == ""; start += batchSize {
		end := start + batchSize
		if end > len(p.Targets) {
			end = len(p.Targets)
		}
		batch := p.Targets[start:end]

		if now().Sub(lastProbe) >= defaultActivityInterval {
			lastProbe = now()
			active, err := opts.activity(ctx)
			switch {
			case err != nil:
				// Fail closed: an unprovable inactivity state stops execution.
				stopReason = "activity cannot be disproven during removal: " + err.Error()
			case active:
				stopReason = "concurrent " + p.Product + " activity detected during removal"
			}
			if stopReason != "" {
				break
			}
		}

		failures := verifyBatch(root, batch, directories, pol)
		for _, target := range batch {
			operation := Operation{RelativePath: target.RelativePath, Allocated: target.Allocated}
			if err := ctx.Err(); err != nil {
				operation.Status = "skipped"
				operation.Reason = "cancelled"
				report.Skipped++
				report.Operations = append(report.Operations, operation)
				continue
			}
			if blockedReason := ancestorFailure(failures, target.RelativePath, pol); blockedReason != "" {
				operation.Status = "skipped"
				operation.Reason = blockedReason
				report.Skipped++
				report.Operations = append(report.Operations, operation)
				continue
			}
			if err := verifyTarget(root, target, directories, pol); err != nil {
				operation.Status = "skipped"
				operation.Reason = "identity changed after preflight: " + err.Error()
				report.Skipped++
				report.Operations = append(report.Operations, operation)
				continue
			}
			if err := opts.remove(root, target.RelativePath); err != nil {
				operation.Status = "failed"
				operation.Reason = err.Error()
				report.Failed++
				report.Operations = append(report.Operations, operation)
				continue
			}
			operation.Status = "executed"
			if target.Allocated <= ^uint64(0)-report.ObservedAllocatedBytes {
				report.ObservedAllocatedBytes += target.Allocated
			}
			report.Executed++
			report.Operations = append(report.Operations, operation)
		}
		processed = end
	}
	if stopReason != "" {
		report.StopReason = stopReason
		for _, target := range p.Targets[processed:] {
			report.Operations = append(report.Operations, Operation{
				RelativePath: target.RelativePath, Status: "skipped", Reason: stopReason, Allocated: target.Allocated,
			})
			report.Skipped++
		}
	}

	if free, err := FreeBytes(canonical); err == nil {
		report.FreeBytesAfter = &free
		if report.FreeBytesBefore != nil {
			delta := Delta(*report.FreeBytesBefore, free)
			report.FreeSpaceDelta = &delta
		}
	}
	report.Partial = report.Skipped > 0 || report.Failed > 0
	switch {
	case ctx.Err() != nil:
		report.Status = "interrupted"
		if report.StopReason == "" {
			report.StopReason = "execution cancelled: " + ctx.Err().Error()
		}
		report.Partial = true
	case report.Partial:
		report.Status = "partial"
	default:
		report.Status = "completed"
	}
	report.FinishedAt = now().UTC()
	store := opts.Store
	if store == nil {
		if opened, err := OpenStore(); err == nil {
			store = &opened
		}
	}
	if store != nil {
		if err := store.MarkExecuted(p.PlanID); err != nil {
			report.Preflight = append(report.Preflight, "plan could not be marked executed: "+err.Error())
		}
	}
	if report.Partial {
		return report, ErrPartialExecution
	}
	return report, nil
}

// ExecutionTimeout bounds one apply from its target count. Removal is linear
// in the number of targets (see the scale test), so the budget is derived from
// measured per-target cost with headroom instead of a flat value that would cut
// a legitimate 100k-entry Chrome plan short.
func ExecutionTimeout(targets int) time.Duration {
	if targets < 0 {
		targets = 0
	}
	limit := time.Minute + time.Duration(targets)*time.Millisecond
	if limit > 10*time.Minute {
		return 10 * time.Minute
	}
	return limit
}

func confirmExact(p Plan, opts Options) (bool, error) {
	if opts.Confirm != "" {
		return opts.Confirm == p.PlanID, nil
	}
	if opts.Input == nil || !isTerminalReader(opts.Input) {
		return false, ErrConfirmationRequired
	}
	if opts.Output != nil {
		fmt.Fprintf(opts.Output, "Plan %s: %d targets, up to %d bytes\n", p.PlanID, len(p.Targets), p.EstimatedReclaimMax)
		for _, target := range p.Targets {
			fmt.Fprintf(opts.Output, "  remove %s\n", target.RelativePath)
		}
		for _, blocked := range p.Blocked {
			fmt.Fprintf(opts.Output, "  blocked %s: %s\n", blocked.RelativePath, blocked.Reason)
		}
		fmt.Fprintf(opts.Output, "Type the plan ID to confirm: ")
	}
	scanner := bufio.NewScanner(opts.Input)
	if !scanner.Scan() {
		return false, scanner.Err()
	}
	return strings.TrimSpace(scanner.Text()) == p.PlanID, nil
}

func isTerminalReader(in io.Reader) bool {
	file, ok := in.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// verifyDirectory revalidates one planned ancestor inside the pinned cache
// root: a real directory, never a symlink, with unchanged device and inode.
func verifyDirectory(root *os.Root, relative string, directories map[string]Directory, pol productPolicy) error {
	if !pol.validDir(relative) {
		return fmt.Errorf("not a verified cache directory path")
	}
	want, ok := directories[relative]
	if !ok {
		return fmt.Errorf("directory identity is not in the plan")
	}
	info, err := root.Lstat(relative)
	if err != nil {
		return fmt.Errorf("directory stat: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("directory is a symlink")
	}
	if !info.IsDir() {
		return fmt.Errorf("directory is not a directory")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("directory metadata unavailable")
	}
	if uint64(stat.Dev) != want.Device || uint64(stat.Ino) != want.Inode {
		return fmt.Errorf("directory device or inode changed")
	}
	return nil
}

func verifyTarget(root *os.Root, target Target, directories map[string]Directory, pol productPolicy) error {
	if !pol.validTarget(target.RelativePath) {
		return fmt.Errorf("not a verified cache entry path")
	}
	ancestors := pol.ancestors(target.RelativePath)
	parentRel := ancestors[len(ancestors)-1]
	want, ok := directories[parentRel]
	if !ok {
		return fmt.Errorf("parent directory identity is not in the plan")
	}
	parentInfo, err := root.Lstat(parentRel)
	if err != nil {
		return fmt.Errorf("parent stat: %w", err)
	}
	if parentInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("parent is a symlink")
	}
	if !parentInfo.IsDir() {
		return fmt.Errorf("parent is not a directory")
	}
	parentStat, ok := parentInfo.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("parent metadata unavailable")
	}
	if uint64(parentStat.Dev) != want.Device || uint64(parentStat.Ino) != want.Inode {
		return fmt.Errorf("parent device or inode changed")
	}
	if uint64(parentStat.Dev) != target.ParentDevice || uint64(parentStat.Ino) != target.ParentInode {
		return fmt.Errorf("parent identity does not match the planned target")
	}
	info, err := root.Lstat(target.RelativePath)
	if err != nil {
		return fmt.Errorf("target stat: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("target is a symlink")
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("target is not a regular file")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("target metadata unavailable")
	}
	switch {
	case uint64(stat.Dev) != target.Device:
		return fmt.Errorf("target device changed")
	case uint64(stat.Ino) != target.Inode:
		return fmt.Errorf("target inode changed")
	case uint64(stat.Nlink) != target.LinkCount:
		return fmt.Errorf("target link count changed")
	case uint64(maxInt64(info.Size())) != target.Size:
		return fmt.Errorf("target size changed")
	case info.ModTime().UnixNano() != target.ModTimeUnixNano:
		return fmt.Errorf("target modification time changed")
	}
	return nil
}

// scanMarkers fails closed when a transient marker suggests in-flight package
// activity in the target directory.
func scanMarkers(root *os.Root, parentRel string) error {
	dir, err := root.Open(parentRel)
	if err != nil {
		return fmt.Errorf("parent directory open failed: %w", err)
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return fmt.Errorf("parent directory read failed: %w", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case strings.HasSuffix(name, ".lock"), strings.HasSuffix(name, ".tmp"),
			strings.HasSuffix(name, ".part"), strings.HasSuffix(name, ".incomplete"):
			return fmt.Errorf("transient activity marker in %s: %s", parentRel, name)
		}
	}
	return nil
}

// verifyBatch revalidates the ancestor chain of one batch: every unique
// directory is checked once for identity and transient markers, so the cost is
// proportional to the cache layout, not to the number of targets. The returned
// map names, per directory, the reason its targets must be skipped.
func verifyBatch(root *os.Root, batch []Target, directories map[string]Directory, pol productPolicy) map[string]string {
	failures := make(map[string]string)
	checked := make(map[string]struct{}, len(batch)*2)
	for _, target := range batch {
		for _, ancestor := range pol.ancestors(target.RelativePath) {
			if _, done := checked[ancestor]; done {
				continue
			}
			checked[ancestor] = struct{}{}
			if err := verifyDirectory(root, ancestor, directories, pol); err != nil {
				failures[ancestor] = "ancestor changed after preflight: " + err.Error()
				continue
			}
			if err := scanMarkers(root, ancestor); err != nil {
				failures[ancestor] = err.Error()
			}
		}
	}
	return failures
}

// ancestorFailure reports the first blocked ancestor of a target, so a marker
// or replaced directory appearing after preflight skips the remaining targets
// in that chain.
func ancestorFailure(failures map[string]string, relative string, pol productPolicy) string {
	if len(failures) == 0 {
		return ""
	}
	for _, ancestor := range pol.ancestors(relative) {
		if reason, bad := failures[ancestor]; bad {
			return reason
		}
	}
	return ""
}

func verifyPipRoot(ctx context.Context, canonical string) (bool, error) {
	roots, err := native.VerifiedPipCacheRoots(ctx)
	if err != nil {
		return false, err
	}
	for _, root := range roots {
		if root == canonical {
			return true, nil
		}
	}
	return false, nil
}

func verifyChromeRoot(ctx context.Context, canonical string) (bool, error) {
	root, err := native.VerifiedChromeCacheRoot(ctx)
	if err != nil {
		return false, err
	}
	return root == canonical, nil
}

func maxInt64(value int64) int64 {
	if value < 0 {
		return 0
	}
	return value
}

func verifyVSCodeRoot(ctx context.Context, canonical string) (bool, error) {
	root, err := native.VerifiedVSCodeCacheRoot(ctx)
	if err != nil {
		return false, err
	}
	return root == canonical, nil
}

func verifyHomebrewRoot(ctx context.Context, canonical string) (bool, error) {
	roots, err := native.VerifiedHomebrewCacheRoots(ctx)
	if err != nil {
		return false, err
	}
	for _, root := range roots {
		if root == canonical {
			return true, nil
		}
	}
	return false, nil
}
