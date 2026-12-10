package native

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/tiroq/macdiag/internal/app/cleanup/storage"
)

const (
	PipAdapterID      = "pip"
	PipAdapterVersion = "2"
	PipProduct        = "pip"

	// wheelMaxDirDepth is the deepest pip hash chain below wheels. pip nests
	// sha224 keys as <h[:2]>/<h[2:4]>/<h[4:6]>/<h[6:]>; older pips used fewer
	// levels, so 1..wheelMaxDirDepth is accepted.
	wheelMaxDirDepth = 4
)

var pipVersionPattern = regexp.MustCompile(`^pip\s+(\S+)\s+from\s+(.+?)\s+\(python\s+([^)]*)\)`)

// wheelHashDirPattern is one hex component of a pip cache hash chain.
var wheelHashDirPattern = regexp.MustCompile(`^[0-9a-f]{2,}$`)

// IsWheelRelativePath accepts wheels/<hex>{1,4}/<name>.whl with no dot
// components. A regex over [^/]+ would still admit "wheels/../x.whl".
func IsWheelRelativePath(relative string) bool {
	parts := strings.Split(relative, "/")
	if len(parts) < 3 || len(parts) > wheelMaxDirDepth+2 || parts[0] != "wheels" {
		return false
	}
	for _, dir := range parts[1 : len(parts)-1] {
		if !wheelHashDirPattern.MatchString(dir) {
			return false
		}
	}
	name := parts[len(parts)-1]
	return len(name) > len(".whl") && strings.HasSuffix(name, ".whl")
}

// IsWheelDirectoryPath accepts wheels or wheels/<hex>{1,4}.
func IsWheelDirectoryPath(relative string) bool {
	parts := strings.Split(relative, "/")
	if len(parts) < 1 || len(parts) > wheelMaxDirDepth+1 || parts[0] != "wheels" {
		return false
	}
	for _, dir := range parts[1:] {
		if !wheelHashDirPattern.MatchString(dir) {
			return false
		}
	}
	return true
}

// PathAncestors lists every cache directory containing relative, from the
// first component down to the immediate parent. Callers validate the path
// shape first.
func PathAncestors(relative string) []string {
	parts := strings.Split(relative, "/")
	if len(parts) < 2 {
		return nil
	}
	dirs := make([]string, 0, len(parts)-1)
	for index := 1; index < len(parts); index++ {
		dirs = append(dirs, strings.Join(parts[:index], "/"))
	}
	return dirs
}

var pipCommandEnvironment = []string{
	"PIP_DISABLE_PIP_VERSION_CHECK=1",
	"PIP_NO_INPUT=1",
}

// PipOptions configures a pip cache scan.
type PipOptions struct {
	// Interpreters overrides interpreter discovery with explicit absolute
	// candidates. Tests use this; production resolves python3/python on PATH.
	Interpreters []string
	// Command overrides inspection command execution.
	Command CommandFunc
	// CommandTimeout bounds each inspection command.
	CommandTimeout time.Duration
	// MaxEntries bounds wheel inventory.
	MaxEntries uint64
	// Now overrides the report timestamp.
	Now func() time.Time
}

// PipInterpreter is one Python interpreter and the pip cache it reports.
type PipInterpreter struct {
	Invocation         string   `json:"invocation"`
	Executable         string   `json:"executable"`
	PipVersion         string   `json:"pip_version"`
	PythonVersion      string   `json:"python_version"`
	Prefix             string   `json:"prefix"`
	BasePrefix         string   `json:"base_prefix"`
	SitePackages       string   `json:"site_packages"`
	CacheRoot          string   `json:"cache_root"`
	CacheCanonicalRoot string   `json:"cache_canonical_root"`
	State              State    `json:"state"`
	Blockers           []string `json:"blockers,omitempty"`
}

// CacheTarget is one verified cache file identity observed during inventory.
type CacheTarget struct {
	Path            string `json:"path"`
	RelativePath    string `json:"relative_path"`
	Device          uint64 `json:"device"`
	Inode           uint64 `json:"inode"`
	ParentDevice    uint64 `json:"parent_device"`
	ParentInode     uint64 `json:"parent_inode"`
	LinkCount       uint64 `json:"link_count"`
	Size            uint64 `json:"size"`
	Allocated       uint64 `json:"allocated_bytes"`
	ModTimeUnixNano int64  `json:"mtime_unix_nano"`
	FileType        string `json:"file_type"`
}

