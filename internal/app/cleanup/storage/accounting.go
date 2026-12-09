// Package storage provides metadata-only storage accounting and cleanup discovery.
// It never opens file contents or executes cleanup commands.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type State string

const (
	Complete State = "complete"
	Partial  State = "partial"
	Missing  State = "missing"
	Unknown  State = "unknown"
	Skipped  State = "skipped"
)

type Risk string

const (
	ConditionalSafe Risk = "conditional_safe"
	Review          Risk = "review"
	Manual          Risk = "manual"
	Protected       Risk = "protected"
	DiagnosticOnly  Risk = "diagnostic_only"
)

type Footprint struct {
	State                  State    `json:"state"`
	LogicalBytes           uint64   `json:"logical_bytes"`
	AllocatedBytes         uint64   `json:"allocated_bytes"`
	UniqueFiles            uint64   `json:"unique_files"`
	HardlinkAliases        uint64   `json:"hardlink_aliases"`
	MultiplyLinkedFiles    uint64   `json:"multiply_linked_files"`
	DatalessFiles          uint64   `json:"dataless_files"`
	ReducedAllocationFiles uint64   `json:"reduced_allocation_files"`
	SkippedSymlinks        uint64   `json:"skipped_symlinks"`
	SkippedMounts          uint64   `json:"skipped_mounts"`
	SkippedDatalessDirs    uint64   `json:"skipped_dataless_dirs"`
	Errors                 uint64   `json:"error_count"`
	Notes                  []string `json:"notes,omitempty"`
}

type ReclaimState string

const (
	ReclaimEstimated ReclaimState = "estimated"
	ReclaimUnknown   ReclaimState = "unknown"
	ReclaimExcluded  ReclaimState = "excluded"
)

type Estimate struct {
	State    ReclaimState `json:"state"`
	MinBytes *uint64      `json:"min_bytes,omitempty"`
	MaxBytes *uint64      `json:"max_bytes,omitempty"`
	Basis    string       `json:"basis"`
}

const bytesPerBlock uint64 = 512

// IsDataless reports whether an entry is a dataless placeholder. It never
// reads content; the platform flag comes from the build-tagged helper.
func IsDataless(info fs.FileInfo) bool { return dataless(info) }

// canAddBytes reports whether a+b fits in uint64. Callers must not wrap.
func canAddBytes(a, b uint64) bool {
	return a <= ^uint64(0)-b
}

// allocatedBytes converts a Darwin st_blocks count without wrapping.
func allocatedBytes(blocks int64) (uint64, bool) {
	if blocks < 0 {
		return 0, false
	}
	b := uint64(blocks)
	if b > ^uint64(0)/bytesPerBlock {
		return 0, false
	}
	return b * bytesPerBlock, true
}

type inodeKey struct {
	device uint64
	inode  uint64
}

// checkedRoot refuses symlinks in any component, including the root itself.
// The scan is not a security boundary for deletion: directory replacement can
// race a metadata walk. No mutation is authorized by this result.
func checkedRoot(path string) (os.FileInfo, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("root must be absolute")
	}
	path = filepath.Clean(path)
	var parts []string
	for p := path; ; p = filepath.Dir(p) {
		parts = append(parts, p)
		if p == filepath.Dir(p) {
			break
		}
	}
	var info os.FileInfo
	for i := len(parts) - 1; i >= 0; i-- {
		v, err := os.Lstat(parts[i])
		if err != nil {
			return nil, err
		}
		if v.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("symlink in root ancestry")
		}
		if i > 0 {
			if dataless(v) {
				return nil, fmt.Errorf("dataless directory in root ancestry")
			}
			if !v.IsDir() {
				return nil, fmt.Errorf("non-directory in root ancestry")
			}
		}
		info = v
	}
	return info, nil
}

