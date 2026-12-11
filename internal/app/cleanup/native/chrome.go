package native

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/tiroq/macdiag/internal/app/cleanup/storage"
)

const (
	ChromeAdapterID      = "chrome"
	ChromeAdapterVersion = "1"
	ChromeProduct        = "chrome"

	chromeBundleName = "Google Chrome.app"
	chromeAppPath    = "/Applications/Google Chrome.app"
	// chromeCacheRootSuffix is the only supported cache root on macOS.
	chromeCacheRootSuffix = "Library/Caches/Google/Chrome"
)

// chromeCacheEntryPattern is Chromium SimpleCache entry naming: a 16-hex key
// plus a numeric stream suffix or the sparse-data suffix. Anything else in a
// cache directory is metadata or unexpected and is never a removal target.
var chromeCacheEntryPattern = regexp.MustCompile(`^[0-9a-f]{16}_(?:[0-9]{1,2}|s)$`)

// chromeExecutablePattern matches the Chrome binary inside its bundle, so a
// renamed bundle is still detected while "Google Chrome Canary" is not.
var chromeExecutablePattern = regexp.MustCompile(`(?:^|/)Contents/MacOS/Google Chrome(?: -|$)`)

// chromeCacheLeaves are the generated cache directories inventoried below each
// profile. Everything else under the cache root, including GPUCache, Storage,
// image_cache and No_Vary_Search, is reported as preserved.
var chromeCacheLeaves = []struct {
	Parent string
	Leaf   string
}{
	{Parent: "Cache", Leaf: "Cache_Data"},
	{Parent: "Code Cache", Leaf: "js"},
	{Parent: "Code Cache", Leaf: "wasm"},
}

func validChromeProfileName(name string) bool {
	return name != "" && name != "." && name != ".." &&
		!strings.HasPrefix(name, ".") && !strings.ContainsRune(name, '/')
}

// IsChromeCacheEntryPath accepts exactly
// <profile>/Cache/Cache_Data/<16 hex>_<stream> and
// <profile>/Code Cache/(js|wasm)/<16 hex>_<stream>.
func IsChromeCacheEntryPath(relative string) bool {
	parts := strings.Split(relative, "/")
	if len(parts) != 4 || !validChromeProfileName(parts[0]) || !chromeCacheEntryPattern.MatchString(parts[3]) {
		return false
	}
	switch {
	case parts[1] == "Cache":
		return parts[2] == "Cache_Data"
	case parts[1] == "Code Cache":
		return parts[2] == "js" || parts[2] == "wasm"
	}
	return false
}

// IsChromeCacheDirectoryPath accepts the profile and cache-directory prefixes
// of a valid cache entry path.
func IsChromeCacheDirectoryPath(relative string) bool {
	parts := strings.Split(relative, "/")
	if len(parts) == 0 || len(parts) > 3 || !validChromeProfileName(parts[0]) {
		return false
	}
	switch len(parts) {
	case 1:
		return true
	case 2:
		return parts[1] == "Cache" || parts[1] == "Code Cache"
	default:
		if parts[1] == "Cache" {
			return parts[2] == "Cache_Data"
		}
		return parts[1] == "Code Cache" && (parts[2] == "js" || parts[2] == "wasm")
	}
}

// ChromeProcess is one running Google Chrome process or helper.
type ChromeProcess struct {
	PID     int    `json:"pid"`
	Command string `json:"command"`
}

// ChromeProcessLister lists running Google Chrome processes. A failed list is
// an error so callers fail closed.
type ChromeProcessLister func(context.Context) ([]ChromeProcess, error)

// ChromeOptions configures a Chrome cache scan.
type ChromeOptions struct {
	// Home overrides the home directory. Tests use this.
	Home string
	// AppPath overrides the app bundle path used for installation evidence.
	AppPath string
	// Processes overrides process detection.
	Processes ChromeProcessLister
	// MaxEntries bounds cache entry inventory.
	MaxEntries uint64
	// Now overrides the report timestamp.
	Now func() time.Time
}