// CacheDirectory is one verified directory in a cache-path chain. Plans record
// them so the executor can detect replaced ancestors.
type CacheDirectory struct {
	Path         string `json:"path"`
	RelativePath string `json:"relative_path"`
	Device       uint64 `json:"device"`
	Inode        uint64 `json:"inode"`
}

// CacheBlocked is a cache object inventory refused to make removable.
type CacheBlocked struct {
	Path         string `json:"path"`
	RelativePath string `json:"relative_path"`
	Reason       string `json:"reason"`
}

// PipReport is the read-only result of one pip scan. Targets are always inside
// the configured cache root's wheels directory.
type PipReport struct {
	SchemaVersion      int              `json:"schema_version"`
	GeneratedAt        time.Time        `json:"generated_at"`
	AdapterID          string           `json:"adapter_id"`
	AdapterVersion     string           `json:"adapter_version"`
	Product            string           `json:"product"`
	State              State            `json:"state"`
	Interpreters       []PipInterpreter `json:"interpreters"`
	CacheRoot          string           `json:"cache_root,omitempty"`
	CacheCanonicalRoot string           `json:"cache_canonical_root,omitempty"`
	CacheDevice        uint64           `json:"cache_device,omitempty"`
	CacheInode         uint64           `json:"cache_inode,omitempty"`
	WheelRoot          string           `json:"wheel_root,omitempty"`
	HTTPCacheRoot      string           `json:"http_cache_root,omitempty"`
	Targets            []CacheTarget    `json:"targets"`
	Directories        []CacheDirectory `json:"directories,omitempty"`
	UnknownObjects     []UnknownObject  `json:"unknown_objects,omitempty"`
	Blocked            []CacheBlocked   `json:"blocked_operations,omitempty"`
	ProtectedRoots     []string         `json:"protected_roots,omitempty"`
	ActiveTransactions bool             `json:"active_transactions"`
	Blockers           []string         `json:"blockers,omitempty"`
	Evidence           []Evidence       `json:"evidence,omitempty"`
}

// PipAdapter detects Python interpreters and inventories only the configured
// pip wheel cache. It never removes, moves or rewrites anything.
type PipAdapter struct {
	opts PipOptions
}

