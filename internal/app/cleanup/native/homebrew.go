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
	HomebrewAdapterID      = "homebrew"
	HomebrewAdapterVersion = "1"
	HomebrewProduct        = "Homebrew"

	// Native cleanup preview semantics were verified against Homebrew 7.x
	// source only. Older majors are not trusted to keep --dry-run free of
	// writes, so they are reported as unsupported rather than probed.
	minSupportedHomebrewMajor = 4
	defaultCommandTimeout     = 8 * time.Second
	defaultMaxEntries         = 200000
)

const (
	ruleCacheArtifact      = "brew.cache.artifact"
	ruleIncompleteDownload = "brew.cache.incomplete"
	ruleCacheLock          = "brew.cache.lock"
	ruleCacheSymlink       = "brew.cache.symlink"
	ruleCacheUnknown       = "brew.cache.unknown"
)

// commandEnvironment disables network and background behavior supported by
// Homebrew. It is applied to every inspection command. No cleanup command is
// ever issued.
var commandEnvironment = []string{
	"HOMEBREW_NO_AUTO_UPDATE=1",
	"HOMEBREW_NO_ANALYTICS=1",
	"HOMEBREW_NO_INSTALL_FROM_API=1",
	"HOMEBREW_NO_ENV_HINTS=1",
	"HOMEBREW_NO_BOOTSNAP=1",
}

var brewVersionPattern = regexp.MustCompile(`^Homebrew\s+(\d+)\.(\d+)(?:[.\-+].*)?$`)

// CommandFunc runs one read-only inspection command. Tests inject a fake to
// model failures, timeouts and installer layouts without invoking brew.
type CommandFunc func(ctx context.Context, executable string, args ...string) ([]byte, error)

// Options configures a Homebrew adapter scan.
type Options struct {
	// BrewPaths overrides detection roots. Defaults to the standard ARM and
	// Intel executable locations.
	BrewPaths []string
	// VerifiedCacheRoots explicitly authorizes non-standard cache roots. A
	// custom root outside the recognized Homebrew cache locations is never
	// inventoried without an entry here.
	VerifiedCacheRoots []string
	// Command overrides inspection command execution.
	Command CommandFunc
	// CommandTimeout bounds each inspection command.
	CommandTimeout time.Duration
	// MaxEntries bounds cache inventory.
	MaxEntries uint64
	// Now overrides the report timestamp for deterministic tests.
	Now func() time.Time
}

// HomebrewAdapter detects installations and inventories only the configured
// cache roots. Cellar contents are recorded as protected, never scanned.
type HomebrewAdapter struct {
	opts Options
}

