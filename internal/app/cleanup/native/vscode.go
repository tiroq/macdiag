package native

import (
	"context"
	"encoding/json"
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
	VSCodeAdapterID      = "vscode"
	VSCodeAdapterVersion = "1"
	VSCodeProduct        = "vscode"

	vscodeBundleName       = "Visual Studio Code.app"
	vscodeAppPath          = "/Applications/Visual Studio Code.app"
	VSCodeBundleIdentifier = "com.microsoft.VSCode"
	// vscodeUserDataSuffix is the only supported macOS user-data location.
	vscodeUserDataSuffix = "Library/Application Support/Code"

	VSCodeDataCacheName = "CachedData"
	VSCodeVSIXCacheName = "CachedExtensionVSIXs"
)

var (
	// vscodeCommitPattern matches the per-commit CachedData partition.
	vscodeCommitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
	// vscodeVSIXPattern mirrors upstream ExtensionKey.parse for cached VSIX
	// downloads: <publisher>.<name>-<version>[-<target platform>].
	vscodeVSIXPattern = regexp.MustCompile(`^[^.]+\..+-\d+\.\d+\.\d+(-.+)?$`)
)

func vscodeCacheRoot(home string) string {
	if home == "" {
		return ""
	}
	return filepath.Join(home, filepath.FromSlash(vscodeUserDataSuffix))
}

// vscodeReservedCacheName names preserved cache children: in-flight and
// temporary downloads, upstream signature archives, locks and trash. The VSIX
// name pattern would otherwise accept a platform-suffixed ".sigzip" archive.
func vscodeReservedCacheName(name string) bool {
	lower := strings.ToLower(name)
	return name == "" || strings.HasPrefix(name, ".") ||
		strings.HasSuffix(lower, ".sigzip") ||
		strings.HasSuffix(lower, ".tmp") ||
		strings.HasSuffix(lower, ".part") ||
		strings.HasSuffix(lower, ".lock") ||
		strings.HasSuffix(lower, ".incomplete")
}

// IsVSCodeCacheEntryPath accepts exactly
// CachedData/<40 hex>/chrome/(js|wasm)/<16 hex>_<stream> and
// CachedExtensionVSIXs/<extension key>, and rejects reserved names. Discovery,
// planning and execution all use this one predicate.
func IsVSCodeCacheEntryPath(relative string) bool {
	parts := strings.Split(relative, "/")
	if len(parts) == 2 {
		return parts[0] == VSCodeVSIXCacheName &&
			!vscodeReservedCacheName(parts[1]) &&
			vscodeVSIXPattern.MatchString(parts[1])
	}
	if len(parts) != 5 {
		return false
	}
	return parts[0] == VSCodeDataCacheName &&
		vscodeCommitPattern.MatchString(parts[1]) &&
		parts[2] == "chrome" &&
		(parts[3] == "js" || parts[3] == "wasm") &&
		!vscodeReservedCacheName(parts[4]) &&
		chromeCacheEntryPattern.MatchString(parts[4])
}

// IsVSCodeCacheDirectoryPath accepts exactly the directory prefixes of a valid
// VS Code cache entry path.
func IsVSCodeCacheDirectoryPath(relative string) bool {
	parts := strings.Split(relative, "/")
	switch parts[0] {
	case VSCodeVSIXCacheName:
		return len(parts) == 1
	case VSCodeDataCacheName:
	default:
		return false
	}
	switch len(parts) {
	case 1:
		return true
	case 2:
		return vscodeCommitPattern.MatchString(parts[1])
	case 3:
		return vscodeCommitPattern.MatchString(parts[1]) && parts[2] == "chrome"
	case 4:
		return vscodeCommitPattern.MatchString(parts[1]) && parts[2] == "chrome" &&
			(parts[3] == "js" || parts[3] == "wasm")
	default:
		return false
	}
}

// VSCodeProcess is one running Microsoft Visual Studio Code process or helper.
type VSCodeProcess struct {
	PID     int    `json:"pid"`
	Command string `json:"command"`
}

// VSCodeProcessLister lists running Microsoft Visual Studio Code processes. A
// failed list is an error so callers fail closed.
type VSCodeProcessLister func(context.Context) ([]VSCodeProcess, error)

// VSCodeOptions configures a VS Code cache scan.
type VSCodeOptions struct {
	// Home overrides the home directory. Tests use this.
	Home string
	// AppPath overrides the app bundle path used for installation evidence.
	AppPath string
	// BundleID overrides the bundle-identifier probe. Tests use this.
	BundleID func(context.Context, string) (string, error)
	// Processes overrides process detection.
	Processes VSCodeProcessLister
	// MaxEntries bounds cache entry inventory.
	MaxEntries uint64
	// Now overrides the report timestamp.
	Now func() time.Time
}