// NewPipAdapter builds an adapter with defaults applied.
func NewPipAdapter(opts PipOptions) *PipAdapter {
	if len(opts.Interpreters) == 0 {
		opts.Interpreters = discoverInterpreters()
	}
	if opts.CommandTimeout <= 0 {
		opts.CommandTimeout = defaultCommandTimeout
	}
	if opts.MaxEntries == 0 {
		opts.MaxEntries = defaultMaxEntries
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &PipAdapter{opts: opts}
}

func (a *PipAdapter) ID() string      { return PipAdapterID }
func (a *PipAdapter) Version() string { return PipAdapterVersion }

func discoverInterpreters() []string {
	var found []string
	for _, name := range []string{"python3", "python"} {
		if path, err := exec.LookPath(name); err == nil {
			found = append(found, path)
		}
	}
	return found
}

// Scan is read-only: detection executes interpreter and pip inspection
// commands, then a metadata walk of <cache>/wheels only.
func (a *PipAdapter) Scan(ctx context.Context) PipReport {
	report := PipReport{
		SchemaVersion:  SchemaVersion,
		GeneratedAt:    a.opts.Now().UTC(),
		AdapterID:      PipAdapterID,
		AdapterVersion: PipAdapterVersion,
		Product:        PipProduct,
		State:          StateMissing,
		Interpreters:   []PipInterpreter{},
		Targets:        []CacheTarget{},
		Evidence: []Evidence{
			{Key: "command_environment", Value: strings.Join(pipCommandEnvironment, " "), Source: "adapter policy"},
			{Key: "inventory_scope", Value: "<pip cache dir>/wheels only; http cache never inventoried", Source: "adapter policy"},
		},
	}

	seen := make(map[string]struct{})
	pipFound := false
	for _, candidate := range a.opts.Interpreters {
		if ctx.Err() != nil {
			report.State = StateUnknown
			report.Blockers = append(report.Blockers, "pip detection cancelled: "+ctx.Err().Error())
			return report
		}
		interpreter, ok, hasPip := a.inspect(ctx, candidate)
		if !ok {
			continue
		}
		if _, duplicate := seen[interpreter.Executable]; duplicate {
			continue
		}
		seen[interpreter.Executable] = struct{}{}
		report.Interpreters = append(report.Interpreters, interpreter)
		if hasPip {
			pipFound = true
		}
	}
	if !pipFound {
		report.Evidence = append(report.Evidence, Evidence{Key: "detection", Value: "no pip module found in discovered interpreters", Source: "python -m pip"})
		return report
	}

	roots := make(map[string][]int)
	for index, interpreter := range report.Interpreters {
		if interpreter.State == StateUnknown {
			report.Blockers = append(report.Blockers, "interpreter inspection failed: "+interpreter.Executable)
			continue
		}
		if interpreter.CacheCanonicalRoot == "" {
			continue
		}
		roots[interpreter.CacheCanonicalRoot] = append(roots[interpreter.CacheCanonicalRoot], index)
	}
	if len(roots) == 0 {
		report.State = StateUnknown
		report.Blockers = append(report.Blockers, "pip is installed but no configured cache root could be verified")
		return report
	}
	if len(roots) > 1 {
		report.State = StateAmbiguous
		for root := range roots {
			report.Blockers = append(report.Blockers, "multiple pip cache roots: "+root)
		}
		return report
	}
	for root, owners := range roots {
		report.CacheCanonicalRoot = root
		report.CacheRoot = report.Interpreters[owners[0]].CacheRoot
	}

	home := homeDirectory()
	state, blockers := a.cacheBoundary(report.CacheCanonicalRoot, report.Interpreters, home)
	report.Blockers = append(report.Blockers, blockers...)
	if state != StateDetected {
		report.State = state
		return report
	}
	for _, item := range pipProtectedRoots(report.Interpreters, home) {
		if filepath.IsAbs(item.path) {
			report.ProtectedRoots = appendIfMissing(report.ProtectedRoots, item.path)
		}
	}
	rootInfo, err := os.Lstat(report.CacheCanonicalRoot)
	if err != nil {
		report.State = StateUnknown
		report.Blockers = append(report.Blockers, "cache root stat failed: "+err.Error())
		return report
	}
	if stat, ok := rootInfo.Sys().(*syscall.Stat_t); ok {
		report.CacheDevice = uint64(stat.Dev)
		report.CacheInode = uint64(stat.Ino)
	}
	report.WheelRoot = filepath.Join(report.CacheCanonicalRoot, "wheels")
	httpRoot := filepath.Join(report.CacheCanonicalRoot, "http-v2")
	if info, err := os.Lstat(httpRoot); err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
		report.HTTPCacheRoot = httpRoot
	}

	nativePaths, nativeEvidence, nativeErr := a.nativeWheelInventory(ctx, report.Interpreters, report.WheelRoot, report.CacheCanonicalRoot)
	report.Evidence = append(report.Evidence, nativeEvidence...)
	if nativeErr != nil {
		report.State = StateUnknown
		report.Blockers = append(report.Blockers, "native wheel inventory unavailable: "+nativeErr.Error())
		return report
	}

	scan := a.scanWheels(ctx, report.WheelRoot, report.CacheDevice, nativePaths)
	report.Targets = scan.targets
	report.Directories = scan.directories
	report.Blocked = scan.blocked
	report.UnknownObjects = scan.unknown
	report.ActiveTransactions = scan.active
	report.State = scan.state
	report.Blockers = append(report.Blockers, scan.blockers...)
	if report.State == StateDetected && len(report.Targets) == 0 {
		report.Evidence = append(report.Evidence, Evidence{
			Key: "eligible_targets", Value: "none",
			Source: "verified wheel inventory contains no removable wheel",
		})
	}

	report.Evidence = append(report.Evidence,
		Evidence{Key: "cache_root", Value: report.CacheCanonicalRoot, Source: "pip cache dir"},
		Evidence{Key: "wheel_root", Value: report.WheelRoot, Source: "pip cache layout"},
	)
	if report.HTTPCacheRoot != "" {
		report.Evidence = append(report.Evidence, Evidence{Key: "http_cache", Value: report.HTTPCacheRoot + " preserved; not inventoried", Source: "pip cache layout"})
	}
	return report
}