// NewHomebrewAdapter builds an adapter with defaults applied.
func NewHomebrewAdapter(opts Options) *HomebrewAdapter {
	if len(opts.BrewPaths) == 0 {
		opts.BrewPaths = []string{"/opt/homebrew/bin/brew", "/usr/local/bin/brew"}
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
	return &HomebrewAdapter{opts: opts}
}

func (a *HomebrewAdapter) ID() string      { return HomebrewAdapterID }
func (a *HomebrewAdapter) Version() string { return HomebrewAdapterVersion }

// Scan is read-only. It detects installations, verifies cache boundaries,
// inventories cache metadata and emits non-executable proposals.
func (a *HomebrewAdapter) Scan(ctx context.Context) Report {
	report := Report{
		SchemaVersion:  SchemaVersion,
		GeneratedAt:    a.opts.Now().UTC(),
		AdapterID:      HomebrewAdapterID,
		AdapterVersion: HomebrewAdapterVersion,
		Product:        HomebrewProduct,
		State:          StateMissing,
		Preview:        unverifiedPreview(),
		Installations:  []Installation{},
		Proposals:      []CleanupProposal{},
		Evidence: []Evidence{
			{Key: "command_environment", Value: strings.Join(commandEnvironment, " "), Source: "adapter policy"},
			{Key: "preview_execution", Value: "none; preview commands are not run by this adapter", Source: "adapter policy"},
		},
	}

	seenExecutables := make(map[string]struct{})
	for _, candidate := range a.opts.BrewPaths {
		installation, found := a.inspect(ctx, candidate)
		if !found {
			continue
		}
		if _, duplicate := seenExecutables[installation.Executable]; duplicate {
			report.Blockers = append(report.Blockers, "duplicate Homebrew executable ignored: "+installation.Executable)
			continue
		}
		seenExecutables[installation.Executable] = struct{}{}
		report.Installations = append(report.Installations, installation)
	}

	if len(report.Installations) == 0 {
		report.Evidence = append(report.Evidence, Evidence{Key: "detection", Value: "no Homebrew executable at configured paths", Source: "filesystem"})
		return report
	}
	markAmbiguous := func(index int, reason string) {
		report.Installations[index].State = StateAmbiguous
		report.Installations[index].Blockers = append(report.Installations[index].Blockers, reason)
	}
	prefixOwners := make(map[string]int)
	for index := range report.Installations {
		prefix := report.Installations[index].Prefix
		if prefix == "" {
			continue
		}
		if owner, exists := prefixOwners[prefix]; exists {
			markAmbiguous(owner, "multiple executables report the same Homebrew prefix")
			markAmbiguous(index, "multiple executables report the same Homebrew prefix")
			continue
		}
		prefixOwners[prefix] = index
	}

	scans := make([]cacheScan, len(report.Installations))
	home := homeDirectory()
	for index := range report.Installations {
		installation := &report.Installations[index]
		report.ProtectedRoots = appendIfMissing(report.ProtectedRoots, installation.Cellar)
		if installation.CacheRoot == "" {
			continue
		}
		state, canonical, blockers := a.cacheBoundary(*installation, report.Installations, home)
		installation.CacheState = state
		installation.CacheCanonicalRoot = canonical
		installation.Blockers = append(installation.Blockers, blockers...)
		if state == StateDetected {
			installation.Evidence = append(installation.Evidence, Evidence{
				Key: "cache_boundary", Value: canonical + " (" + cacheScopeLabel(canonical, home) + ")", Source: "adapter verification",
			})
		} else {
			installation.Evidence = append(installation.Evidence, Evidence{
				Key: "cache_boundary", Value: string(state) + ": " + strings.Join(blockers, "; "), Source: "adapter verification",
			})
		}
		if len(blockers) > 0 && installation.State == StateDetected {
			installation.State = StatePartial
		}
	}

	cacheOwners := make(map[string]int)
	seenInodes := make(map[inodeKey]struct{})
	for index := range report.Installations {
		installation := &report.Installations[index]
		// Unsupported, ambiguous and unverified installations never reach
		// inventory, even when a cache path was reported.
		if installation.State != StateDetected || installation.CacheState != StateDetected {
			continue
		}
		canonical := installation.CacheCanonicalRoot
		if owner, exists := cacheOwners[canonical]; exists {
			installation.Blockers = append(installation.Blockers, "cache root shared with installation "+report.Installations[owner].Prefix+"; inventoried once")
			installation.ActiveTransactions = scans[owner].ActiveTransactions
			report.Blockers = append(report.Blockers, "shared Homebrew cache root inventoried once: "+canonical)
			continue
		}
		overlap := ""
		for other := range cacheOwners {
			if within(other, canonical) || within(canonical, other) {
				overlap = other
				break
			}
		}
		if overlap != "" {
			installation.CacheState = StateAmbiguous
			installation.Blockers = append(installation.Blockers, "cache root overlaps another installation's cache root: "+overlap)
			report.Blockers = append(report.Blockers, "overlapping Homebrew cache roots: "+canonical+" and "+overlap)
			continue
		}
		cacheOwners[canonical] = index
		scan := scanCache(ctx, canonical, a.opts.MaxEntries, seenInodes)
		scans[index] = scan
		installation.ActiveTransactions = scan.ActiveTransactions
		if scan.State == StateUnknown || scan.State == StatePartial {
			report.Blockers = append(report.Blockers, "cache inventory incomplete for "+installation.CacheCanonicalRoot)
		}
		report.UnknownObjects = append(report.UnknownObjects, scan.UnknownObjects...)
		report.Proposals = append(report.Proposals, a.propose(*installation, scan)...)
	}

	if len(cacheOwners) == 1 {
		for _, index := range cacheOwners {
			if scan := scans[index]; scan.State == StateDetected {
				report.Inventory = buildCacheInventory(report.Installations[index], scan)
			}
		}
	} else if len(cacheOwners) > 1 {
		report.Blockers = append(report.Blockers, fmt.Sprintf("multiple Homebrew cache roots verified (%d); planning requires exactly one", len(cacheOwners)))
	}

	report.State = aggregateState(report.Installations, scans)
	if report.State == StateUnsupported {
		report.Preview = PreviewCapability{
			State:       PreviewUnsupported,
			Command:     "brew cleanup --dry-run",
			SideEffects: "not evaluated for unsupported Homebrew versions",
			Reason:      "installed Homebrew major is not in the verified range; no preview is run",
			Environment: commandEnvironment,
		}
	}
	executable := 0
	for _, proposal := range report.Proposals {
		if proposal.ExecutionAllowed {
			executable++
		}
	}
	report.Evidence = append(report.Evidence, Evidence{
		Key:    "proposal_execution",
		Value:  fmt.Sprintf("%d proposals, %d executable", len(report.Proposals), executable),
		Source: "adapter contract",
	})
	return report
}

func (a *HomebrewAdapter) inspect(ctx context.Context, candidate string) (Installation, bool) {
	installation := Installation{State: StateUnknown, Invocation: candidate, CacheState: StateUnknown}
	if _, err := os.Lstat(candidate); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return installation, false
		}
		installation.Blockers = append(installation.Blockers, "inspect executable: "+err.Error())
		return installation, true
	}
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		installation.Blockers = append(installation.Blockers, "resolve executable: "+err.Error())
		return installation, true
	}
	info, err := os.Stat(resolved)
	if err != nil {
		installation.Blockers = append(installation.Blockers, "stat executable: "+err.Error())
		return installation, true
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		installation.Blockers = append(installation.Blockers, "executable is not a runnable regular file")
		return installation, true
	}
	installation.Executable = resolved
	prefix, err := a.query(ctx, resolved, "--prefix")
	if err != nil {
		installation.Blockers = append(installation.Blockers, "brew --prefix: "+err.Error())
		return installation, true
	}
	if !filepath.IsAbs(prefix) || filepath.Clean(prefix) == string(filepath.Separator) {
		installation.Blockers = append(installation.Blockers, "brew --prefix returned an invalid root")
		return installation, true
	}
	installation.Prefix = filepath.Clean(prefix)
	if !within(canonicalPath(installation.Prefix), resolved) {
		installation.State = StateAmbiguous
		installation.Blockers = append(installation.Blockers, "brew executable resolves outside its reported prefix")
		return installation, true
	}

	cellar, cellarErr := a.query(ctx, resolved, "--cellar")
	repository, repositoryErr := a.query(ctx, resolved, "--repository")
	cacheRoot, cacheErr := a.query(ctx, resolved, "--cache")
	version, versionErr := a.query(ctx, resolved, "--version")
	version = firstLine(version)
	if cellar != "" {
		installation.Cellar = filepath.Clean(cellar)
	}
	if repository != "" {
		installation.Repository = filepath.Clean(repository)
	}
	// Empty or relative roots are unresolved, not missing: protected data
	// could live anywhere, so overlap with the cache cannot be disproven.
	cellarVerified := cellarErr == nil && installation.Cellar != "" && filepath.IsAbs(installation.Cellar)
	repositoryVerified := repositoryErr == nil && installation.Repository != "" && filepath.IsAbs(installation.Repository)
	if cellarErr != nil {
		installation.Blockers = append(installation.Blockers, "brew --cellar: "+cellarErr.Error())
	}
	if repositoryErr != nil {
		installation.Blockers = append(installation.Blockers, "brew --repository: "+repositoryErr.Error())
	}
	if !cellarVerified {
		installation.Blockers = append(installation.Blockers, "Cellar root unavailable or not absolute; protected boundary cannot be verified")
	}
	if !repositoryVerified {
		installation.Blockers = append(installation.Blockers, "repository root unavailable or not absolute; protected boundary cannot be verified")
	}
	if cacheErr != nil {
		installation.Blockers = append(installation.Blockers, "brew --cache: "+cacheErr.Error())
	}
	if cacheRoot != "" {
		installation.CacheRoot = filepath.Clean(cacheRoot)
	}
	if versionErr != nil {
		installation.Blockers = append(installation.Blockers, "brew --version: "+versionErr.Error())
	}

	major, parsed := parseBrewVersion(version)
	installation.Version = version
	installation.VersionMajor = major
	switch {
	case versionErr != nil:
		installation.State = StateUnknown
	case !parsed:
		installation.State = StateUnsupported
		installation.Blockers = append(installation.Blockers, "unrecognized Homebrew version: "+version)
	case major < minSupportedHomebrewMajor:
		installation.State = StateUnsupported
		installation.Blockers = append(installation.Blockers, fmt.Sprintf("Homebrew major %d is below verified minimum %d", major, minSupportedHomebrewMajor))
	default:
		installation.State = StateDetected
	}
	// A supported installation is still unverified when a protected root is
	// unknown: its cache boundary cannot be proven not to overlap installed
	// or repository data, so inventory stays closed.
	if installation.State == StateDetected && (!cellarVerified || !repositoryVerified) {
		installation.State = StateUnknown
	}

	if prefixInfo, err := os.Lstat(installation.Prefix); err != nil {
		installation.Blockers = append(installation.Blockers, "prefix stat: "+err.Error())
		if installation.State == StateDetected {
			installation.State = StateUnknown
		}
	} else {
		if prefixInfo.Mode()&os.ModeSymlink != 0 {
			installation.Blockers = append(installation.Blockers, "prefix is a symlink")
			installation.State = StateAmbiguous
		}
		installation.Ownership = ownership(prefixInfo)
	}
	installation.Architecture = architectureEvidence(installation.Prefix)
	installation.Evidence = append(installation.Evidence,
		Evidence{Key: "executable", Value: resolved, Source: "filesystem"},
		Evidence{Key: "prefix", Value: installation.Prefix, Source: "brew --prefix"},
		Evidence{Key: "cellar", Value: installation.Cellar, Source: "brew --cellar"},
		Evidence{Key: "repository", Value: installation.Repository, Source: "brew --repository"},
		Evidence{Key: "cache_root", Value: installation.CacheRoot, Source: "brew --cache"},
		Evidence{Key: "version", Value: installation.Version, Source: "brew --version"},
		Evidence{Key: "ownership", Value: fmt.Sprintf("uid=%d gid=%d owned_by_current_user=%t", installation.Ownership.UID, installation.Ownership.GID, installation.Ownership.OwnedByCurrentUser), Source: "lstat"},
		Evidence{Key: "architecture", Value: installation.Architecture.Architecture + " (" + installation.Architecture.Source + ")", Source: "adapter inference"},
	)

	if cacheErr != nil || installation.CacheRoot == "" {
		installation.CacheState = StateUnknown
	}
	return installation, true
}