// VSCodeCache is one generated cache root and its inventory result.
type VSCodeCache struct {
	Name      string   `json:"name"`
	Path      string   `json:"path"`
	State     State    `json:"state"`
	Targets   int      `json:"targets"`
	Allocated uint64   `json:"allocated_bytes"`
	Preserved []string `json:"preserved_entries,omitempty"`
	Blockers  []string `json:"blockers,omitempty"`
}

// VSCodeReport is the read-only result of one Microsoft Visual Studio Code
// user-data scan. Targets are always generated code-cache entries or cached
// extension VSIX downloads inside the verified user-data root.
type VSCodeReport struct {
	SchemaVersion  int       `json:"schema_version"`
	GeneratedAt    time.Time `json:"generated_at"`
	AdapterID      string    `json:"adapter_id"`
	AdapterVersion string    `json:"adapter_version"`
	Product        string    `json:"product"`
	State          State     `json:"state"`

	Home         string `json:"home,omitempty"`
	AppPath      string `json:"app_path,omitempty"`
	AppInstalled bool   `json:"app_installed"`
	AppBundleID  string `json:"app_bundle_id,omitempty"`
	AppVersion   string `json:"app_version,omitempty"`

	CacheRoot      string           `json:"cache_root,omitempty"`
	CanonicalRoot  string           `json:"cache_canonical_root,omitempty"`
	CacheDevice    uint64           `json:"cache_device,omitempty"`
	CacheInode     uint64           `json:"cache_inode,omitempty"`
	UserDataRoot   string           `json:"user_data_root,omitempty"`
	DataCacheRoot  string           `json:"data_cache_root,omitempty"`
	VSIXCacheRoot  string           `json:"vsix_cache_root,omitempty"`
	Caches         []VSCodeCache    `json:"caches"`
	SupportedScope []string         `json:"supported_scope"`
	PreservedScope []string         `json:"preserved_scope"`
	Targets        []CacheTarget    `json:"targets"`
	Directories    []CacheDirectory `json:"directories,omitempty"`
	UnknownObjects []UnknownObject  `json:"unknown_objects,omitempty"`
	Blocked        []CacheBlocked   `json:"blocked_operations,omitempty"`
	ProtectedRoots []string         `json:"protected_roots,omitempty"`

	ActiveProcesses []VSCodeProcess `json:"active_processes,omitempty"`
	AppActive       bool            `json:"app_active"`
	Blockers        []string        `json:"blockers,omitempty"`
	Evidence        []Evidence      `json:"evidence,omitempty"`
}

// VSCodeAdapter inventories only Microsoft Visual Studio Code generated
// caches. It never removes, moves or rewrites anything and never signals the
// editor. Cursor, Windsurf, VSCodium and Insiders are not detected.
type VSCodeAdapter struct {
	opts VSCodeOptions
}