func (a *PipAdapter) inspect(ctx context.Context, candidate string) (PipInterpreter, bool, bool) {
	interpreter := PipInterpreter{Invocation: candidate, State: StateUnknown}
	if _, err := os.Lstat(candidate); err != nil {
		return interpreter, false, false
	}
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		interpreter.Blockers = append(interpreter.Blockers, "resolve interpreter: "+err.Error())
		return interpreter, true, false
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		interpreter.Blockers = append(interpreter.Blockers, "interpreter is not a runnable regular file")
		return interpreter, true, false
	}
	interpreter.Executable = resolved

	const probe = `import sys,sysconfig;print(sys.executable);print(sys.version.split()[0]);print(sys.prefix);print(sys.base_prefix);print(sysconfig.get_paths().get("purelib",""))`
	out, err := a.command(ctx, resolved, "-c", probe)
	if err != nil {
		interpreter.Blockers = append(interpreter.Blockers, "python probe: "+err.Error())
		return interpreter, true, false
	}
	lines := strings.Split(out, "\n")
	if len(lines) < 5 {
		interpreter.Blockers = append(interpreter.Blockers, "python probe returned incomplete output")
		return interpreter, true, false
	}
	interpreter.PythonVersion = strings.TrimSpace(lines[1])
	interpreter.Prefix = strings.TrimSpace(lines[2])
	interpreter.BasePrefix = strings.TrimSpace(lines[3])
	interpreter.SitePackages = strings.TrimSpace(lines[4])
	if !filepath.IsAbs(interpreter.Prefix) || !filepath.IsAbs(interpreter.BasePrefix) ||
		(interpreter.SitePackages != "" && !filepath.IsAbs(interpreter.SitePackages)) {
		interpreter.Blockers = append(interpreter.Blockers, "python probe returned non-absolute environment roots")
		return interpreter, true, false
	}

	pipOut, pipErr := a.command(ctx, resolved, "-m", "pip", "--version")
	if pipErr != nil {
		if strings.Contains(strings.ToLower(pipOut), "no module named pip") {
			interpreter.State = StateMissing
			return interpreter, true, false
		}
		interpreter.Blockers = append(interpreter.Blockers, "pip --version: "+pipErr.Error())
		return interpreter, true, false
	}
	match := pipVersionPattern.FindStringSubmatch(strings.TrimSpace(pipOut))
	if match == nil {
		interpreter.Blockers = append(interpreter.Blockers, "unrecognized pip version output")
		return interpreter, true, false
	}
	interpreter.PipVersion = match[1]

	cacheOut, cacheErr := a.command(ctx, resolved, "-m", "pip", "cache", "dir")
	if cacheErr != nil {
		interpreter.Blockers = append(interpreter.Blockers, "pip cache dir: "+cacheErr.Error())
		return interpreter, true, true
	}
	cacheRoot := strings.TrimSpace(cacheOut)
	if !filepath.IsAbs(cacheRoot) || filepath.Clean(cacheRoot) == string(filepath.Separator) {
		interpreter.Blockers = append(interpreter.Blockers, "pip cache dir returned an invalid root")
		return interpreter, true, true
	}
	interpreter.CacheRoot = filepath.Clean(cacheRoot)
	interpreter.CacheCanonicalRoot = canonicalPath(interpreter.CacheRoot)
	interpreter.State = StateDetected
	return interpreter, true, true
}

func (a *PipAdapter) command(ctx context.Context, executable string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, a.opts.CommandTimeout)
	defer cancel()
	var output []byte
	var err error
	if a.opts.Command != nil {
		output, err = a.opts.Command(ctx, executable, args...)
	} else {
		cmd := exec.CommandContext(ctx, executable, args...)
		cmd.Env = append(os.Environ(), pipCommandEnvironment...)
		output, err = cmd.CombinedOutput()
	}
	text := strings.TrimSpace(string(output))
	if err != nil {
		if ctx.Err() != nil {
			return text, fmt.Errorf("timed out after %s: %w", a.opts.CommandTimeout, ctx.Err())
		}
		return text, fmt.Errorf("%w (%s)", err, text)
	}
	return text, nil
}