func (a *HomebrewAdapter) query(ctx context.Context, executable, arg string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, a.opts.CommandTimeout)
	defer cancel()
	var output []byte
	var err error
	if a.opts.Command != nil {
		output, err = a.opts.Command(ctx, executable, arg)
	} else {
		cmd := exec.CommandContext(ctx, executable, arg)
		cmd.Env = append(os.Environ(), commandEnvironment...)
		output, err = cmd.CombinedOutput()
	}
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("%s timed out after %s: %w", arg, a.opts.CommandTimeout, ctx.Err())
		}
		message := strings.TrimSpace(string(output))
		if message != "" {
			return "", fmt.Errorf("%s: %w (%s)", arg, err, message)
		}
		return "", fmt.Errorf("%s: %w", arg, err)
	}
	return strings.TrimSpace(string(output)), nil
}

func firstLine(output string) string {
	if index := strings.IndexByte(output, '\n'); index >= 0 {
		return strings.TrimSpace(output[:index])
	}
	return strings.TrimSpace(output)
}

func parseBrewVersion(output string) (int, bool) {
	line := firstLine(output)
	match := brewVersionPattern.FindStringSubmatch(line)
	if match == nil {
		return 0, false
	}
	major, err := strconv.Atoi(match[1])
	if err != nil {
		return 0, false
	}
	return major, true
}