// NewVSCodeAdapter builds an adapter with defaults applied.
func NewVSCodeAdapter(opts VSCodeOptions) *VSCodeAdapter {
	if opts.Home == "" {
		opts.Home = homeDirectory()
	}
	if opts.AppPath == "" {
		opts.AppPath = vscodeAppPath
	}
	if opts.BundleID == nil {
		opts.BundleID = defaultVSCodeBundleID
	}
	if opts.MaxEntries == 0 {
		opts.MaxEntries = defaultMaxEntries
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &VSCodeAdapter{opts: opts}
}

func (a *VSCodeAdapter) ID() string      { return VSCodeAdapterID }
func (a *VSCodeAdapter) Version() string { return VSCodeAdapterVersion }

func vscodeSupportedScope() []string {
	return []string{
		"CachedData/<40 hex commit>/chrome/js/<16 hex>_<stream>",
		"CachedData/<40 hex commit>/chrome/wasm/<16 hex>_<stream>",
		"CachedExtensionVSIXs/<publisher>.<name>-<version>[-<platform>]",
	}
}

func vscodePreservedScope() []string {
	return []string{
		"User settings, keybindings and snippets",
		"profiles and extension profiles",
		"workspace storage and global storage",
		"installed extensions, extension configuration and credentials",
		"local history, backups and open-editor recovery state",
		"AI models, updater and ShipIt caches",
		"CachedExtensionVSIXs/.trash and in-flight dot-prefixed downloads",
		"cache index files and index-dir metadata",
		"project files",
	}
}

// Scan is read-only: it verifies installation and the user-data boundary,
// walks only the two supported generated caches and probes for running VS Code
// processes last.
func (a *VSCodeAdapter) Scan(ctx context.Context) VSCodeReport {
	report := VSCodeReport{
		SchemaVersion:  SchemaVersion,
		GeneratedAt:    a.opts.Now().UTC(),
		AdapterID:      VSCodeAdapterID,
		AdapterVersion: VSCodeAdapterVersion,
		Product:        VSCodeProduct,
		State:          StateMissing,
		Home:           a.opts.Home,
		AppPath:        a.opts.AppPath,
		SupportedScope: vscodeSupportedScope(),
		PreservedScope: vscodePreservedScope(),
		Caches:         []VSCodeCache{},
		Targets:        []CacheTarget{},
	}
	installed, name, version, bundleID, err := a.installation(ctx)
	report.AppInstalled = installed
	report.AppBundleID = bundleID
	report.AppVersion = version
	if err != nil {
		report.State = StateUnknown
		report.Blockers = append(report.Blockers, "installation cannot be verified: "+err.Error())
		return report
	}
	if !installed {
		return report
	}
	if name != "Code" || bundleID != VSCodeBundleIdentifier {
		report.State = StateUnsupported
		report.Blockers = append(report.Blockers,
			fmt.Sprintf("app is not Microsoft Visual Studio Code (name=%q bundle=%q)", name, bundleID))
		return report
	}
	report.Evidence = append(report.Evidence,
		Evidence{Key: "installation", Value: "Microsoft Visual Studio Code " + version, Source: a.opts.AppPath},
		Evidence{Key: "bundle_identifier", Value: bundleID, Source: "Contents/Info.plist"},
	)

	state, canonical, blockers := a.cacheBoundary()
	report.UserDataRoot = vscodeCacheRoot(a.opts.Home)
	report.CacheRoot = report.UserDataRoot
	report.CanonicalRoot = canonical
	report.DataCacheRoot = filepath.Join(canonical, VSCodeDataCacheName)
	report.VSIXCacheRoot = filepath.Join(canonical, VSCodeVSIXCacheName)
	report.Blockers = append(report.Blockers, blockers...)
	if state != StateDetected {
		report.State = state
		return report
	}
	report.State = StateDetected
	report.ProtectedRoots = vscodeProtectedRoots(a.opts.Home)

	rootInfo, err := os.Lstat(canonical)
	if err != nil {
		report.State = StateUnknown
		report.Blockers = append(report.Blockers, "user-data root stat failed: "+err.Error())
		return report
	}
	rootStat, ok := rootInfo.Sys().(*syscall.Stat_t)
	if !ok {
		report.State = StateUnknown
		report.Blockers = append(report.Blockers, "user-data root metadata unavailable")
		return report
	}
	report.CacheDevice = uint64(rootStat.Dev)
	report.CacheInode = uint64(rootStat.Ino)

	scan := a.scanCaches(ctx, canonical, uint64(rootStat.Dev))
	report.Caches = scan.caches
	report.Targets = scan.targets
	report.Directories = scan.directories
	report.UnknownObjects = scan.unknown
	report.Blocked = scan.blocked
	report.State = scan.state
	report.Blockers = append(report.Blockers, scan.blockers...)

	processes, err := a.listProcesses(ctx)
	if err != nil {
		report.State = StateUnknown
		report.Blockers = append(report.Blockers, "application activity cannot be disproven: "+err.Error())
		return report
	}
	report.ActiveProcesses = processes
	if len(processes) > 0 {
		report.AppActive = true
		report.Blockers = append(report.Blockers,
			fmt.Sprintf("Visual Studio Code is running (%d process(es)); quit it before planning or applying", len(processes)))
	}
	report.Evidence = append(report.Evidence,
		Evidence{Key: "user_data_root", Value: canonical, Source: "supported VS Code user-data location"},
		Evidence{Key: "caches", Value: fmt.Sprintf("%d generated cache root(s)", len(report.Caches)), Source: "user-data inventory"},
		Evidence{Key: "process_probe", Value: fmt.Sprintf("%d Visual Studio Code process(es)", len(processes)), Source: "/bin/ps"},
	)
	return report
}

// installation reads the bundle package metadata and the bundle identifier.
// A nil error with installed=false means the supported app is absent.
func (a *VSCodeAdapter) installation(ctx context.Context) (bool, string, string, string, error) {
	info, err := os.Lstat(a.opts.AppPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, "", "", "", nil
		}
		return false, "", "", "", err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return false, "", "", "", fmt.Errorf("app bundle is not a real directory")
	}
	data, err := os.ReadFile(filepath.Join(a.opts.AppPath, "Contents", "Resources", "app", "package.json"))
	if err != nil {
		return true, "", "", "", fmt.Errorf("read app package metadata: %w", err)
	}
	var manifest struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return true, "", "", "", fmt.Errorf("decode app package metadata: %w", err)
	}
	bundleID, err := a.opts.BundleID(ctx, a.opts.AppPath)
	if err != nil {
		return true, manifest.Name, manifest.Version, "", fmt.Errorf("read bundle identifier: %w", err)
	}
	return true, manifest.Name, manifest.Version, bundleID, nil
}