// ChromeProfile is one detected browser profile below the cache root.
type ChromeProfile struct {
	Name             string   `json:"name"`
	Path             string   `json:"path"`
	State            State    `json:"state"`
	CacheDirectories []string `json:"cache_directories"`
	PreservedEntries []string `json:"preserved_entries,omitempty"`
	Targets          int      `json:"targets"`
	Allocated        uint64   `json:"allocated_bytes"`
	Blockers         []string `json:"blockers,omitempty"`
}

// ChromeReport is the read-only result of one Chrome cache scan. Targets are
// always generated cache entries inside the verified cache root.
type ChromeReport struct {
	SchemaVersion  int             `json:"schema_version"`
	GeneratedAt    time.Time       `json:"generated_at"`
	AdapterID      string          `json:"adapter_id"`
	AdapterVersion string          `json:"adapter_version"`
	Product        string          `json:"product"`
	State          State           `json:"state"`
	Home           string          `json:"home,omitempty"`
	AppPath        string          `json:"app_path,omitempty"`
	AppInstalled   bool            `json:"app_installed"`
	CacheRoot      string          `json:"cache_root,omitempty"`
	CanonicalRoot  string          `json:"cache_canonical_root,omitempty"`
	CacheDevice    uint64          `json:"cache_device,omitempty"`
	CacheInode     uint64          `json:"cache_inode,omitempty"`
	Profiles       []ChromeProfile `json:"profiles"`

	SupportedScope []string `json:"supported_scope"`
	PreservedScope []string `json:"preserved_scope"`

	Targets        []CacheTarget    `json:"targets"`
	Directories    []CacheDirectory `json:"directories,omitempty"`
	UnknownObjects []UnknownObject  `json:"unknown_objects,omitempty"`
	Blocked        []CacheBlocked   `json:"blocked_operations,omitempty"`
	ProtectedRoots []string         `json:"protected_roots,omitempty"`

	ActiveProcesses []ChromeProcess `json:"active_processes,omitempty"`
	BrowserActive   bool            `json:"browser_active"`
	Blockers        []string        `json:"blockers,omitempty"`
	Evidence        []Evidence      `json:"evidence,omitempty"`
}

// ChromeAdapter inventories only generated Chrome cache directories. It never
// removes, moves or rewrites anything and never signals Chrome.
type ChromeAdapter struct {
	opts ChromeOptions
}

