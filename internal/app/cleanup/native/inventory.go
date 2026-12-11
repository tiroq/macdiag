package native

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/tiroq/macdiag/internal/app/cleanup/storage"
)

const bytesPerBlock uint64 = 512

// brewDownloadPattern is Homebrew's download cache naming shape:
// "<name>--<version><extension>", including cask "<sha>--<token>--<version>".
// It is classification evidence only, never proof of content or safe removal.
var brewDownloadPattern = regexp.MustCompile(`^[^/]+--.+\.(?:tar\.gz|tar\.xz|tar\.bz2|tbz|zip|dmg|pkg)$`)

// homebrewCacheArtifactPattern is the executor-eligible shape: a completed
// content-addressed download directly under downloads/. Homebrew names these
// <url sha256>--<safe basename> (download_strategy.rb in the installed source).
var homebrewCacheArtifactPattern = regexp.MustCompile(`^downloads/[0-9a-f]{64}--[^/]+\.(?:tar\.gz|tar\.xz|tar\.bz2|tbz|zip|dmg|pkg)$`)

func isHomebrewDownloadArtifact(name string) bool {
	return brewDownloadPattern.MatchString(name)
}

// IsHomebrewCacheArtifactPath accepts exactly one completed downloaded cache
// artifact. Discovery, planning and execution share it.
func IsHomebrewCacheArtifactPath(relative string) bool {
	return homebrewCacheArtifactPattern.MatchString(relative)
}

// IsHomebrewDownloadsDirectoryPath accepts the one directory that holds
// downloaded artifacts.
func IsHomebrewDownloadsDirectoryPath(relative string) bool {
	return relative == "downloads"
}

type entryKind string

const (
	kindArtifact   entryKind = "regular_artifact"
	kindIncomplete entryKind = "incomplete_download"
	kindLock       entryKind = "lock"
	kindSymlink    entryKind = "symlink"
	kindUnknown    entryKind = "unknown"
)

type cacheEntry struct {
	AbsPath         string
	RelPath         string
	Kind            entryKind
	FileType        string
	Device          uint64
	Inode           uint64
	ParentDevice    uint64
	ParentInode     uint64
	LinkCount       uint64
	Size            uint64
	Allocated       uint64
	ModTimeUnixNano int64
	LinkTarget      string
	LinkEscapes     bool
}

type inodeKey struct {
	device uint64
	inode  uint64
}

type cacheScan struct {
	Root               string
	RootDevice         uint64
	RootInode          uint64
	State              State
	Entries            []cacheEntry
	UnknownObjects     []UnknownObject
	Notes              []string
	Errors             uint64
	ActiveTransactions bool
	HardlinkAliases    uint64
}