func defaultVSCodeBundleID(ctx context.Context, appPath string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	plist := filepath.Join(appPath, "Contents", "Info.plist")
	out, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-extract", "CFBundleIdentifier", "raw", "-o", "-", plist).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (a *VSCodeAdapter) listProcesses(ctx context.Context) ([]VSCodeProcess, error) {
	if a.opts.Processes != nil {
		return a.opts.Processes(ctx)
	}
	return DetectVSCodeProcesses(ctx)
}

// cacheBoundary verifies the user-data root is the supported real directory and
// that neither generated cache root overlaps protected user data.
func (a *VSCodeAdapter) cacheBoundary() (State, string, []string) {
	home := a.opts.Home
	root := vscodeCacheRoot(home)
	if home == "" {
		return StateUnsupported, "", []string{"home directory unresolved; protected roots cannot be verified"}
	}
	if root == "" || !filepath.IsAbs(root) {
		return StateUnsupported, "", []string{"user-data root is not absolute"}
	}
	info, err := os.Lstat(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return StateMissing, "", nil
		}
		return StateUnknown, "", []string{"user-data root stat failed: " + err.Error()}
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return StateAmbiguous, "", []string{"user-data root is a symlink; canonical boundary not trusted"}
	}
	if !info.IsDir() {
		return StateUnsupported, "", []string{"user-data root is not a directory"}
	}
	canonical, err := verifiedRoot(root)
	if err != nil {
		return StateUnsupported, "", []string{"user-data boundary rejected: " + err.Error()}
	}
	if canonical != root {
		return StateUnsupported, canonical, []string{"user-data root is not the supported VS Code location"}
	}
	protected := vscodeProtectedRoots(home)
	for _, cacheName := range []string{VSCodeDataCacheName, VSCodeVSIXCacheName} {
		cacheRoot := filepath.Join(canonical, cacheName)
		for _, item := range protected {
			path, err := resolvedProtected(item)
			if err != nil {
				return StateUnsupported, canonical, []string{"protected root unresolved: " + err.Error()}
			}
			if path == "" {
				continue
			}
			if cacheRoot == path || within(cacheRoot, path) {
				return StateUnsupported, canonical, []string{"generated cache root contains protected data: " + path}
			}
		}
	}
	return StateDetected, canonical, nil
}

// vscodeProtectedRoots lists user data that a generated-cache cleanup never
// touches. It is exported in the report so preservation is explicit.
func vscodeProtectedRoots(home string) []string {
	if home == "" {
		return nil
	}
	root := vscodeCacheRoot(home)
	return []string{
		home,
		filepath.Join(root, "User"),
		filepath.Join(root, "Backups"),
		filepath.Join(root, "Workspaces"),
		filepath.Join(root, "profiles"),
		filepath.Join(root, "Local Storage"),
		filepath.Join(root, "Session Storage"),
		filepath.Join(root, "Service Worker"),
		filepath.Join(home, ".vscode"),
	}
}

type vscodeScan struct {
	caches      []VSCodeCache
	targets     []CacheTarget
	directories []CacheDirectory
	unknown     []UnknownObject
	blocked     []CacheBlocked
	entries     uint64
	state       State
	blockers    []string
}