func ownership(info os.FileInfo) Ownership {
	result := Ownership{Mode: info.Mode().String()}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return result
	}
	result.UID = stat.Uid
	result.GID = stat.Gid
	result.OwnedByCurrentUser = stat.Uid == uint32(os.Geteuid())
	return result
}

func architectureEvidence(prefix string) ArchitectureEvidence {
	switch prefix {
	case "/opt/homebrew":
		return ArchitectureEvidence{Architecture: "arm64", Source: "prefix convention", Detail: "/opt/homebrew denotes an Apple Silicon installation"}
	case "/usr/local":
		return ArchitectureEvidence{Architecture: "x86_64", Source: "prefix convention", Detail: "/usr/local denotes an Intel or Rosetta installation"}
	default:
		return ArchitectureEvidence{Architecture: "unknown", Source: "prefix convention", Detail: "non-standard prefix; running ABI not inferred"}
	}
}

type protectedPath struct {
	name      string
	path      string
	sensitive bool
}

// homeDirectory returns $HOME unchanged so boundary checks can fail closed when
// the home path itself cannot be resolved; cacheBoundary rejects every cache
// root while this is empty.
func homeDirectory() string {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return ""
	}
	return home
}

// recognizedCacheRoots are the only roots inventoried without explicit scope.
func recognizedCacheRoots(home string) []string {
	if home == "" {
		return nil
	}
	return []string{
		filepath.Join(home, "Library", "Caches", "Homebrew"),
		filepath.Join(home, ".cache", "Homebrew"),
	}
}