// cacheBoundary verifies that the configured pip cache root is a real
// directory whose canonical location does not overlap environments, installed
// packages, configuration or Homebrew data.
func (a *PipAdapter) cacheBoundary(canonical string, interpreters []PipInterpreter, home string) (State, []string) {
	if home == "" {
		return StateUnsupported, []string{"home directory unresolved; protected roots cannot be verified"}
	}
	if canonical == "" || !filepath.IsAbs(canonical) {
		return StateUnsupported, []string{"cache root is not absolute"}
	}
	if filepath.Clean(canonical) == string(filepath.Separator) {
		return StateUnsupported, []string{"cache root is the filesystem root"}
	}
	info, err := os.Lstat(canonical)
	if err != nil {
		return StateUnknown, []string{"cache root stat failed: " + err.Error()}
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return StateAmbiguous, []string{"cache root is a symlink; canonical boundary not trusted"}
	}
	if !info.IsDir() {
		return StateUnsupported, []string{"cache root is not a directory"}
	}
	verified, err := verifiedRoot(canonical)
	if err != nil {
		return StateUnsupported, []string{"cache boundary rejected: " + err.Error()}
	}
	if filepath.Dir(verified) == string(filepath.Separator) {
		return StateUnsupported, []string{"cache root is a top-level system directory"}
	}

	for _, item := range pipProtectedRoots(interpreters, home) {
		if item.path == "" {
			continue
		}
		path, err := resolvedProtected(item.path)
		if err != nil {
			return StateUnsupported, []string{"protected root unresolved: " + item.name + ": " + err.Error()}
		}
		if path == "" {
			continue
		}
		if verified == path {
			return StateUnsupported, []string{"cache root equals " + item.name}
		}
		if within(verified, path) {
			return StateUnsupported, []string{"cache root contains " + item.name + "; protected data would be in scope"}
		}
		if item.sensitive && within(path, verified) {
			return StateUnsupported, []string{"cache root is inside " + item.name}
		}
	}
	return StateDetected, nil
}

func pipProtectedRoots(interpreters []PipInterpreter, home string) []protectedPath {
	protected := homeProtectedRoots(home)
	add := func(name, path string, sensitive bool) {
		if path == "" {
			return
		}
		protected = append(protected, protectedPath{name: name, path: path, sensitive: sensitive})
	}
	for _, interpreter := range interpreters {
		add("Python prefix", interpreter.Prefix, true)
		add("Python base prefix", interpreter.BasePrefix, true)
		add("Python site-packages", interpreter.SitePackages, true)
	}
	add("VIRTUAL_ENV", os.Getenv("VIRTUAL_ENV"), true)
	add("CONDA_PREFIX", os.Getenv("CONDA_PREFIX"), true)
	add("Homebrew prefix", "/opt/homebrew", true)
	add("Homebrew Intel prefix", "/usr/local", false)
	add("Homebrew Cellar", "/usr/local/Cellar", true)
	add("Homebrew repository", "/usr/local/Homebrew", true)
	add("Homebrew cache", filepath.Join(home, "Library", "Caches", "Homebrew"), true)
	add("Homebrew cache", filepath.Join(home, ".cache", "Homebrew"), true)
	return protected
}