// NewChromeAdapter builds an adapter with defaults applied.
func NewChromeAdapter(opts ChromeOptions) *ChromeAdapter {
	if opts.Home == "" {
		opts.Home = homeDirectory()
	}
	if opts.AppPath == "" {
		opts.AppPath = chromeAppPath
	}
	if opts.MaxEntries == 0 {
		opts.MaxEntries = defaultMaxEntries
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &ChromeAdapter{opts: opts}
}

func (a *ChromeAdapter) ID() string      { return ChromeAdapterID }
func (a *ChromeAdapter) Version() string { return ChromeAdapterVersion }

func chromeSupportedScope() []string {
	scope := make([]string, 0, len(chromeCacheLeaves)+1)
	for _, leaf := range chromeCacheLeaves {
		scope = append(scope, "<profile>/"+leaf.Parent+"/"+leaf.Leaf+" (<16 hex>_<stream> entry files)")
	}
	scope = append(scope, "16-hex key with stream suffix 0..2 or sparse suffix s only")
	return scope
}

func chromePreservedScope() []string {
	return []string{
		"cookies, passwords, history, bookmarks and autofill",
		"IndexedDB, Local Storage, Session Storage and Service Workers",
		"extensions, browser profiles and configuration",
		"AI models (OptGuideOnDeviceModel, optimization_guide_model_store)",
		"GPUCache, GPUPersistentCache, GraphiteDawnCache and other Application Support data",
		"Storage, image_cache, No_Vary_Search and cache index/metadata files",
	}
}

// Scan is read-only: it verifies the cache boundary, walks only generated
// cache leaves and probes for running Chrome processes last.
func (a *ChromeAdapter) Scan(ctx context.Context) ChromeReport {
	report := ChromeReport{
		SchemaVersion:  SchemaVersion,
		GeneratedAt:    a.opts.Now().UTC(),
		AdapterID:      ChromeAdapterID,
		AdapterVersion: ChromeAdapterVersion,
		Product:        ChromeProduct,
		State:          StateMissing,
		Home:           a.opts.Home,
		AppPath:        a.opts.AppPath,
		SupportedScope: chromeSupportedScope(),
		PreservedScope: chromePreservedScope(),
		Profiles:       []ChromeProfile{},
		Targets:        []CacheTarget{},
	}
	if info, err := os.Lstat(a.opts.AppPath); err == nil && info.IsDir() {
		report.AppInstalled = true
	}
	report.Evidence = append(report.Evidence, Evidence{
		Key: "installation", Value: fmt.Sprintf("app bundle present=%t", report.AppInstalled),
		Source: a.opts.AppPath,
	})

	state, canonical, blockers := a.cacheBoundary()
	report.CacheRoot = chromeCacheRoot(a.opts.Home)
	report.CanonicalRoot = canonical
	report.Blockers = append(report.Blockers, blockers...)
	if state != StateDetected {
		report.State = state
		return report
	}
	report.State = StateDetected
	report.ProtectedRoots = chromeProtectedRoots(a.opts.Home)

	rootInfo, err := os.Lstat(canonical)
	if err != nil {
		report.State = StateUnknown
		report.Blockers = append(report.Blockers, "cache root stat failed: "+err.Error())
		return report
	}
	rootStat, ok := rootInfo.Sys().(*syscall.Stat_t)
	if !ok {
		report.State = StateUnknown
		report.Blockers = append(report.Blockers, "cache root metadata unavailable")
		return report
	}
	report.CacheDevice = uint64(rootStat.Dev)
	report.CacheInode = uint64(rootStat.Ino)

	scan := a.scanProfiles(ctx, canonical, uint64(rootStat.Dev))
	report.Profiles = scan.profiles
	report.Targets = scan.targets
	report.Directories = scan.directories
	report.Blocked = scan.blocked
	report.UnknownObjects = scan.unknown
	report.State = scan.state
	report.Blockers = append(report.Blockers, scan.blockers...)

	processes, err := a.listProcesses(ctx)
	if err != nil {
		report.State = StateUnknown
		report.Blockers = append(report.Blockers, "browser activity cannot be disproven: "+err.Error())
		return report
	}
	report.ActiveProcesses = processes
	if len(processes) > 0 {
		report.BrowserActive = true
		report.Blockers = append(report.Blockers,
			fmt.Sprintf("Google Chrome is running (%d process(es)); quit it before planning or applying", len(processes)))
	}
	report.Evidence = append(report.Evidence,
		Evidence{Key: "cache_root", Value: canonical, Source: "supported Chrome cache location"},
		Evidence{Key: "profiles", Value: fmt.Sprintf("%d profile(s) with generated cache directories", len(report.Profiles)), Source: "cache root inventory"},
		Evidence{Key: "process_probe", Value: fmt.Sprintf("%d Google Chrome process(es)", len(processes)), Source: "/bin/ps"},
	)
	return report
}

func (a *ChromeAdapter) listProcesses(ctx context.Context) ([]ChromeProcess, error) {
	if a.opts.Processes != nil {
		return a.opts.Processes(ctx)
	}
	return DetectChromeProcesses(ctx)
}

func chromeCacheRoot(home string) string {
	if home == "" {
		return ""
	}
	return filepath.Join(home, filepath.FromSlash(chromeCacheRootSuffix))
}

// cacheBoundary verifies that the cache root is a real directory at the
// supported location, whose canonical path does not overlap protected data.
func (a *ChromeAdapter) cacheBoundary() (State, string, []string) {
	home := a.opts.Home
	root := chromeCacheRoot(home)
	if home == "" {
		return StateUnsupported, "", []string{"home directory unresolved; protected roots cannot be verified"}
	}
	if root == "" || !filepath.IsAbs(root) {
		return StateUnsupported, "", []string{"cache root is not absolute"}
	}
	if filepath.Clean(root) == string(filepath.Separator) {
		return StateUnsupported, "", []string{"cache root is the filesystem root"}
	}
	info, err := os.Lstat(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return StateMissing, "", nil
		}
		return StateUnknown, "", []string{"cache root stat failed: " + err.Error()}
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return StateAmbiguous, "", []string{"cache root is a symlink; canonical boundary not trusted"}
	}
	if !info.IsDir() {
		return StateUnsupported, "", []string{"cache root is not a directory"}
	}
	canonical, err := verifiedRoot(root)
	if err != nil {
		return StateUnsupported, "", []string{"cache boundary rejected: " + err.Error()}
	}
	if canonical != chromeCacheRoot(home) {
		return StateUnsupported, canonical, []string{"cache root is not the supported Google Chrome cache location"}
	}
	for _, item := range chromeProtectedRoots(home) {
		path, err := resolvedProtected(item)
		if err != nil {
			return StateUnsupported, canonical, []string{"protected root unresolved: " + err.Error()}
		}
		if path == "" {
			continue
		}
		if canonical == path {
			return StateUnsupported, canonical, []string{"cache root equals protected data: " + path}
		}
		if within(canonical, path) {
			return StateUnsupported, canonical, []string{"cache root contains protected data: " + path}
		}
	}
	return StateDetected, canonical, nil
}