func (a *VSCodeAdapter) scanCaches(ctx context.Context, canonical string, device uint64) vscodeScan {
	scan := vscodeScan{
		caches: []VSCodeCache{}, targets: []CacheTarget{}, directories: []CacheDirectory{},
		unknown: []UnknownObject{}, blocked: []CacheBlocked{}, state: StateDetected,
	}
	if ctx.Err() != nil {
		scan.state = StateUnknown
		scan.blockers = append(scan.blockers, "vscode scan cancelled: "+ctx.Err().Error())
		return scan
	}
	directories := make(map[string]CacheDirectory)
	recordDir := func(rel string, stat *syscall.Stat_t) {
		directories[rel] = CacheDirectory{
			Path: filepath.Join(canonical, filepath.FromSlash(rel)), RelativePath: rel,
			Device: uint64(stat.Dev), Inode: uint64(stat.Ino),
		}
	}
	recordUnknown := func(abs, rel, kind, reason string) {
		scan.unknown = append(scan.unknown, UnknownObject{Path: abs, RelativePath: rel, Kind: kind, Reason: reason})
	}
	recordBlocked := func(abs, rel, reason string) {
		scan.blocked = append(scan.blocked, CacheBlocked{Path: abs, RelativePath: rel, Reason: reason})
	}
	markPartial := func(note string) {
		scan.state = StatePartial
		scan.blockers = append(scan.blockers, note)
	}

	dataCache := a.scanDataCache(ctx, canonical, device, &scan, recordDir, recordUnknown, recordBlocked, markPartial)
	scan.caches = append(scan.caches, dataCache)
	vsixCache := a.scanVSIXCache(ctx, canonical, device, &scan, recordDir, recordUnknown, recordBlocked, markPartial)
	scan.caches = append(scan.caches, vsixCache)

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

type vscodeRecordDir func(string, *syscall.Stat_t)
type vscodeRecordUnknown func(string, string, string, string)
type vscodeRecordBlocked func(string, string, string)
type vscodeMarkPartial func(string)

func (a *VSCodeAdapter) scanDataCache(ctx context.Context, canonical string, device uint64, scan *vscodeScan,
	recordDir vscodeRecordDir, recordUnknown vscodeRecordUnknown, recordBlocked vscodeRecordBlocked, markPartial vscodeMarkPartial) VSCodeCache {
	cache := VSCodeCache{Name: VSCodeDataCacheName, State: StateDetected}
	rootRel := VSCodeDataCacheName
	cache.Path = filepath.Join(canonical, rootRel)
	rootInfo, err := os.Lstat(cache.Path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cache.State = StateMissing
			return cache
		}
		cache.State = StateUnknown
		cache.Blockers = append(cache.Blockers, "cache root stat failed: "+err.Error())
		markPartial("CachedData stat failed")
		return cache
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		cache.State = StatePartial
		recordBlocked(cache.Path, rootRel, "cache root is not a real directory")
		recordUnknown(cache.Path, rootRel, "layout", "unexpected CachedData layout")
		markPartial("CachedData is not a real directory")
		return cache
	}
	rootStat, ok := rootInfo.Sys().(*syscall.Stat_t)
	if !ok || uint64(rootStat.Dev) != device {
		cache.State = StatePartial
		recordUnknown(cache.Path, rootRel, "device_boundary", "device boundary; not traversed")
		markPartial("CachedData is on an unexpected device")
		return cache
	}
	if storage.IsDataless(rootInfo) {
		cache.State = StatePartial
		recordUnknown(cache.Path, rootRel, "dataless", "dataless cache root not enumerated")
		markPartial("CachedData is dataless")
		return cache
	}
	recordDir(rootRel, rootStat)

	children, err := os.ReadDir(cache.Path)
	if err != nil {
		cache.State = StatePartial
		recordUnknown(cache.Path, rootRel, "unreadable", "cache root not readable")
		markPartial("CachedData not readable: " + err.Error())
		return cache
	}
	for _, child := range children {
		if ctx.Err() != nil {
			cache.State = StatePartial
			markPartial("vscode scan cancelled: " + ctx.Err().Error())
			break
		}
		scan.entries++
		if scan.entries > a.opts.MaxEntries {
			cache.State = StatePartial
			markPartial("entry budget exceeded")
			break
		}
		name := child.Name()
		abs := filepath.Join(cache.Path, name)
		rel := rootRel + "/" + name
		if err := a.scanCommit(ctx, canonical, device, scan, &cache, abs, rel, child, recordDir, recordUnknown, recordBlocked, markPartial); err != nil {
			if cache.State == StateDetected {
				cache.State = StatePartial
			}
			markPartial(err.Error())
		}
	}
	return cache
}