// nativeWheelInventory collects the union of wheel paths that installed pip
// reports for every interpreter sharing the verified cache root. pip is
// authoritative: a wheel-shaped file it does not list is never eligible.
func (a *PipAdapter) nativeWheelInventory(ctx context.Context, interpreters []PipInterpreter, wheelRoot, cacheRoot string) (map[string]struct{}, []Evidence, error) {
	paths := make(map[string]struct{})
	evidence := []Evidence{}
	inspected := 0
	for _, interpreter := range interpreters {
		if interpreter.State != StateDetected || interpreter.CacheCanonicalRoot != cacheRoot {
			continue
		}
		if ctx.Err() != nil {
			return nil, evidence, fmt.Errorf("cancelled before native inventory: %w", ctx.Err())
		}
		if infoOut, infoErr := a.command(ctx, interpreter.Executable, "-m", "pip", "cache", "info"); infoErr == nil {
			evidence = append(evidence, Evidence{
				Key:    "native_cache_info",
				Value:  oneLine(infoOut),
				Source: interpreter.Executable + " -m pip cache info",
			})
		}
		out, err := a.command(ctx, interpreter.Executable, "-m", "pip", "cache", "list", "--format=abspath")
		if err != nil {
			return nil, evidence, fmt.Errorf("%s: pip cache list --format=abspath: %w", interpreter.Executable, err)
		}
		found := 0
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if !filepath.IsAbs(line) {
				return nil, evidence, fmt.Errorf("%s: native wheel inventory returned a non-absolute path", interpreter.Executable)
			}
			cleaned := filepath.Clean(line)
			if _, ok := relativeWheelPath(wheelRoot, cleaned); !ok {
				return nil, evidence, fmt.Errorf("%s: native wheel path is outside the verified wheel cache: %s", interpreter.Executable, cleaned)
			}
			if _, seen := paths[cleaned]; !seen {
				if uint64(len(paths)) >= a.opts.MaxEntries {
					return nil, evidence, fmt.Errorf("%s: native wheel inventory exceeds the entry budget", interpreter.Executable)
				}
				paths[cleaned] = struct{}{}
			}
			found++
		}
		inspected++
		evidence = append(evidence, Evidence{
			Key:    "native_wheel_inventory",
			Value:  fmt.Sprintf("%s: %d wheel file(s)", interpreter.Executable, found),
			Source: "pip cache list --format=abspath",
		})
	}
	if inspected == 0 {
		return nil, evidence, fmt.Errorf("no interpreter sharing the verified cache root produced native wheel inventory")
	}
	evidence = append(evidence, Evidence{
		Key:    "native_wheel_total",
		Value:  fmt.Sprintf("%d distinct wheel file(s) across %d interpreter(s)", len(paths), inspected),
		Source: "pip cache list --format=abspath",
	})
	return paths, evidence, nil
}

// relativeWheelPath accepts only absolute paths shaped like a pip wheel entry
// below the verified wheels root.
func relativeWheelPath(wheelRoot, path string) (string, bool) {
	if path == wheelRoot || !within(wheelRoot, path) {
		return "", false
	}
	relative, err := filepath.Rel(wheelRoot, path)
	if err != nil {
		return "", false
	}
	relative = filepath.ToSlash(relative)
	if !IsWheelRelativePath("wheels/" + relative) {
		return "", false
	}
	return relative, true
}

func oneLine(text string) string {
	value := strings.Join(strings.Fields(text), " ")
	if len(value) > 400 {
		value = value[:400] + "..."
	}
	return value
}

type pipScan struct {
	targets     []CacheTarget
	blocked     []CacheBlocked
	unknown     []UnknownObject
	directories []CacheDirectory
	observed    map[string]struct{}
	active      bool
	state       State
	blockers    []string
}