// chromeProtectedRoots lists the user data Chrome never lets a cache cleanup
// touch. Only sensitive entries are rejected when they contain the cache root.
func chromeProtectedRoots(home string) []string {
	if home == "" {
		return nil
	}
	return []string{
		home,
		filepath.Join(home, "Library", "Application Support", "Google", "Chrome"),
		filepath.Join(home, "Library", "Keychains"),
	}
}

type chromeScan struct {
	profiles    []ChromeProfile
	targets     []CacheTarget
	directories []CacheDirectory
	unknown     []UnknownObject
	blocked     []CacheBlocked
	entries     uint64
	state       State
	blockers    []string
}

// scanProfiles walks only generated cache leaves of each profile directory,
// one level deep, without following symlinks or crossing device boundaries.
func (a *ChromeAdapter) scanProfiles(ctx context.Context, canonical string, device uint64) chromeScan {
	scan := chromeScan{
		profiles: []ChromeProfile{}, targets: []CacheTarget{}, directories: []CacheDirectory{},
		unknown: []UnknownObject{}, blocked: []CacheBlocked{}, state: StateDetected,
	}
	if ctx.Err() != nil {
		scan.state = StateUnknown
		scan.blockers = append(scan.blockers, "chrome scan cancelled: "+ctx.Err().Error())
		return scan
	}
	children, err := os.ReadDir(canonical)
	if err != nil {
		scan.state = StateUnknown
		scan.blockers = append(scan.blockers, "cache root not readable: "+err.Error())
		return scan
	}
	markPartial := func(note string) {
		scan.state = StatePartial
		scan.blockers = append(scan.blockers, note)
	}
	recordUnknown := func(abs, rel, kind, reason string) {
		scan.unknown = append(scan.unknown, UnknownObject{Path: abs, RelativePath: rel, Kind: kind, Reason: reason})
	}
	directories := make(map[string]CacheDirectory)
	recordDir := func(rel string, stat *syscall.Stat_t) {
		directories[rel] = CacheDirectory{Path: filepath.Join(canonical, filepath.FromSlash(rel)), RelativePath: rel, Device: uint64(stat.Dev), Inode: uint64(stat.Ino)}
	}

	for _, child := range children {
		if ctx.Err() != nil {
			markPartial("chrome scan cancelled: " + ctx.Err().Error())
			break
		}
		name := child.Name()
		abs := filepath.Join(canonical, name)
		info, err := child.Info()
		if err != nil {
			markPartial("profile entry stat failed: " + name)
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			scan.blocked = append(scan.blocked, CacheBlocked{Path: abs, RelativePath: name, Reason: "profile directory is a symlink; not followed"})
			recordUnknown(abs, name, "symlink", "symlink not followed")
			markPartial("profile entry is a symlink: " + name)
			continue
		}
		if !info.IsDir() {
			recordUnknown(abs, name, "file", "non-profile file preserved")
			continue
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			markPartial("profile metadata unavailable: " + name)
			continue
		}
		if uint64(stat.Dev) != device {
			recordUnknown(abs, name, "device_boundary", "device boundary; not traversed")
			markPartial("profile on an unexpected device: " + name)
			continue
		}
		if storage.IsDataless(info) {
			recordUnknown(abs, name, "dataless", "dataless profile directory not enumerated")
			markPartial("dataless profile directory: " + name)
			continue
		}
		if !validChromeProfileName(name) {
			recordUnknown(abs, name, "layout", "profile name is not a supported cache profile")
			continue
		}
		profile := ChromeProfile{Name: name, Path: abs, State: StateDetected, CacheDirectories: []string{}}
		recordDir(name, stat)
		profile.PreservedEntries = preservedProfileEntries(abs)

		for _, leaf := range chromeCacheLeaves {
			parentRel := name + "/" + leaf.Parent
			parentInfo, err := os.Lstat(filepath.Join(canonical, filepath.FromSlash(parentRel)))
			if err != nil {
				if !errors.Is(err, os.ErrNotExist) {
					markPartial("cache directory stat failed: " + parentRel)
				}
				continue
			}
			if parentInfo.Mode()&os.ModeSymlink != 0 || !parentInfo.IsDir() {
				scan.blocked = append(scan.blocked, CacheBlocked{RelativePath: parentRel, Reason: "cache directory is not a real directory"})
				recordUnknown(filepath.Join(canonical, filepath.FromSlash(parentRel)), parentRel, "layout", "unexpected cache directory layout")
				markPartial("cache directory is not a real directory: " + parentRel)
				continue
			}
			parentStat, ok := parentInfo.Sys().(*syscall.Stat_t)
			if !ok || uint64(parentStat.Dev) != device {
				recordUnknown(filepath.Join(canonical, filepath.FromSlash(parentRel)), parentRel, "device_boundary", "device boundary; not traversed")
				markPartial("cache directory on an unexpected device: " + parentRel)
				continue
			}
			recordDir(parentRel, parentStat)

			leafRel := parentRel + "/" + leaf.Leaf
			leafAbs := filepath.Join(canonical, filepath.FromSlash(leafRel))
			leafInfo, err := os.Lstat(leafAbs)
			if err != nil {
				if !errors.Is(err, os.ErrNotExist) {
					markPartial("cache leaf stat failed: " + leafRel)
				}
				continue
			}
			if leafInfo.Mode()&os.ModeSymlink != 0 || !leafInfo.IsDir() {
				scan.blocked = append(scan.blocked, CacheBlocked{RelativePath: leafRel, Reason: "cache leaf is not a real directory"})
				recordUnknown(leafAbs, leafRel, "layout", "unexpected cache leaf layout")
				markPartial("cache leaf is not a real directory: " + leafRel)
				continue
			}
			leafStat, ok := leafInfo.Sys().(*syscall.Stat_t)
			if !ok || uint64(leafStat.Dev) != device {
				recordUnknown(leafAbs, leafRel, "device_boundary", "device boundary; not traversed")
				markPartial("cache leaf on an unexpected device: " + leafRel)
				continue
			}
			recordDir(leafRel, leafStat)
			profile.CacheDirectories = append(profile.CacheDirectories, leafRel)

			entries, err := os.ReadDir(leafAbs)
			if err != nil {
				markPartial("cache leaf not readable: " + leafRel)
				continue
			}
			for _, entry := range entries {
				if ctx.Err() != nil {
					markPartial("chrome scan cancelled: " + ctx.Err().Error())
					break
				}
				scan.entries++
				if scan.entries > a.opts.MaxEntries {
					markPartial("entry budget exceeded")
					break
				}
				if err := a.classifyEntry(&scan, &profile, canonical, leafRel, leafStat, entry); err != nil {
					markPartial(err.Error())
				}
			}
		}
		if len(profile.CacheDirectories) > 0 {
			scan.profiles = append(scan.profiles, profile)
			continue
		}
		// A profile without generated cache leaves is not a cache profile, but
		// its other entries stay explicitly preserved.
		recordUnknown(abs, name, "no_generated_cache", "profile carries no supported generated cache directory")
	}

	used := make(map[string]struct{}, len(directories))
	for _, target := range scan.targets {
		for _, ancestor := range PathAncestors(target.RelativePath) {
			used[ancestor] = struct{}{}
		}
	}
	scan.directories = make([]CacheDirectory, 0, len(used))
	for rel, dir := range directories {
		if _, ok := used[rel]; ok {
			scan.directories = append(scan.directories, dir)
		}
	}
	sort.Slice(scan.directories, func(i, j int) bool { return scan.directories[i].RelativePath < scan.directories[j].RelativePath })
	return scan
}