func (a *VSCodeAdapter) scanCommit(ctx context.Context, canonical string, device uint64, scan *vscodeScan, cache *VSCodeCache,
	abs, rel string, child os.DirEntry, recordDir vscodeRecordDir, recordUnknown vscodeRecordUnknown,
	recordBlocked vscodeRecordBlocked, markPartial vscodeMarkPartial) error {
	name := child.Name()
	info, err := child.Info()
	if err != nil {
		recordUnknown(abs, rel, "stat_failed", "entry metadata unavailable")
		return errors.New("CachedData entry stat failed: " + rel)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		recordBlocked(abs, rel, "symlink is never followed")
		recordUnknown(abs, rel, "symlink", "symlink not followed")
		return errors.New("CachedData entry is a symlink: " + rel)
	}
	if !info.IsDir() {
		recordUnknown(abs, rel, "file", "unexpected non-directory in CachedData preserved")
		return nil
	}
	if !vscodeCommitPattern.MatchString(name) {
		recordUnknown(abs, rel, "layout", "unexpected CachedData directory preserved")
		return nil
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(stat.Dev) != device {
		recordUnknown(abs, rel, "device_boundary", "device boundary; not traversed")
		return errors.New("commit cache is on an unexpected device: " + rel)
	}
	if storage.IsDataless(info) {
		recordUnknown(abs, rel, "dataless", "dataless commit cache not enumerated")
		return errors.New("dataless commit cache: " + rel)
	}
	recordDir(rel, stat)

	chromeRel := rel + "/chrome"
	chromeAbs := filepath.Join(canonical, filepath.FromSlash(chromeRel))
	chromeInfo, err := os.Lstat(chromeAbs)
	if err != nil {
		recordUnknown(chromeAbs, chromeRel, "layout", "commit cache has no chrome directory")
		return errors.New("missing chrome cache directory: " + chromeRel)
	}
	if chromeInfo.Mode()&os.ModeSymlink != 0 || !chromeInfo.IsDir() {
		recordBlocked(chromeAbs, chromeRel, "cache directory is not a real directory")
		recordUnknown(chromeAbs, chromeRel, "layout", "unexpected chrome cache layout")
		return errors.New("chrome cache directory is not a real directory: " + chromeRel)
	}
	chromeStat, ok := chromeInfo.Sys().(*syscall.Stat_t)
	if !ok || uint64(chromeStat.Dev) != device {
		recordUnknown(chromeAbs, chromeRel, "device_boundary", "device boundary; not traversed")
		return errors.New("chrome cache directory is on an unexpected device: " + chromeRel)
	}
	recordDir(chromeRel, chromeStat)

	leaves, err := os.ReadDir(chromeAbs)
	if err != nil {
		recordUnknown(chromeAbs, chromeRel, "unreadable", "cache directory not readable")
		return errors.New("chrome cache directory not readable: " + chromeRel)
	}
	var failure error
	for _, leaf := range leaves {
		if ctx.Err() != nil {
			return errors.New("vscode scan cancelled: " + ctx.Err().Error())
		}
		scan.entries++
		if scan.entries > a.opts.MaxEntries {
			return errors.New("entry budget exceeded")
		}
		leafName := leaf.Name()
		if leafName != "js" && leafName != "wasm" {
			recordUnknown(filepath.Join(chromeAbs, leafName), chromeRel+"/"+leafName, "layout", "unexpected chrome cache entry preserved")
			continue
		}
		if err := a.scanLeaf(ctx, canonical, device, scan, cache, chromeRel+"/"+leafName, leaf, recordDir, recordUnknown, recordBlocked, markPartial); err != nil {
			failure = err
		}
	}
	return failure
}

func (a *VSCodeAdapter) scanLeaf(ctx context.Context, canonical string, device uint64, scan *vscodeScan, cache *VSCodeCache,
	rel string, entry os.DirEntry, recordDir vscodeRecordDir, recordUnknown vscodeRecordUnknown,
	recordBlocked vscodeRecordBlocked, markPartial vscodeMarkPartial) error {
	abs := filepath.Join(canonical, filepath.FromSlash(rel))
	info, err := entry.Info()
	if err != nil {
		recordUnknown(abs, rel, "stat_failed", "leaf metadata unavailable")
		return errors.New("cache leaf stat failed: " + rel)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		recordBlocked(abs, rel, "cache leaf is not a real directory")
		recordUnknown(abs, rel, "layout", "unexpected cache leaf layout")
		return errors.New("cache leaf is not a real directory: " + rel)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(stat.Dev) != device {
		recordUnknown(abs, rel, "device_boundary", "device boundary; not traversed")
		return errors.New("cache leaf is on an unexpected device: " + rel)
	}
	if storage.IsDataless(info) {
		recordUnknown(abs, rel, "dataless", "dataless cache leaf not enumerated")
		return errors.New("dataless cache leaf: " + rel)
	}
	recordDir(rel, stat)

	entries, err := os.ReadDir(abs)
	if err != nil {
		recordUnknown(abs, rel, "unreadable", "cache leaf not readable")
		return errors.New("cache leaf not readable: " + rel)
	}
	var failure error
	for _, child := range entries {
		if ctx.Err() != nil {
			return errors.New("vscode scan cancelled: " + ctx.Err().Error())
		}
		scan.entries++
		if scan.entries > a.opts.MaxEntries {
			return errors.New("entry budget exceeded")
		}
		if err := a.classifyDataEntry(canonical, stat, scan, cache, rel, child, recordUnknown, recordBlocked, markPartial); err != nil {
			failure = err
		}
	}
	return failure
}

// classifyDataEntry records one entry of a generated code-cache directory.
// Only a regular, single-link, name-conforming entry file becomes a target.
func (a *VSCodeAdapter) classifyDataEntry(canonical string, leafStat *syscall.Stat_t, scan *vscodeScan, cache *VSCodeCache,
	leafRel string, entry os.DirEntry, recordUnknown vscodeRecordUnknown, recordBlocked vscodeRecordBlocked, markPartial vscodeMarkPartial) error {
	name := entry.Name()
	abs := filepath.Join(canonical, filepath.FromSlash(leafRel), name)
	rel := leafRel + "/" + name
	info, err := entry.Info()
	if err != nil {
		recordUnknown(abs, rel, "stat_failed", "entry metadata unavailable")
		return errors.New("cache entry stat failed: " + rel)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		recordBlocked(abs, rel, "symlink is never followed or removed")
		recordUnknown(abs, rel, "symlink", "symlink not followed")
		return nil
	}
	if info.IsDir() {
		recordUnknown(abs, rel, "directory", "cache index directory preserved; not traversed")
		return nil
	}
	if !info.Mode().IsRegular() {
		recordBlocked(abs, rel, "not a regular cache entry file")
		recordUnknown(abs, rel, "not_regular", "only regular cache entry files are removal candidates")
		return nil
	}
	if !IsVSCodeCacheEntryPath(rel) {
		recordUnknown(abs, rel, "metadata", "cache index or metadata file preserved")
		return nil
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("cache entry metadata unavailable: " + rel)
	}
	if uint64(stat.Nlink) > 1 {
		recordBlocked(abs, rel, "multiply-linked file; alias ownership unresolved")
		return nil
	}
	if storage.IsDataless(info) {
		recordBlocked(abs, rel, "dataless placeholder; content not local")
		recordUnknown(abs, rel, "dataless", "dataless file not classified as removable")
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
	cache.Targets++
	cache.Allocated += allocated
	return nil
}

func (a *VSCodeAdapter) scanVSIXCache(ctx context.Context, canonical string, device uint64, scan *vscodeScan,
	recordDir vscodeRecordDir, recordUnknown vscodeRecordUnknown, recordBlocked vscodeRecordBlocked, markPartial vscodeMarkPartial) VSCodeCache {
	cache := VSCodeCache{Name: VSCodeVSIXCacheName, State: StateDetected}
	rootRel := VSCodeVSIXCacheName
	cache.Path = filepath.Join(canonical, rootRel)
	rootInfo, err := os.Lstat(cache.Path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cache.State = StateMissing
			return cache
		}
		cache.State = StateUnknown
		cache.Blockers = append(cache.Blockers, "cache root stat failed: "+err.Error())
		markPartial("CachedExtensionVSIXs stat failed")
		return cache
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		cache.State = StatePartial
		recordBlocked(cache.Path, rootRel, "cache root is not a real directory")
		recordUnknown(cache.Path, rootRel, "layout", "unexpected CachedExtensionVSIXs layout")
		markPartial("CachedExtensionVSIXs is not a real directory")
		return cache
	}
	rootStat, ok := rootInfo.Sys().(*syscall.Stat_t)
	if !ok || uint64(rootStat.Dev) != device {
		cache.State = StatePartial
		recordUnknown(cache.Path, rootRel, "device_boundary", "device boundary; not traversed")
		markPartial("CachedExtensionVSIXs is on an unexpected device")
		return cache
	}
	if storage.IsDataless(rootInfo) {
		cache.State = StatePartial
		recordUnknown(cache.Path, rootRel, "dataless", "dataless cache root not enumerated")
		markPartial("CachedExtensionVSIXs is dataless")
		return cache
	}
	recordDir(rootRel, rootStat)

	children, err := os.ReadDir(cache.Path)
	if err != nil {
		cache.State = StatePartial
		recordUnknown(cache.Path, rootRel, "unreadable", "cache root not readable")
		markPartial("CachedExtensionVSIXs not readable: " + err.Error())
		return cache
	}
	for _, child := range children {
		if ctx.Err() != nil {
			cache.State = StatePartial
			markPartial("vscode scan cancelled: " + ctx.Err().Error())
			break
		}
		scan.entries++
		if scan.entries > a.opts.MaxEntries {
			cache.State = StatePartial
			markPartial("entry budget exceeded")
			break
		}
		name := child.Name()
		abs := filepath.Join(cache.Path, name)
		rel := rootRel + "/" + name
		if name == ".trash" {
			cache.Preserved = append(cache.Preserved, name)
			recordUnknown(abs, rel, "trash", "upstream VSIX download trash preserved")
			continue
		}
		info, err := child.Info()
		if err != nil {
			recordUnknown(abs, rel, "stat_failed", "entry metadata unavailable")
			cache.State = StatePartial
			markPartial("CachedExtensionVSIXs entry stat failed: " + rel)
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			recordBlocked(abs, rel, "symlink is never followed or removed")
			recordUnknown(abs, rel, "symlink", "symlink not followed")
			cache.State = StatePartial
			markPartial("CachedExtensionVSIXs entry is a symlink: " + rel)
			continue
		}
		if info.IsDir() {
			cache.Preserved = append(cache.Preserved, name)
			recordUnknown(abs, rel, "directory", "unexpected directory preserved; not traversed")
			continue
		}
		if strings.HasPrefix(name, ".") {
			cache.Preserved = append(cache.Preserved, name)
			recordUnknown(abs, rel, "in_flight", "in-flight temporary download preserved")
			continue
		}
		if !info.Mode().IsRegular() {
			recordBlocked(abs, rel, "not a regular cached VSIX file")
			recordUnknown(abs, rel, "not_regular", "only regular cached VSIX files are removal candidates")
			continue
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			cache.State = StatePartial
			markPartial("CachedExtensionVSIXs entry metadata unavailable: " + rel)
			continue
		}
		if uint64(stat.Nlink) > 1 {
			recordBlocked(abs, rel, "multiply-linked file; alias ownership unresolved")
			continue
		}
		if storage.IsDataless(info) {
			recordBlocked(abs, rel, "dataless placeholder; content not local")
			recordUnknown(abs, rel, "dataless", "dataless file not classified as removable")
			continue
		}
		if strings.HasSuffix(name, ".sigzip") {
			recordUnknown(abs, rel, "metadata", "cached signature archive preserved")
			continue
		}
		if !IsVSCodeCacheEntryPath(rel) {
			recordUnknown(abs, rel, "metadata", "not an eligible cached-extension VSIX name")
			continue
		}
		allocated, ok := allocatedBytes(stat.Blocks)
		if !ok {
			cache.State = StatePartial
			markPartial("invalid allocated block count: " + rel)
			continue
		}
		scan.targets = append(scan.targets, CacheTarget{
			Path:            abs,
			RelativePath:    rel,
			Device:          uint64(stat.Dev),
			Inode:           uint64(stat.Ino),
			ParentDevice:    uint64(rootStat.Dev),
			ParentInode:     uint64(rootStat.Ino),
			LinkCount:       uint64(stat.Nlink),
			Size:            uint64(maxInt64(info.Size())),
			Allocated:       allocated,
			ModTimeUnixNano: info.ModTime().UnixNano(),
			FileType:        fileType(info.Mode()),
		})
		cache.Targets++
		cache.Allocated += allocated
	}
	return cache
}

// DetectVSCodeProcesses lists running Microsoft Visual Studio Code processes
// and helpers. A failed probe returns an error so callers fail closed instead
// of assuming inactivity.
func DetectVSCodeProcesses(ctx context.Context) ([]VSCodeProcess, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/bin/ps", "-axo", "pid=,args=").Output()
	if err != nil {
		return nil, fmt.Errorf("Visual Studio Code process probe failed: %w", err)
	}
	return parseVSCodeProcesses(string(out), os.Getpid()), nil
}

func parseVSCodeProcesses(output string, self int) []VSCodeProcess {
	var processes []VSCodeProcess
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
		if !isVSCodeCommand(command) {
			continue
		}
		if len(command) > 160 {
			command = command[:160] + "..."
		}
		processes = append(processes, VSCodeProcess{PID: pid, Command: command})
	}
	return processes
}

// isVSCodeCommand matches the stable Microsoft bundle and a renamed copy of
// the same executable, while explicitly excluding known editor variants.
func isVSCodeCommand(command string) bool {
	if strings.Contains(command, "/"+vscodeBundleName+"/") {
		return true
	}
	for _, variant := range []string{
		"Visual Studio Code - Insiders.app", "VSCodium.app", "Cursor.app", "Windsurf.app",
	} {
		if strings.Contains(command, variant) {
			return false
		}
	}
	return strings.Contains(command, "/Contents/MacOS/Code") ||
		strings.Contains(command, "/Contents/Frameworks/Code Helper")
}

// DetectVSCodeActivity reports whether any Microsoft Visual Studio Code
// process is running.
func DetectVSCodeActivity(ctx context.Context) (bool, error) {
	processes, err := DetectVSCodeProcesses(ctx)
	if err != nil {
		return false, err
	}
	return len(processes) > 0, nil
}

// VerifiedVSCodeCacheRoot returns the verified VS Code user-data root without
// walking caches. The executor uses it to prove a plan root is still supported.
func VerifiedVSCodeCacheRoot(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	adapter := NewVSCodeAdapter(VSCodeOptions{})
	installed, name, _, bundleID, err := adapter.installation(ctx)
	if err != nil {
		return "", fmt.Errorf("vscode installation not verified: %w", err)
	}
	if !installed || name != "Code" || bundleID != VSCodeBundleIdentifier {
		return "", fmt.Errorf("vscode installation is no longer Microsoft Visual Studio Code")
	}
	state, canonical, blockers := adapter.cacheBoundary()
	if state != StateDetected {
		return "", fmt.Errorf("vscode user-data boundary not verified: %s %s", state, strings.Join(blockers, "; "))
	}
	return canonical, nil
}