// scanWheels walks the verified wheels root without following symlinks. It
// records every directory chain so plans can detect replaced ancestors, and it
// marks a wheel file eligible only when pip's own inventory named that exact
// path. origin.json, HTTP caches, non-wheel files, unknown objects and
// directories are recorded but never removal targets.
func (a *PipAdapter) scanWheels(ctx context.Context, wheelRoot string, wheelDevice uint64, nativePaths map[string]struct{}) pipScan {
	scan := pipScan{
		targets: []CacheTarget{}, blocked: []CacheBlocked{}, unknown: []UnknownObject{},
		directories: []CacheDirectory{}, observed: make(map[string]struct{}), state: StateDetected,
	}
	markPartial := func(note string) {
		scan.state = StatePartial
		scan.blockers = append(scan.blockers, note)
	}
	recordUnknown := func(abs, rel, kind, reason string) {
		scan.unknown = append(scan.unknown, UnknownObject{Path: abs, RelativePath: rel, Kind: kind, Reason: reason})
	}
	rootInfo, err := os.Lstat(wheelRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if len(nativePaths) > 0 {
				markPartial("wheel cache root disappeared after native inventory")
			}
			return scan
		}
		markPartial("wheel cache root stat failed: " + err.Error())
		return scan
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		markPartial("wheel cache root is not a real directory")
		return scan
	}
	rootStat, ok := rootInfo.Sys().(*syscall.Stat_t)
	if !ok {
		markPartial("wheel cache root metadata unavailable")
		return scan
	}
	if uint64(rootStat.Dev) != wheelDevice {
		markPartial("wheel cache root is on an unexpected device")
		return scan
	}
	scan.directories = append(scan.directories, CacheDirectory{
		Path: wheelRoot, RelativePath: "wheels",
		Device: uint64(rootStat.Dev), Inode: uint64(rootStat.Ino),
	})

	var entries uint64
	budget := func() bool {
		entries++
		if entries > a.opts.MaxEntries {
			markPartial("entry budget exceeded")
			return false
		}
		return true
	}

	var walk func(absDir, relDir string, depth int, dirDev, dirIno uint64) bool
	walk = func(absDir, relDir string, depth int, dirDev, dirIno uint64) bool {
		children, err := os.ReadDir(absDir)
		if err != nil {
			markPartial("wheel directory not readable: " + relDir)
			return true
		}
		for _, child := range children {
			if ctx.Err() != nil {
				markPartial("inventory cancelled: " + ctx.Err().Error())
				return false
			}
			if !budget() {
				return false
			}
			name := child.Name()
			abs := filepath.Join(absDir, name)
			rel := relDir + "/" + name
			info, err := child.Info()
			if err != nil {
				markPartial("wheel entry stat failed: " + rel)
				continue
			}
			if isTransientMarker(name) {
				scan.active = true
				scan.blocked = append(scan.blocked, CacheBlocked{Path: abs, RelativePath: rel, Reason: "transient package activity marker"})
				recordUnknown(abs, rel, "transient", "transient marker; concurrent activity not disprovable")
				continue
			}
			if info.Mode()&os.ModeSymlink != 0 {
				scan.blocked = append(scan.blocked, CacheBlocked{Path: abs, RelativePath: rel, Reason: "symlink is never followed or removed"})
				recordUnknown(abs, rel, "symlink", "symlink not followed")
				continue
			}
			stat, ok := info.Sys().(*syscall.Stat_t)
			if !ok {
				markPartial("wheel entry metadata unavailable: " + rel)
				continue
			}
			if uint64(stat.Dev) != wheelDevice {
				recordUnknown(abs, rel, "device_boundary", "device boundary; not traversed or inventoried")
				markPartial("mount boundary skipped: " + rel)
				continue
			}
			if info.IsDir() {
				if depth >= wheelMaxDirDepth {
					recordUnknown(abs, rel, "too_deep", "wheel cache nesting exceeds the verified pip layout")
					continue
				}
				if !wheelHashDirPattern.MatchString(name) {
					recordUnknown(abs, rel, "unrecognized_directory", "directory does not match pip hash-chain naming")
					continue
				}
				if storage.IsDataless(info) {
					recordUnknown(abs, rel, "dataless", "dataless directory not enumerated")
					markPartial("dataless wheel directory skipped: " + rel)
					continue
				}
				scan.directories = append(scan.directories, CacheDirectory{
					Path: abs, RelativePath: rel, Device: uint64(stat.Dev), Inode: uint64(stat.Ino),
				})
				if !walk(abs, rel, depth+1, uint64(stat.Dev), uint64(stat.Ino)) {
					return false
				}
				continue
			}
			if !info.Mode().IsRegular() {
				scan.blocked = append(scan.blocked, CacheBlocked{Path: abs, RelativePath: rel, Reason: "not a regular wheel file"})
				recordUnknown(abs, rel, "not_regular", "only regular .whl files are removal candidates")
				continue
			}
			if !strings.HasSuffix(name, ".whl") {
				if name == "origin.json" {
					recordUnknown(abs, rel, "metadata", "pip wheel origin metadata preserved")
				} else {
					recordUnknown(abs, rel, "unrecognized", "regular file without .whl suffix")
				}
				continue
			}
			// Native evidence gates eligibility: a wheel-shaped file that pip
			// does not list is preserved. Listing it also satisfies the walk
			// coverage check even when the object is later blocked.
			if _, native := nativePaths[abs]; !native {
				recordUnknown(abs, rel, "unverified", "not listed by pip cache list --format=abspath")
				continue
			}
			scan.observed[abs] = struct{}{}
			// Hardlinked wheels are blocked even when pip lists them: alias
			// ownership cannot be resolved.
			if uint64(stat.Nlink) > 1 {
				scan.blocked = append(scan.blocked, CacheBlocked{Path: abs, RelativePath: rel, Reason: "multiply-linked file; alias ownership unresolved"})
				continue
			}
			if !IsWheelRelativePath(rel) {
				scan.blocked = append(scan.blocked, CacheBlocked{Path: abs, RelativePath: rel, Reason: "wheel path does not match the pip cache layout"})
				recordUnknown(abs, rel, "layout", "wheel path outside the verified nested layout")
				continue
			}
			if storage.IsDataless(info) {
				scan.blocked = append(scan.blocked, CacheBlocked{Path: abs, RelativePath: rel, Reason: "dataless placeholder; content not local"})
				recordUnknown(abs, rel, "dataless", "dataless file not classified as removable")
				continue
			}
			allocated, ok := allocatedBytes(stat.Blocks)
			if !ok {
				markPartial("invalid allocated block count: " + rel)
				continue
			}
			scan.targets = append(scan.targets, CacheTarget{
				Path:            abs,
				RelativePath:    rel,
				Device:          uint64(stat.Dev),
				Inode:           uint64(stat.Ino),
				ParentDevice:    dirDev,
				ParentInode:     dirIno,
				LinkCount:       uint64(stat.Nlink),
				Size:            uint64(maxInt64(info.Size())),
				Allocated:       allocated,
				ModTimeUnixNano: info.ModTime().UnixNano(),
				FileType:        fileType(info.Mode()),
			})
		}
		return true
	}
	if !walk(wheelRoot, "wheels", 0, uint64(rootStat.Dev), uint64(rootStat.Ino)) {
		return scan
	}
	for abs := range nativePaths {
		if _, seen := scan.observed[abs]; seen {
			continue
		}
		markPartial("pip cache list names a wheel the inventory walk did not observe: " + abs)
	}
	return scan
}