// classifyEntry records one entry of a generated cache directory. Only a
// regular, single-link, name-conforming entry file becomes a target.
func (a *ChromeAdapter) classifyEntry(scan *chromeScan, profile *ChromeProfile, canonical, leafRel string, leafStat *syscall.Stat_t, entry os.DirEntry) error {
	name := entry.Name()
	abs := filepath.Join(canonical, filepath.FromSlash(leafRel), name)
	rel := leafRel + "/" + name
	info, err := entry.Info()
	if err != nil {
		scan.unknown = append(scan.unknown, UnknownObject{Path: abs, RelativePath: rel, Kind: "stat_failed", Reason: "entry metadata unavailable"})
		return errors.New("cache entry stat failed: " + rel)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		scan.blocked = append(scan.blocked, CacheBlocked{Path: abs, RelativePath: rel, Reason: "symlink is never followed or removed"})
		scan.unknown = append(scan.unknown, UnknownObject{Path: abs, RelativePath: rel, Kind: "symlink", Reason: "symlink not followed"})
		return nil
	}
	if info.IsDir() {
		scan.unknown = append(scan.unknown, UnknownObject{Path: abs, RelativePath: rel, Kind: "directory", Reason: "cache metadata directory preserved; not traversed"})
		return nil
	}
	if !info.Mode().IsRegular() {
		scan.blocked = append(scan.blocked, CacheBlocked{Path: abs, RelativePath: rel, Reason: "not a regular cache entry file"})
		scan.unknown = append(scan.unknown, UnknownObject{Path: abs, RelativePath: rel, Kind: "not_regular", Reason: "only regular cache entry files are removal candidates"})
		return nil
	}
	if !IsChromeCacheEntryPath(rel) {
		scan.unknown = append(scan.unknown, UnknownObject{Path: abs, RelativePath: rel, Kind: "metadata", Reason: "cache index or metadata file preserved"})
		return nil
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("cache entry metadata unavailable: " + rel)
	}
	if uint64(stat.Nlink) > 1 {
		scan.blocked = append(scan.blocked, CacheBlocked{Path: abs, RelativePath: rel, Reason: "multiply-linked file; alias ownership unresolved"})
		return nil
	}
	if storage.IsDataless(info) {
		scan.blocked = append(scan.blocked, CacheBlocked{Path: abs, RelativePath: rel, Reason: "dataless placeholder; content not local"})
		scan.unknown = append(scan.unknown, UnknownObject{Path: abs, RelativePath: rel, Kind: "dataless", Reason: "dataless file not classified as removable"})
		return nil
	}
	allocated, ok := allocatedBytes(stat.Blocks)
	if !ok {
		return errors.New("invalid allocated block count: " + rel)
	}
	scan.targets = append(scan.targets, CacheTarget{
		Path:            abs,
		RelativePath:    rel,
		Device:          uint64(stat.Dev),
		Inode:           uint64(stat.Ino),
		ParentDevice:    uint64(leafStat.Dev),
		ParentInode:     uint64(leafStat.Ino),
		LinkCount:       uint64(stat.Nlink),
		Size:            uint64(maxInt64(info.Size())),
		Allocated:       allocated,
		ModTimeUnixNano: info.ModTime().UnixNano(),
		FileType:        fileType(info.Mode()),
	})
	profile.Targets++
	profile.Allocated += allocated
	return nil
}