// verifiedRoot canonicalizes a root only when every ancestor is a real
// directory. A symlinked, dataless or non-directory ancestor, a relative path
// and the filesystem root all make the boundary unprovable, so they are
// rejected instead of resolved.
func verifiedRoot(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("root must be absolute")
	}
	clean := filepath.Clean(path)
	if clean == string(filepath.Separator) {
		return "", fmt.Errorf("filesystem root is not a valid scope")
	}
	var parts []string
	for p := clean; ; p = filepath.Dir(p) {
		parts = append(parts, p)
		if p == filepath.Dir(p) {
			break
		}
	}
	for i := len(parts) - 1; i >= 0; i-- {
		info, err := os.Lstat(parts[i])
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("symlink in root ancestry: %s", parts[i])
		}
		if !info.IsDir() {
			return "", fmt.Errorf("non-directory in root ancestry: %s", parts[i])
		}
		if storage.IsDataless(info) {
			return "", fmt.Errorf("dataless directory in root ancestry: %s", parts[i])
		}
	}
	return clean, nil
}

// resolvedProtected resolves a protected root to its real location so overlap
// can be decided. Missing roots protect no data and are skipped. A root that
// exists but cannot be resolved is an error: overlap cannot be disproven.
func resolvedProtected(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("protected root is not absolute")
	}
	if _, err := os.Lstat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("protected root is not a directory")
	}
	return resolved, nil
}

func (a *HomebrewAdapter) verifiedCacheRoots() []string {
	roots := make([]string, 0, len(a.opts.VerifiedCacheRoots))
	for _, root := range a.opts.VerifiedCacheRoots {
		if !filepath.IsAbs(root) {
			continue
		}
		roots = append(roots, canonicalPath(root))
	}
	return roots
}

func cacheScope(canonical, home string, verified []string) string {
	for _, root := range recognizedCacheRoots(home) {
		recognized := canonicalPath(root)
		if canonical == recognized {
			return ""
		}
		if within(canonical, recognized) {
			return "custom cache root would include the standard Homebrew cache"
		}
	}
	for _, root := range verified {
		if canonical == root {
			return ""
		}
	}
	return "custom cache root requires explicit verified scope"
}

func cacheScopeLabel(canonical, home string) string {
	for _, recognized := range recognizedCacheRoots(home) {
		if canonical == canonicalPath(recognized) {
			return "recognized Homebrew cache location"
		}
	}
	return "explicitly verified custom cache root"
}

// protectedRootsFor lists roots of every detected installation, so one
// installation's cache can never overlap another installation's prefix,
// Cellar or repository.
func protectedRootsFor(installation Installation, installations []Installation) []protectedPath {
	roots := []protectedPath{
		{name: "Homebrew prefix", path: installation.Prefix, sensitive: true},
		{name: "Homebrew Cellar", path: installation.Cellar, sensitive: true},
		{name: "Homebrew repository", path: installation.Repository, sensitive: true},
	}
	for _, other := range installations {
		if other.Executable == "" || other.Executable == installation.Executable {
			continue
		}
		roots = append(roots,
			protectedPath{name: "other Homebrew prefix", path: other.Prefix, sensitive: true},
			protectedPath{name: "other Homebrew Cellar", path: other.Cellar, sensitive: true},
			protectedPath{name: "other Homebrew repository", path: other.Repository, sensitive: true},
		)
	}
	return roots
}

func homeProtectedRoots(home string) []protectedPath {
	if home == "" {
		return nil
	}
	return []protectedPath{
		{name: "home directory", path: home},
		{name: "Documents", path: filepath.Join(home, "Documents"), sensitive: true},
		{name: "Desktop", path: filepath.Join(home, "Desktop"), sensitive: true},
		{name: "Downloads", path: filepath.Join(home, "Downloads"), sensitive: true},
		{name: "Pictures", path: filepath.Join(home, "Pictures"), sensitive: true},
		{name: "Music", path: filepath.Join(home, "Music"), sensitive: true},
		{name: "Movies", path: filepath.Join(home, "Movies"), sensitive: true},
		{name: "iCloud Drive", path: filepath.Join(home, "Library", "Mobile Documents"), sensitive: true},
		{name: "CloudStorage", path: filepath.Join(home, "Library", "CloudStorage"), sensitive: true},
		{name: "Keychains", path: filepath.Join(home, "Library", "Keychains"), sensitive: true},
		{name: "Application Support", path: filepath.Join(home, "Library", "Application Support"), sensitive: true},
	}
}