// scanCache walks root without following symlinks. It never crosses a device
// boundary. Symlinks are recorded but their targets are never traversed, so a
// link to an outside directory cannot pull outside content into inventory.
// Dataless directories are skipped before enumeration; dataless files are
// classified unknown because their content is not local.
//
// This walk is metadata-only and read-only, but it is not a security boundary:
// a directory can be replaced between lstat and ReadDir, an entry can be
// renamed after inventory, and a mount can appear below the root. Any future
// executor must revalidate canonical path, device and inode immediately before
// mutation instead of trusting these observations.
//
// seen is shared by every cache scan in one report so a hard link reachable
// from two installations' cache roots is accounted once.
func scanCache(ctx context.Context, root string, maxEntries uint64, seen map[inodeKey]struct{}) cacheScan {
	scan := cacheScan{Root: root, State: StateDetected}
	rootInfo, err := os.Lstat(root)
	if err != nil {
		scan.State = StateUnknown
		scan.Notes = append(scan.Notes, "cache root stat failed: "+err.Error())
		return scan
	}
	rootStat, ok := rootInfo.Sys().(*syscall.Stat_t)
	if !ok {
		scan.State = StateUnknown
		scan.Notes = append(scan.Notes, "cache root metadata unavailable")
		return scan
	}
	device := uint64(rootStat.Dev)
	scan.RootDevice = device
	scan.RootInode = uint64(rootStat.Ino)
	var entries uint64

	markPartial := func(note string) {
		scan.State = StatePartial
		if len(scan.Notes) < 16 {
			scan.Notes = append(scan.Notes, note)
		}
	}
	recordUnknown := func(abs, rel string, kind entryKind, reason string) {
		scan.UnknownObjects = append(scan.UnknownObjects, UnknownObject{
			Path: abs, RelativePath: rel, Kind: string(kind), Reason: reason,
		})
	}

	var walk func(dir string, dirDevice, dirInode uint64) bool
	walk = func(dir string, dirDevice, dirInode uint64) bool {
		if ctx.Err() != nil {
			markPartial("inventory cancelled: " + ctx.Err().Error())
			return false
		}
		children, err := os.ReadDir(dir)
		if err != nil {
			scan.Errors++
			rel, _ := filepath.Rel(root, dir)
			recordUnknown(dir, rel, kindUnknown, "directory not readable: "+err.Error())
			markPartial("directory read failed: " + rel)
			return true
		}
		for _, child := range children {
			if ctx.Err() != nil {
				markPartial("inventory cancelled: " + ctx.Err().Error())
				return false
			}
			entries++
			if maxEntries > 0 && entries > maxEntries {
				markPartial("entry budget exceeded")
				return false
			}
			abs := filepath.Join(dir, child.Name())
			rel, relErr := filepath.Rel(root, abs)
			if relErr != nil {
				rel = child.Name()
			}
			info, err := child.Info()
			if err != nil {
				scan.Errors++
				recordUnknown(abs, rel, kindUnknown, "lstat failed: "+err.Error())
				markPartial("entry stat failed: " + rel)
				continue
			}
			stat, ok := info.Sys().(*syscall.Stat_t)
			if !ok {
				scan.Errors++
				recordUnknown(abs, rel, kindUnknown, "stat metadata unavailable")
				markPartial("entry metadata unavailable: " + rel)
				continue
			}
			mode := info.Mode()
			dataless := storage.IsDataless(info)
			if mode&os.ModeSymlink != 0 {
				entry := cacheEntry{
					AbsPath: abs, RelPath: rel, Kind: kindSymlink, FileType: "symlink",
					Device: uint64(stat.Dev), Inode: uint64(stat.Ino),
					ParentDevice: dirDevice, ParentInode: dirInode,
					LinkCount: uint64(stat.Nlink), Size: uint64(maxInt64(info.Size())),
					ModTimeUnixNano: info.ModTime().UnixNano(),
				}
				if allocated, ok := allocatedBytes(stat.Blocks); ok {
					entry.Allocated = allocated
				} else {
					scan.Errors++
					markPartial("invalid allocated block count: " + rel)
				}
				if target, err := os.Readlink(abs); err == nil {
					entry.LinkTarget = target
					entry.LinkEscapes = symlinkEscapes(root, abs, target)
				} else {
					markPartial("symlink read failed: " + rel)
				}
				scan.Entries = append(scan.Entries, entry)
				reason := "symlink not followed; target inside cache is unverified"
				if entry.LinkEscapes {
					reason = "symlink not followed; target escapes the canonical cache root"
				}
				recordUnknown(abs, rel, kindSymlink, reason)
				continue
			}
			if uint64(stat.Dev) != device {
				recordUnknown(abs, rel, kindUnknown, "device boundary; not traversed")
				markPartial("mount boundary skipped: " + rel)
				continue
			}
			if mode.IsDir() {
				if dataless {
					recordUnknown(abs, rel, kindUnknown, "dataless directory not enumerated")
					markPartial("dataless directory skipped: " + rel)
					continue
				}
				if !walk(abs, uint64(stat.Dev), uint64(stat.Ino)) {
					return false
				}
				continue
			}
			entry := cacheEntry{
				AbsPath: abs, RelPath: rel, Device: uint64(stat.Dev), Inode: uint64(stat.Ino),
				ParentDevice: dirDevice, ParentInode: dirInode,
				LinkCount: uint64(stat.Nlink), Size: uint64(maxInt64(info.Size())),
				ModTimeUnixNano: info.ModTime().UnixNano(),
				FileType:        fileType(mode),
			}
			if allocated, ok := allocatedBytes(stat.Blocks); ok {
				entry.Allocated = allocated
			} else {
				scan.Errors++
				markPartial("invalid allocated block count: " + rel)
			}
			switch {
			case dataless:
				entry.Kind = kindUnknown
			case mode.IsRegular() && strings.HasSuffix(child.Name(), ".lock"):
				entry.Kind = kindLock
				// Most cache lock files are persistent coordination files, not
				// proof of a running transaction. Only an incomplete download
				// lock is evidence that a transfer may still be active.
				if strings.Contains(child.Name(), ".incomplete") {
					scan.ActiveTransactions = true
				}
			case mode.IsRegular() && strings.HasSuffix(child.Name(), ".incomplete"):
				entry.Kind = kindIncomplete
				scan.ActiveTransactions = true
			case mode.IsRegular() && isHomebrewDownloadArtifact(child.Name()):
				entry.Kind = kindArtifact
			default:
				entry.Kind = kindUnknown
			}
			if entry.LinkCount > 1 && entry.Kind == kindArtifact {
				key := inodeKey{entry.Device, entry.Inode}
				if _, exists := seen[key]; exists {
					scan.HardlinkAliases++
					entry.Allocated = 0
				} else {
					seen[key] = struct{}{}
				}
			}
			scan.Entries = append(scan.Entries, entry)
			switch entry.Kind {
			case kindUnknown:
				if dataless {
					recordUnknown(abs, rel, kindUnknown, "dataless object not classified")
				} else if mode.IsRegular() {
					recordUnknown(abs, rel, kindUnknown, "regular file without Homebrew download naming evidence")
				} else {
					recordUnknown(abs, rel, kindUnknown, "unsupported file type: "+entry.FileType)
				}
			}
		}
		return true
	}

	walk(root, device, uint64(rootStat.Ino))
	return scan
}