// preservedProfileEntries lists profile cache-root children that are never
// inventoried, so their preservation is explicit rather than implicit.
func preservedProfileEntries(profilePath string) []string {
	entries, err := os.ReadDir(profilePath)
	if err != nil {
		return nil
	}
	var preserved []string
	for _, entry := range entries {
		name := entry.Name()
		if name == "Cache" || name == "Code Cache" || strings.HasPrefix(name, ".") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			preserved = append(preserved, name+" (symlink)")
			continue
		}
		if info.IsDir() {
			preserved = append(preserved, name)
		}
	}
	return preserved
}

// DetectChromeProcesses lists running Google Chrome processes and helpers. A
// failed probe returns an error so callers fail closed instead of assuming
// inactivity. macOS truncates ps comm to 16 characters, so identity comes from
// the full args column.
func DetectChromeProcesses(ctx context.Context) ([]ChromeProcess, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/bin/ps", "-axo", "pid=,args=").Output()
	if err != nil {
		return nil, fmt.Errorf("Google Chrome process probe failed: %w", err)
	}
	return parseChromeProcesses(string(out), os.Getpid()), nil
}

func parseChromeProcesses(output string, self int) []ChromeProcess {
	var processes []ChromeProcess
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid == self {
			continue
		}
		command := strings.Join(fields[1:], " ")
		if !isChromeCommand(command) {
			continue
		}
		if len(command) > 160 {
			command = command[:160] + "..."
		}
		processes = append(processes, ChromeProcess{PID: pid, Command: command})
	}
	return processes
}

// isChromeCommand matches the main browser and every helper: helpers live in
// the bundle framework, so their path contains the bundle name. The bundle
// executable name also matches a renamed bundle. A process merely mentioning
// the browser never matches.
func isChromeCommand(command string) bool {
	return strings.Contains(command, "/"+chromeBundleName+"/") ||
		chromeExecutablePattern.MatchString(command)
}

// DetectChromeActivity reports whether any Google Chrome process is running.
func DetectChromeActivity(ctx context.Context) (bool, error) {
	processes, err := DetectChromeProcesses(ctx)
	if err != nil {
		return false, err
	}
	return len(processes) > 0, nil
}

// VerifiedChromeCacheRoot returns the verified Chrome cache root without
// walking the cache. The executor uses it to prove a plan root is still the
// supported cache root.
func VerifiedChromeCacheRoot(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	state, canonical, blockers := NewChromeAdapter(ChromeOptions{}).cacheBoundary()
	if state != StateDetected {
		return "", fmt.Errorf("chrome cache boundary not verified: %s %s", state, strings.Join(blockers, "; "))
	}
	return canonical, nil
}