// VerifiedPipCacheRoots rediscovers the configured pip cache root. The
// executor uses it to prove a plan root is still a real pip cache root.
func VerifiedPipCacheRoots(ctx context.Context) ([]string, error) {
	report := NewPipAdapter(PipOptions{CommandTimeout: 5 * time.Second}).Scan(ctx)
	if report.State != StateDetected {
		return nil, fmt.Errorf("pip cache boundary not verified: %s %s", report.State, strings.Join(report.Blockers, "; "))
	}
	return []string{report.CacheCanonicalRoot}, nil
}

func isTransientMarker(name string) bool {
	return strings.HasSuffix(name, ".lock") || strings.HasSuffix(name, ".tmp") ||
		strings.HasSuffix(name, ".part") || strings.HasSuffix(name, ".incomplete")
}

var pipProcessPattern = regexp.MustCompile(`^pip(\d+(?:\.\d+)*)?$`)

// DetectPipActivity reports whether another process appears to run pip. macOS
// truncates ps comm to 16 characters, so executable identity comes from the
// full args column instead. A failed probe returns an error so callers fail
// closed.
func DetectPipActivity(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/bin/ps", "-axo", "pid=,args=").Output()
	if err != nil {
		return false, fmt.Errorf("concurrent activity probe failed: %w", err)
	}
	self := os.Getpid()
	for _, line := range strings.Split(string(out), "\n") {
		if pipActivityLine(line, self) {
			return true, nil
		}
	}
	return false, nil
}

func pipActivityLine(line string, self int) bool {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return false
	}
	pid, err := strconv.Atoi(fields[0])
	if err != nil || pid == self {
		return false
	}
	// pip console scripts run as "<python> <pip-script> ...", so inspect both
	// argv[0] and argv[1]. Also accept -mpip without a space.
	for index := 1; index < len(fields) && index < 3; index++ {
		if pipProcessPattern.MatchString(strings.ToLower(filepath.Base(fields[index]))) {
			return true
		}
	}
	joined := " " + strings.Join(fields[2:], " ") + " "
	return strings.Contains(joined, " -m pip ") || strings.Contains(joined, " -mpip ")
}

// VerifiedDirectoryRoot canonicalizes a directory only when every ancestor is
// a real, non-dataless directory. Executors reuse it to revalidate a plan root.
func VerifiedDirectoryRoot(path string) (string, error) { return verifiedRoot(path) }
