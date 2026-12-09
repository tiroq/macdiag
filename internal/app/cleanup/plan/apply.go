package plan

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/tiroq/macdiag/internal/app/cleanup/native"
)

var (
	// ErrConfirmationRequired means the exact plan was not confirmed.
	ErrConfirmationRequired = errors.New("exact cleanup plan confirmation is required")
	// ErrSafetyRejected means revalidation failed before any removal.
	ErrSafetyRejected = errors.New("cleanup execution rejected: safety could not be established")
	// ErrPartialExecution means some planned operations were skipped or failed.
	ErrPartialExecution = errors.New("cleanup execution was partial")
)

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
	PlanID         string    `json:"plan_id"`
	Product        string    `json:"product"`
	AdapterID      string    `json:"adapter_id"`
	AdapterVersion string    `json:"adapter_version"`
	PolicyVersion  string    `json:"policy_version"`
	Status         string    `json:"status"`
	StartedAt      time.Time `json:"started_at"`
	FinishedAt     time.Time `json:"finished_at"`
	Planned        int       `json:"planned_operations"`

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
	if opts.activity == nil {
		opts.activity = native.DetectPipActivity
	}
	if opts.verifyRoot == nil {
		opts.verifyRoot = verifyPipRoot
	}
	if opts.remove == nil {
		opts.remove = func(root *os.Root, name string) error { return root.Remove(name) }
	}

	report := Report{
		PlanID:         p.PlanID,
		Product:        p.Product,
		AdapterID:      p.AdapterID,
		AdapterVersion: p.AdapterVersion,
		PolicyVersion:  p.PolicyVersion,
		Status:         "rejected",
		StartedAt:      now().UTC(),
		Planned:        len(p.Targets),
		Operations:     []Operation{},
		Blocked:        append([]BlockedOperation{}, p.Blocked...),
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
		return reject("concurrent pip activity detected")
	}
	if ok, err := opts.verifyRoot(ctx, p.CacheCanonicalRoot); err != nil {
		return reject("cache root verification failed: " + err.Error())
	} else if !ok {
		return reject("cache root is no longer a configured pip cache root")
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

	// Preflight every target before any removal: a plan whose identities no
	// longer hold is rejected as a whole.
	if err := scanMarkers(root, "wheels"); err != nil {
		return reject(err.Error())
	}
	checkedParents := make(map[string]struct{})
	for _, target := range p.Targets {
		parent := filepath.Dir(target.RelativePath)
		if _, done := checkedParents[parent]; !done {
			checkedParents[parent] = struct{}{}
			if err := scanMarkers(root, parent); err != nil {
				return reject(err.Error())
			}
		}
		if err := verifyTarget(root, target); err != nil {
			return reject(fmt.Sprintf("%s: %v", target.RelativePath, err))
		}
	}

	// A second activity check closes the window between preflight and mutation.
	if active, err := opts.activity(ctx); err != nil {
		return reject("concurrent package activity cannot be disproven: " + err.Error())
	} else if active {
		return reject("concurrent pip activity detected before removal")
	}

	for _, target := range p.Targets {
		operation := Operation{RelativePath: target.RelativePath, Allocated: target.Allocated}
		if err := ctx.Err(); err != nil {
			operation.Status = "skipped"
			operation.Reason = "cancelled"
			report.Skipped++
			report.Operations = append(report.Operations, operation)
			continue
		}
		// Recheck markers immediately before every unlink so a marker that
		// appears after preflight blocks every remaining target in that parent.
		parent := filepath.Dir(target.RelativePath)
		if err := scanMarkers(root, parent); err != nil {
			operation.Status = "skipped"
			operation.Reason = err.Error()
			report.Skipped++
			report.Operations = append(report.Operations, operation)
			continue
		}
		if err := verifyTarget(root, target); err != nil {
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

	if free, err := FreeBytes(canonical); err == nil {
		report.FreeBytesAfter = &free
		if report.FreeBytesBefore != nil {
			delta := Delta(*report.FreeBytesBefore, free)
			report.FreeSpaceDelta = &delta
		}
	}
	report.Partial = report.Skipped > 0 || report.Failed > 0
	if report.Partial {
		report.Status = "partial"
	} else {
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

func verifyTarget(root *os.Root, target Target) error {
	if !validTargetPath(target.RelativePath) {
		return fmt.Errorf("not a wheel-cache relative path")
	}
	parts := strings.Split(target.RelativePath, "/")
	parentRel := filepath.Join(parts[0], parts[1])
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
	if uint64(parentStat.Dev) != target.ParentDevice || uint64(parentStat.Ino) != target.ParentInode {
		return fmt.Errorf("parent device or inode changed")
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

func maxInt64(value int64) int64 {
	if value < 0 {
		return 0
	}
	return value
}