// Scan measures regular-file logical size and st_blocks*512, not exclusive
// physical extents. Hard links are counted once within this scan. It does not
// aggregate different candidate scans, because those may overlap or share data.
func Scan(ctx context.Context, root string, maxEntries uint64) Footprint {
	f := Footprint{State: Complete}
	info, err := checkedRoot(root)
	if err != nil {
		f.State = Unknown
		if errors.Is(err, fs.ErrNotExist) {
			f.State = Missing
		} else {
			f.Errors = 1
			f.Notes = []string{err.Error()}
		}
		return f
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		f.State = Unknown
		f.Notes = []string{"stat metadata unavailable"}
		return f
	}
	device := uint64(st.Dev)
	seen := make(map[inodeKey]struct{})
	var entries uint64
	mark := func(note string) {
		f.State = Partial
		if len(f.Notes) < 8 {
			f.Notes = append(f.Notes, note)
		}
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries++
		if maxEntries > 0 && entries > maxEntries {
			return fmt.Errorf("entry budget exceeded")
		}
		if walkErr != nil {
			f.Errors++
			mark(walkErr.Error())
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			f.Errors++
			mark(err.Error())
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			f.SkippedSymlinks++
			return nil
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			f.Errors++
			mark("stat metadata unavailable")
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if uint64(st.Dev) != device {
			f.SkippedMounts++
			mark("mount boundary skipped")
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if dataless(info) {
				f.SkippedDatalessDirs++
				mark("dataless directory not enumerated")
				return fs.SkipDir
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		key := inodeKey{uint64(st.Dev), uint64(st.Ino)}
		if st.Nlink > 1 {
			if _, exists := seen[key]; exists {
				f.HardlinkAliases++
				return nil
			}
			seen[key] = struct{}{}
			f.MultiplyLinkedFiles++
		}
		if info.Size() < 0 || st.Blocks < 0 {
			f.Errors++
			mark("invalid negative stat size")
			return nil
		}
		logical := uint64(info.Size())
		allocated, ok := allocatedBytes(st.Blocks)
		if !ok {
			f.Errors++
			mark("allocated byte count overflow")
			return nil
		}
		if !canAddBytes(f.LogicalBytes, logical) || !canAddBytes(f.AllocatedBytes, allocated) {
			f.Errors++
			mark("cumulative byte accounting overflow")
			return fs.SkipAll
		}
		f.UniqueFiles++
		f.LogicalBytes += logical
		f.AllocatedBytes += allocated
		if dataless(info) {
			f.DatalessFiles++
		} else if allocated < logical {
			// Compression, holes and clone-related allocation are not
			// distinguishable from this ratio alone.
			f.ReducedAllocationFiles++
		}
		return nil
	})
	if err != nil {
		f.Errors++
		mark(err.Error())
	}
	return f
}

// estimate keeps policy exclusion, absence of data and conditional estimates
// distinct. It never reports an excluded candidate as a zero-byte reclaim.
func estimate(r Risk, f Footprint) Estimate {
	if r == Protected || r == DiagnosticOnly {
		return Estimate{State: ReclaimExcluded, Basis: "excluded by policy; no reclaim estimate applies"}
	}
	if r != ConditionalSafe {
		return Estimate{State: ReclaimUnknown, Basis: "risk class requires native verification; no reclaim estimate"}
	}
	if f.State != Complete || f.DatalessFiles != 0 || f.SkippedSymlinks != 0 || f.MultiplyLinkedFiles != 0 {
		return Estimate{State: ReclaimUnknown, Basis: "candidate footprint incomplete or shared; no reclaim estimate"}
	}
	zero := uint64(0)
	max := f.AllocatedBytes
	return Estimate{State: ReclaimEstimated, MinBytes: &zero, MaxBytes: &max, Basis: "conditional upper estimate only; preconditions, shared extents and actual free-space delta unverified"}
}

// ScanWithBudget bounds individual rule walks. An incomplete result is retained.
func ScanWithBudget(ctx context.Context, root string) Footprint {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return Scan(ctx, root, 100000)
}