func (a *HomebrewAdapter) cacheBoundary(installation Installation, installations []Installation, home string) (State, string, []string) {
	root := installation.CacheRoot
	if home == "" {
		return StateUnsupported, "", []string{"home directory unresolved; protected roots cannot be verified"}
	}
	if !filepath.IsAbs(root) {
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
	if filepath.Dir(canonical) == string(filepath.Separator) {
		return StateUnsupported, canonical, []string{"cache root is a top-level system directory"}
	}
	if reason := cacheScope(canonical, home, a.verifiedCacheRoots()); reason != "" {
		return StateUnsupported, canonical, []string{reason}
	}

	protected := append(protectedRootsFor(installation, installations), homeProtectedRoots(home)...)
	for _, item := range protected {
		if item.path == "" {
			continue
		}
		path, err := resolvedProtected(item.path)
		if err != nil {
			return StateUnsupported, canonical, []string{"protected root unresolved: " + item.name + ": " + err.Error()}
		}
		if path == "" {
			continue
		}
		if canonical == path {
			return StateUnsupported, canonical, []string{"cache root equals " + item.name}
		}
		if within(canonical, path) {
			return StateUnsupported, canonical, []string{"cache root contains " + item.name + "; protected data would be in scope"}
		}
		if item.sensitive && within(path, canonical) {
			return StateUnsupported, canonical, []string{"cache root is inside " + item.name}
		}
	}
	return StateDetected, canonical, nil
}

func canonicalPath(path string) string {
	if path == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

func unverifiedPreview() PreviewCapability {
	return PreviewCapability{
		State:       PreviewUnknown,
		Command:     "brew cleanup --dry-run",
		SideEffects: "unverified: Homebrew source shows write guards for dry-run paths, but version-specific writes (locks, bootsnap, metadata) and future behavior are not proven absent",
		Reason:      "not executed in this phase; preview output never authorizes removal and discovery must stay zero-mutation",
		Environment: commandEnvironment,
	}
}

func (a *HomebrewAdapter) propose(installation Installation, scan cacheScan) []CleanupProposal {
	proposals := make([]CleanupProposal, 0, len(scan.Entries))
	global := proposeBlockers(installation, scan)
	for _, entry := range scan.Entries {
		rule, operation, risk, preconditions, blocked := entryPolicy(entry, global)
		candidateID := rule + "-" + stableID(HomebrewAdapterID, installation.Prefix, entry.RelPath)
		proposalID := "prop-" + stableID(HomebrewAdapterID, installation.Prefix, entry.RelPath, string(operation), string(risk))
		reclaim := reclaimFor(entry)
		classification := "not a recognized Homebrew download artifact"
		classificationSource := "lstat"
		if entry.Kind == kindArtifact {
			classification = "recognized Homebrew download artifact"
			classificationSource = "filename pattern"
		} else if entry.Kind == kindSymlink || entry.Kind == kindLock || entry.Kind == kindIncomplete {
			classification = "preserved " + string(entry.Kind) + "; never a removal candidate"
		}
		evidence := []Evidence{
			{Key: "cache_root", Value: scan.Root, Source: "brew --cache"},
			{Key: "relative_path", Value: entry.RelPath, Source: "inventory"},
			{Key: "classification", Value: classification, Source: classificationSource},
			{Key: "file_type", Value: entry.FileType, Source: "lstat"},
			{Key: "link_count", Value: strconv.FormatUint(entry.LinkCount, 10), Source: "lstat"},
			{Key: "brew_version", Value: installation.Version, Source: "brew --version"},
			{Key: "native_preview", Value: string(PreviewUnknown), Source: "adapter capability"},
		}
		if entry.LinkTarget != "" {
			evidence = append(evidence, Evidence{Key: "symlink_target", Value: entry.LinkTarget, Source: "readlink"})
		}
		proposals = append(proposals, CleanupProposal{
			ProposalID:             proposalID,
			AdapterID:              HomebrewAdapterID,
			AdapterVersion:         HomebrewAdapterVersion,
			CandidateID:            candidateID,
			RuleID:                 rule,
			OperationType:          operation,
			Target:                 TargetIdentity{Path: entry.AbsPath, RelativePath: entry.RelPath, Device: entry.Device, Inode: entry.Inode, FileType: entry.FileType, LinkTarget: entry.LinkTarget},
			ObservedAllocatedBytes: entry.Allocated,
			Reclaim:                reclaim,
			Risk:                   risk,
			Preconditions:          preconditions,
			PreconditionsVerified:  false,
			VerificationState:      VerificationUnverified,
			Evidence:               evidence,
			BlockedReason:          blocked,
			ExecutionAllowed:       false,
		})
	}
	return proposals
}

// buildCacheInventory derives the executor-eligible inventory of one verified
// cache root. Only completed, single-link, content-addressed downloads directly
// under downloads/ become targets; every other non-directory child of downloads/
// is blocked with a reason. Directories are never removal candidates.
func buildCacheInventory(installation Installation, scan cacheScan) *CacheInventory {
	inventory := &CacheInventory{
		Root:               installation.CacheRoot,
		CanonicalRoot:      installation.CacheCanonicalRoot,
		Device:             scan.RootDevice,
		Inode:              scan.RootInode,
		State:              scan.State,
		ActiveTransactions: scan.ActiveTransactions,
		Targets:            []CacheTarget{},
		Directories:        []CacheDirectory{},
		Blocked:            []CacheBlocked{},
	}
	directories := make(map[string]CacheDirectory)
	for _, entry := range scan.Entries {
		parts := strings.Split(entry.RelPath, "/")
		if len(parts) != 2 || parts[0] != "downloads" {
			continue
		}
		if IsHomebrewCacheArtifactPath(entry.RelPath) && entry.Kind == kindArtifact &&
			entry.FileType == "regular" && entry.LinkCount == 1 {
			inventory.Targets = append(inventory.Targets, CacheTarget{
				Path:            entry.AbsPath,
				RelativePath:    entry.RelPath,
				Device:          entry.Device,
				Inode:           entry.Inode,
				ParentDevice:    entry.ParentDevice,
				ParentInode:     entry.ParentInode,
				LinkCount:       entry.LinkCount,
				Size:            entry.Size,
				Allocated:       entry.Allocated,
				ModTimeUnixNano: entry.ModTimeUnixNano,
				FileType:        entry.FileType,
			})
			directories["downloads"] = CacheDirectory{
				Path:         filepath.Join(scan.Root, "downloads"),
				RelativePath: "downloads",
				Device:       entry.ParentDevice,
				Inode:        entry.ParentInode,
			}
			continue
		}
		inventory.Blocked = append(inventory.Blocked, CacheBlocked{
			Path: entry.AbsPath, RelativePath: entry.RelPath, Reason: cacheInventoryBlockReason(entry),
		})
	}
	for _, directory := range directories {
		inventory.Directories = append(inventory.Directories, directory)
	}
	return inventory
}

func cacheInventoryBlockReason(entry cacheEntry) string {
	switch {
	case entry.Kind == kindIncomplete:
		return "incomplete download; transfer may be active"
	case entry.Kind == kindLock:
		return "lock file; transaction metadata preserved"
	case entry.Kind == kindSymlink && entry.LinkEscapes:
		return "symlink escapes the canonical cache root; never followed or removed"
	case entry.Kind == kindSymlink:
		return "symlink; never followed or removed"
	case entry.LinkCount > 1:
		return "multiply-linked file; alias ownership unresolved"
	case entry.FileType != "regular":
		return "not a regular downloaded artifact"
	default:
		return "not a completed content-addressed download artifact"
	}
}

// HomebrewProcess is one running Homebrew process.
type HomebrewProcess struct {
	PID     int    `json:"pid"`
	Command string `json:"command"`
}

// DetectHomebrewProcesses lists running Homebrew processes. A failed probe
// returns an error so callers fail closed instead of assuming inactivity.
func DetectHomebrewProcesses(ctx context.Context) ([]HomebrewProcess, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/bin/ps", "-axo", "pid=,args=").Output()
	if err != nil {
		return nil, fmt.Errorf("Homebrew process probe failed: %w", err)
	}
	return parseHomebrewProcesses(string(out), os.Getpid()), nil
}

func parseHomebrewProcesses(output string, self int) []HomebrewProcess {
	var processes []HomebrewProcess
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
		if !isHomebrewCommand(command) {
			continue
		}
		if len(command) > 160 {
			command = command[:160] + "..."
		}
		processes = append(processes, HomebrewProcess{PID: pid, Command: command})
	}
	return processes
}

// isHomebrewCommand matches the brew entry point and the Ruby implementation it
// execs, including renamed prefix copies.
func isHomebrewCommand(command string) bool {
	if strings.Contains(command, "/Library/Homebrew/brew.rb") {
		return true
	}
	return strings.Contains(command, "/bin/brew ") || strings.HasSuffix(command, "/bin/brew")
}

// DetectHomebrewActivity reports whether any Homebrew process is running.
func DetectHomebrewActivity(ctx context.Context) (bool, error) {
	processes, err := DetectHomebrewProcesses(ctx)
	if err != nil {
		return false, err
	}
	return len(processes) > 0, nil
}

// VerifiedHomebrewCacheRoots rediscovers supported installations and returns
// their verified canonical cache roots. The executor uses it to prove a plan
// root is still a Homebrew cache root.
func VerifiedHomebrewCacheRoots(ctx context.Context) ([]string, error) {
	report := NewHomebrewAdapter(Options{}).Scan(ctx)
	var roots []string
	for _, installation := range report.Installations {
		if installation.State != StateDetected || installation.CacheState != StateDetected {
			continue
		}
		roots = appendIfMissing(roots, installation.CacheCanonicalRoot)
	}
	if len(roots) == 0 {
		return nil, errors.New("no supported Homebrew installation reports a verified cache root")
	}
	return roots, nil
}

func proposeBlockers(installation Installation, scan cacheScan) []string {
	blockers := []string{"read-only phase: execution is not authorized"}
	if installation.State != StateDetected {
		blockers = append(blockers, "installation state is "+string(installation.State))
	}
	if installation.CacheState != StateDetected {
		blockers = append(blockers, "cache state is "+string(installation.CacheState))
	}
	if scan.State != StateDetected {
		blockers = append(blockers, "inventory state is "+string(scan.State))
	}
	if scan.ActiveTransactions {
		blockers = append(blockers, "active package transaction evidence present")
	}
	for _, blocker := range installation.Blockers {
		blockers = append(blockers, blocker)
	}
	return blockers
}

func entryPolicy(entry cacheEntry, global []string) (string, OperationType, RiskClass, []string, string) {
	base := append([]string{}, global...)
	switch entry.Kind {
	case kindArtifact:
		preconditions := []string{
			"cache root canonical boundary revalidated",
			"target is a regular downloaded artifact",
			"filename evidence revalidated; identity, provenance and content unverified",
			"no package transaction holds the target",
			"target inode, device and path unchanged at execution",
			"native preview semantics independently verified",
		}
		if entry.LinkCount > 1 {
			base = append(base, "target is multiply-linked; shared extents and alias ownership unresolved")
		}
		return ruleCacheArtifact, OperationRemoveCacheArtifact, RiskCacheArtifact, preconditions, strings.Join(base, "; ")
	case kindIncomplete:
		base = append(base, "incomplete download may belong to an active transaction")
		return ruleIncompleteDownload, OperationNone, RiskIncompleteDownload,
			[]string{"download is not in progress"}, strings.Join(base, "; ")
	case kindLock:
		base = append(base, "lock file retained; lock activity cannot be verified without acquiring it")
		return ruleCacheLock, OperationNone, RiskLock,
			[]string{"no process holds the lock"}, strings.Join(base, "; ")
	case kindSymlink:
		if entry.LinkEscapes {
			base = append(base, "symlink target escapes the canonical cache root")
		} else {
			base = append(base, "symlink target is not followed")
		}
		return ruleCacheSymlink, OperationNone, RiskSymlink,
			[]string{"symlink target verified inside the canonical cache root"}, strings.Join(base, "; ")
	default:
		base = append(base, "unknown object type is never a cleanup candidate")
		return ruleCacheUnknown, OperationNone, RiskUnknown,
			[]string{"object type identified and verified"}, strings.Join(base, "; ")
	}
}

func reclaimFor(entry cacheEntry) ReclaimEstimate {
	if entry.Kind != kindArtifact || entry.LinkCount > 1 {
		basis := "not a regular cache artifact"
		if entry.LinkCount > 1 {
			basis = "multiply-linked file; shared extents and alias ownership unresolved"
		}
		return ReclaimEstimate{State: "unknown", Basis: basis}
	}
	zero := uint64(0)
	max := entry.Allocated
	return ReclaimEstimate{
		State:    "estimated",
		MinBytes: &zero,
		MaxBytes: &max,
		Basis:    "observed st_blocks*512 upper bound; free-space delta, clones and snapshot retention unverified",
	}
}

func aggregateState(installations []Installation, scans []cacheScan) State {
	allUnsupported, allAmbiguous := true, true
	partial, unknown, detected := false, false, false
	for index, installation := range installations {
		if installation.State != StateUnsupported {
			allUnsupported = false
		}
		if installation.State != StateAmbiguous {
			allAmbiguous = false
		}
		switch installation.State {
		case StateDetected:
			detected = true
		case StateUnknown:
			unknown = true
		default:
			partial = true
		}
		if index < len(scans) {
			if scans[index].State == StatePartial || scans[index].State == StateUnknown {
				partial = true
			}
		}
		switch installation.CacheState {
		case StateUnknown:
			unknown = true
		case StateUnsupported, StateAmbiguous, StatePartial:
			partial = true
		}
	}
	switch {
	case allUnsupported:
		return StateUnsupported
	case allAmbiguous:
		return StateAmbiguous
	case unknown:
		return StateUnknown
	case partial:
		return StatePartial
	case detected:
		return StateDetected
	default:
		return StateUnknown
	}
}

func appendIfMissing(values []string, value string) []string {
	if value == "" {
		return values
	}
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}