// symlinkEscapes compares the lexical target against root. It intentionally
// stops there: resolving a chain could follow a link outside the cache.
func symlinkEscapes(root, linkPath, target string) bool {
	cleanRoot := filepath.Clean(root)
	resolved := filepath.Clean(target)
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Clean(filepath.Join(filepath.Dir(linkPath), target))
	}
	return !within(cleanRoot, resolved)
}

// within reports whether path is root or inside root. It requires absolute
// paths and treats "/" as containing every absolute path; a lexical prefix
// check would otherwise report "/" as containing nothing.
func within(root, path string) bool {
	if root == "" || path == "" {
		return false
	}
	root = filepath.Clean(root)
	path = filepath.Clean(path)
	if !filepath.IsAbs(root) || !filepath.IsAbs(path) {
		return false
	}
	if root == string(filepath.Separator) {
		return true
	}
	return path == root || strings.HasPrefix(path, root+string(filepath.Separator))
}

func allocatedBytes(blocks int64) (uint64, bool) {
	if blocks < 0 {
		return 0, false
	}
	value := uint64(blocks)
	if value > ^uint64(0)/bytesPerBlock {
		return 0, false
	}
	return value * bytesPerBlock, true
}

func maxInt64(value int64) int64 {
	if value < 0 {
		return 0
	}
	return value
}

func fileType(mode fs.FileMode) string {
	switch {
	case mode.IsRegular():
		return "regular"
	case mode.IsDir():
		return "directory"
	case mode&os.ModeNamedPipe != 0:
		return "fifo"
	case mode&os.ModeSocket != 0:
		return "socket"
	case mode&os.ModeDevice != 0:
		return "device"
	default:
		return fmt.Sprintf("mode_%s", mode.Type())
	}
}
