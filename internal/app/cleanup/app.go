package cleanup

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/tiroq/macdiag/internal/runner"
)

const (
	LevelSafe       = "safe"
	LevelDev        = "dev"
	LevelAggressive = "aggressive"
)

var (
	// ErrLegacyMutationDisabled is returned whenever a caller requests legacy
	// cleanup mutation. Removal stays unreachable until a reviewed execution
	// policy, authorization step and audit trail exist.
	ErrLegacyMutationDisabled = errors.New("legacy cleanup mutation is disabled")
	// ErrReadOnlySelection rejects level or component selectors in read-only
	// analysis instead of silently ignoring them.
	ErrReadOnlySelection = errors.New("cleanup selection is not allowed in read-only mode")
)

// Options configures clean/analyze runs.
type Options struct {
	Level        string
	DryRun       bool
	SkipConfirm  bool
	AnalyzeOnly  bool
	AnalyzeJSON  bool
	NoColor      bool
	Output       io.Writer
	Input        io.Reader
	Stderr       io.Writer
	DoDocker     bool
	DoOllama     bool
	DoXcode      bool
	DoHomebrew   bool
	DoSystem     bool
	DoChrome     bool
	DoDevCaches  bool
	HasLevel     bool
	HasComponent bool
	// Runner overrides command execution for tests; nil uses the OS runner.
	Runner runner.Runner
}

type componentMeasurement struct {
	Component string
	Before    int64
	After     int64
}

type app struct {
	opts         Options
	r            runner.Runner
	measurements []componentMeasurement
	colorReset   string
	colorBold    string
	colorBlue    string
	colorGreen   string
	colorYellow  string
	colorRed     string
}

// Run executes read-only analysis. Legacy cleanup mutation fails closed until a
// reviewed execution policy exists; every level/component request is rejected
// before any external command or filesystem mutation can run.
func Run(ctx context.Context, opts Options) error {
	opts = normalizeOptions(opts)

	if opts.Output == nil {
		opts.Output = os.Stdout
	}
	if opts.Stderr == nil {
		opts.Stderr = os.Stderr
	}
	if opts.Input == nil {
		opts.Input = os.Stdin
	}
	r := opts.Runner
	if r == nil {
		r = runner.New()
	}
	a := &app{opts: opts, r: r}
	a.initColors()

	if opts.AnalyzeOnly {
		if err := validateReadOnlyOptions(opts); err != nil {
			return err
		}
		if opts.AnalyzeJSON {
			return a.analyzeDiskJSON(ctx)
		}
		a.section("Disk Usage Analysis")
		a.analyzeDiskText(ctx)
		return nil
	}

	return ErrLegacyMutationDisabled
}

func validateReadOnlyOptions(opts Options) error {
	if opts.Level != "" && opts.Level != LevelSafe {
		return fmt.Errorf("%w: level %q", ErrReadOnlySelection, opts.Level)
	}
	if opts.HasLevel || opts.HasComponent || opts.DryRun || opts.SkipConfirm ||
		opts.DoDocker || opts.DoOllama || opts.DoXcode || opts.DoHomebrew ||
		opts.DoSystem || opts.DoChrome || opts.DoDevCaches {
		return ErrReadOnlySelection
	}
	return nil
}

func (a *app) initColors() {
	if a.opts.NoColor {
		return
	}
	a.colorReset = "\033[0m"
	a.colorBold = "\033[1m"
	a.colorBlue = "\033[34m"
	a.colorGreen = "\033[32m"
	a.colorYellow = "\033[33m"
	a.colorRed = "\033[31m"
}

func (a *app) section(title string) {
	a.printf("\n%s%s=====================================================================%s\n", a.colorBold, a.colorBlue, a.colorReset)
	a.printf("%s%s%s\n", a.colorBold, title, a.colorReset)
	a.printf("%s%s=====================================================================%s\n", a.colorBold, a.colorBlue, a.colorReset)
}

func (a *app) logInfo(msg string, args ...any) {
	a.printf("%s[INFO]%s %s\n", a.colorBlue, a.colorReset, fmt.Sprintf(msg, args...))
}

func (a *app) logSuccess(msg string, args ...any) {
	a.printf("%s[OK]%s %s\n", a.colorGreen, a.colorReset, fmt.Sprintf(msg, args...))
}

func (a *app) logWarn(msg string, args ...any) {
	a.printf("%s[WARN]%s %s\n", a.colorYellow, a.colorReset, fmt.Sprintf(msg, args...))
}

func (a *app) logError(msg string, args ...any) {
	fmt.Fprintf(a.opts.Stderr, "%s[ERROR]%s %s\n", a.colorRed, a.colorReset, fmt.Sprintf(msg, args...))
}

func (a *app) printf(format string, args ...any) {
	fmt.Fprintf(a.opts.Output, format, args...)
}

func commandExists(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func (a *app) runCommand(ctx context.Context, name string, args ...string) {
	if a.opts.DryRun {
		a.logInfo("(dry-run) %s %s", name, strings.Join(args, " "))
		return
	}
	_, _ = a.r.Run(ctx, name, args...)
}

func (a *app) runCommandCapture(ctx context.Context, name string, args ...string) string {
	out, err := a.r.Run(ctx, name, args...)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func (a *app) printCommand(ctx context.Context, name string, args ...string) {
	out, err := a.r.Run(ctx, name, args...)
	if err != nil {
		return
	}
	a.printf("%s", strings.TrimSpace(string(out)))
	a.printf("\n")
}

func (a *app) removePath(path string) {
	if _, err := os.Stat(path); err != nil {
		return
	}
	if a.opts.DryRun {
		a.logInfo("(dry-run) rm -rf %q", path)
		return
	}
	_ = os.RemoveAll(path)
}

func (a *app) removeContents(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	if a.opts.DryRun {
		a.logInfo("(dry-run) rm -rf %q/*", dir)
		return
	}
	for _, entry := range entries {
		_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
	}
}

func dirSizeBytes(path string) int64 {
	var size int64
	_ = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		size += info.Size()
		return nil
	})
	return size
}

func humanSize(bytes int64) string {
	if bytes <= 0 {
		return "0B"
	}
	if bytes < 1024 {
		return fmt.Sprintf("%dB", bytes)
	}
	units := []string{"K", "M", "G", "T"}
	value := float64(bytes)
	for _, unit := range units {
		value = value / 1024.0
		if value < 1024.0 {
			return fmt.Sprintf("%.1f%s", value, unit)
		}
	}
	return fmt.Sprintf("%.1fP", value/1024.0)
}

func (a *app) recordMeasurement(component string, before, after int64) {
	a.measurements = append(a.measurements, componentMeasurement{Component: component, Before: before, After: after})
}

func (a *app) confirmAggressive() (bool, error) {
	if a.opts.DryRun || a.opts.SkipConfirm {
		return true, nil
	}
	if !isTerminal(a.opts.Input) {
		return false, fmt.Errorf("aggressive cleanup requires --yes in non-interactive mode")
	}
	a.section("Aggressive Cleanup Confirmation")
	a.printf("This will remove:\n")
	a.printf("  - all Docker containers, images, and volumes\n")
	a.printf("  - all Ollama models\n")
	a.printf("  - rebuildable developer dependency caches\n")
	a.printf("  - Xcode generated data\n\n")
	a.printf("Continue? [y/N] ")

	scanner := bufio.NewScanner(a.opts.Input)
	if !scanner.Scan() {
		return false, scanner.Err()
	}
	v := strings.TrimSpace(scanner.Text())
	return v == "y" || v == "Y", nil
}

func isTerminal(in io.Reader) bool {
	f, ok := in.(*os.File)
	if !ok {
		return false
	}
	stat, err := f.Stat()
	if err != nil {
		return false
	}
	return (stat.Mode() & os.ModeCharDevice) != 0
}

// Legacy mutation implementations below are retained for a future reviewed
// executor. Run never dispatches them while ErrLegacyMutationDisabled is in
// force. Re-wiring any of them requires an execution policy, an explicit
// authorization step, an audit trail and protected-path enforcement.

func (a *app) cleanupDocker(ctx context.Context) {
	if !commandExists("docker") {
		return
	}
	if !a.opts.DryRun {
		if _, err := a.r.Run(ctx, "docker", "info"); err != nil {
			a.logWarn("Docker daemon not running; skipping Docker cleanup")
			return
		}
	}

	a.section("Docker Cleanup")
	before := a.runCommandCapture(ctx, "sh", "-c", "docker system df 2>/dev/null | tail -1 | awk '{print $1}'")
	if before != "" {
		a.logInfo("Docker usage before: %s", before)
	}

	if a.opts.Level == LevelSafe {
		a.logInfo("Pruning unused containers...")
		a.runCommand(ctx, "docker", "container", "prune", "-f")
		a.logInfo("Pruning dangling images...")
		a.runCommand(ctx, "docker", "image", "prune", "-f")
		a.logInfo("Pruning unused networks...")
		a.runCommand(ctx, "docker", "network", "prune", "-f")
		a.logInfo("Pruning build cache...")
		a.runCommand(ctx, "docker", "builder", "prune", "-f")
	} else {
		a.logInfo("Stopping containers...")
		a.runCommand(ctx, "sh", "-c", "docker ps -aq 2>/dev/null | xargs -r docker stop 2>/dev/null || true")
		a.logInfo("Removing all containers...")
		a.runCommand(ctx, "sh", "-c", "docker ps -aq 2>/dev/null | xargs -r docker rm -f 2>/dev/null || true")
		a.logInfo("Removing all images...")
		a.runCommand(ctx, "sh", "-c", "docker images -aq 2>/dev/null | xargs -r docker rmi -f 2>/dev/null || true")
		a.logInfo("Removing volumes...")
		a.runCommand(ctx, "docker", "volume", "prune", "-af")
		a.logInfo("Removing unused networks...")
		a.runCommand(ctx, "docker", "network", "prune", "-f")
		a.logInfo("Pruning all build cache...")
		a.runCommand(ctx, "docker", "builder", "prune", "-af")
	}
	after := a.runCommandCapture(ctx, "sh", "-c", "docker system df 2>/dev/null | tail -1 | awk '{print $1}'")
	if after != "" {
		a.logSuccess("Docker cleanup complete. Usage after: %s", after)
	} else {
		a.logSuccess("Docker cleanup complete")
	}
}

func (a *app) cleanupOllama(ctx context.Context) {
	if !commandExists("ollama") {
		return
	}
	a.section("Ollama Cleanup")
	if a.opts.Level == LevelSafe {
		a.logWarn("Safe mode: preserving Ollama models; only cleaning caches")
		return
	}

	a.logInfo("Installed Ollama models:")
	a.printCommand(ctx, "ollama", "list")
	list := a.runCommandCapture(ctx, "ollama", "list")
	lines := strings.Split(list, "\n")
	for i, line := range lines {
		if i == 0 {
			continue
		}
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) == 0 {
			continue
		}
		model := fields[0]
		a.logInfo("  Removing: %s", model)
		a.runCommand(ctx, "ollama", "rm", model)
	}

	a.logInfo("Clearing Ollama blob storage...")
	a.removeContents(filepath.Join(os.Getenv("HOME"), ".ollama/models"))
	a.logSuccess("Ollama cleanup complete (models preserved in ~/.ollama config)")
}

func (a *app) cleanupHomebrew(ctx context.Context) {
	if !commandExists("brew") {
		return
	}
	a.section("Homebrew Cleanup")
	cache := a.runCommandCapture(ctx, "brew", "--cache")
	before := dirSizeBytes(cache)
	a.logInfo("Running brew cleanup...")
	a.runCommand(ctx, "brew", "cleanup", "--prune=all")
	if cache != "" {
		a.logInfo("Clearing cache directory...")
		a.removeContents(cache)
	}
	after := dirSizeBytes(cache)
	a.recordMeasurement("Homebrew", before, after)
	a.logSuccess("Homebrew cleanup complete")
}

func (a *app) cleanupChrome(ctx context.Context) {
	a.section("Chrome Cleanup")
	chromeDir := filepath.Join(os.Getenv("HOME"), "Library/Application Support/Google/Chrome")
	if _, err := os.Stat(chromeDir); err != nil {
		a.logWarn("Chrome not found")
		return
	}
	before := dirSizeBytes(chromeDir)
	if commandExists("pgrep") {
		if _, err := a.r.Run(ctx, "pgrep", "-x", "Google Chrome"); err == nil {
			a.logInfo("Quitting Chrome...")
			a.runCommand(ctx, "osascript", "-e", `quit app "Google Chrome"`)
			if !a.opts.DryRun {
				for tries := 0; tries < 3; tries++ {
					if _, err := a.r.Run(ctx, "pgrep", "-x", "Google Chrome"); err != nil {
						break
					}
					time.Sleep(time.Second)
				}
			}
		}
	}
	a.logInfo("Removing safe caches...")
	a.removeContents(filepath.Join(chromeDir, "Cache"))
	a.removeContents(filepath.Join(chromeDir, "Code Cache"))
	a.removeContents(filepath.Join(chromeDir, "GPUCache"))
	a.removeContents(filepath.Join(chromeDir, "DawnCache"))
	a.removeContents(filepath.Join(chromeDir, "GraphiteDawnCache"))
	a.removeContents(filepath.Join(chromeDir, "GrShaderCache"))
	a.removeContents(filepath.Join(chromeDir, "ShaderCache"))
	a.removePath(filepath.Join(os.Getenv("HOME"), "Library/Application Support/Google/GoogleUpdater/crx_cache"))
	a.removePath(filepath.Join(os.Getenv("HOME"), "Library/Application Support/Google/DriveFS/cef_cache"))
	a.removePath(filepath.Join(os.Getenv("HOME"), "Library/Application Support/Google/DriveFS/Logs"))
	if a.opts.Level != LevelSafe {
		a.logInfo("Removing ML models (aggressive mode)...")
		a.removePath(filepath.Join(chromeDir, "OptGuideOnDeviceModel"))
		a.removePath(filepath.Join(chromeDir, "OptGuideOnDeviceClassifierModel"))
		a.removePath(filepath.Join(chromeDir, "optimization_guide_model_store"))
	}
	after := dirSizeBytes(chromeDir)
	a.recordMeasurement("Chrome", before, after)
	a.logSuccess("Chrome cleanup complete")
}

func (a *app) cleanupXcode(ctx context.Context) {
	a.section("Xcode Cleanup")
	derivedData := filepath.Join(os.Getenv("HOME"), "Library/Developer/Xcode/DerivedData")
	before := dirSizeBytes(derivedData)
	a.logInfo("Clearing DerivedData...")
	a.removeContents(derivedData)
	a.logInfo("Clearing iOS DeviceSupport...")
	a.removeContents(filepath.Join(os.Getenv("HOME"), "Library/Developer/Xcode/iOS DeviceSupport"))
	if commandExists("xcrun") {
		a.logInfo("Deleting unavailable simulators...")
		a.runCommand(ctx, "xcrun", "simctl", "delete", "unavailable")
	}
	a.logInfo("Clearing CoreSimulator caches...")
	a.removeContents(filepath.Join(os.Getenv("HOME"), "Library/Developer/CoreSimulator/Caches"))
	a.logWarn("Xcode Archives were NOT removed (may be valuable)")
	after := dirSizeBytes(derivedData)
	a.recordMeasurement("Xcode", before, after)
	a.logSuccess("Xcode cleanup complete")
}

func (a *app) cleanupDevCaches(ctx context.Context) {
	a.section("Developer Caches")
	a.logInfo("Python caches...")
	if commandExists("pip3") {
		a.runCommand(ctx, "pip3", "cache", "purge")
	}
	if commandExists("uv") {
		a.runCommand(ctx, "uv", "cache", "clean")
	}
	a.removePath(filepath.Join(os.Getenv("HOME"), "Library/Caches/pip"))
	a.removePath(filepath.Join(os.Getenv("HOME"), ".cache/pip"))
	a.removePath(filepath.Join(os.Getenv("HOME"), ".cache/uv"))

	a.logInfo("npm caches...")
	a.checkAndFixNpmOwnership(ctx)
	if commandExists("npm") {
		a.runCommand(ctx, "npm", "cache", "clean", "--force")
	}
	a.removePath(filepath.Join(os.Getenv("HOME"), ".npm-cache"))
	a.removeContents(filepath.Join(os.Getenv("HOME"), ".npm/_cacache"))

	a.logInfo("Node package managers...")
	if commandExists("yarn") {
		a.runCommand(ctx, "yarn", "cache", "clean")
	}
	if commandExists("pnpm") {
		a.runCommand(ctx, "pnpm", "store", "prune")
	}
	a.removePath(filepath.Join(os.Getenv("HOME"), "Library/Caches/Yarn"))

	a.logInfo("Go...")
	if commandExists("go") {
		a.runCommand(ctx, "go", "clean", "-cache")
		a.runCommand(ctx, "go", "clean", "-testcache")
		a.runCommand(ctx, "go", "clean", "-fuzzcache")
		if a.opts.Level != LevelSafe {
			a.logWarn("Cleaning Go module cache (will require re-download)")
			a.runCommand(ctx, "go", "clean", "-modcache")
		}
	}

	a.logInfo("Rust/Cargo...")
	if a.opts.Level != LevelSafe {
		a.removePath(filepath.Join(os.Getenv("HOME"), ".cargo/registry/cache"))
		a.removePath(filepath.Join(os.Getenv("HOME"), ".cargo/git/db"))
	}

	a.logInfo("Gradle...")
	if a.opts.Level != LevelSafe {
		a.removePath(filepath.Join(os.Getenv("HOME"), ".gradle/caches"))
		a.removePath(filepath.Join(os.Getenv("HOME"), ".gradle/daemon"))
	}

	if a.opts.Level != LevelSafe {
		a.logInfo("Playwright browser caches...")
		a.removePath(filepath.Join(os.Getenv("HOME"), "Library/Caches/ms-playwright"))
		a.removePath(filepath.Join(os.Getenv("HOME"), "Library/Caches/ms-playwright-go"))
	}

	a.logInfo("AI/ML framework caches...")
	a.cleanupHuggingFaceCache()
	a.removePath(filepath.Join(os.Getenv("HOME"), ".cache/torch"))
	a.removePath(filepath.Join(os.Getenv("HOME"), ".cache/transformers"))

	if a.opts.Level != LevelSafe {
		a.logInfo("Pre-commit framework...")
		a.removePath(filepath.Join(os.Getenv("HOME"), ".cache/pre-commit"))
	}
	a.logSuccess("Developer caches cleanup complete")
}

func (a *app) checkAndFixNpmOwnership(ctx context.Context) {
	npmDir := filepath.Join(os.Getenv("HOME"), ".npm")
	if _, err := os.Stat(npmDir); err != nil {
		return
	}

	uid := os.Getuid()
	gid := os.Getgid()
	findCmd := fmt.Sprintf("find %q ! -uid %d 2>/dev/null | head -1", npmDir, uid)
	badFile := a.runCommandCapture(ctx, "sh", "-c", findCmd)
	if badFile == "" {
		return
	}

	a.logWarn("npm cache has files not owned by you (may be root-owned)")
	a.logInfo("Example file: %s", badFile)

	if !isTerminal(a.opts.Input) {
		return
	}

	a.logInfo("Attempting to fix npm ownership in %s...", npmDir)
	if a.opts.DryRun {
		a.logInfo("(dry-run) chown -R %d:%d %q", uid, gid, npmDir)
		return
	}

	owner := fmt.Sprintf("%d:%d", uid, gid)
	if _, err := a.r.Run(ctx, "chown", "-R", owner, npmDir); err != nil {
		a.logError("Could not fix npm ownership (may need Full Disk Access)")
		return
	}
	a.logSuccess("npm ownership fixed")
}

func (a *app) cleanupHuggingFaceCache() {
	hfDir := filepath.Join(os.Getenv("HOME"), ".cache/huggingface")
	hubDir := filepath.Join(hfDir, "hub")

	if _, err := os.Stat(hfDir); err != nil {
		return
	}

	hubEntries, err := os.ReadDir(hubDir)
	if err != nil {
		// Keep cache untouched when hub layout cannot be inspected.
		a.logWarn("Could not inspect HuggingFace hub cache; leaving it untouched")
		return
	}

	preservedHandyModel := false
	for _, entry := range hubEntries {
		name := entry.Name()
		if strings.HasPrefix(name, "models--handy") {
			preservedHandyModel = true
			a.logInfo("Preserving Handy HuggingFace model cache: %s", filepath.Join(hubDir, name))
			continue
		}
		a.removePath(filepath.Join(hubDir, name))
	}

	if !preservedHandyModel {
		a.removePath(hfDir)
		return
	}

	topEntries, err := os.ReadDir(hfDir)
	if err != nil {
		return
	}
	for _, entry := range topEntries {
		if entry.Name() == "hub" {
			continue
		}
		a.removePath(filepath.Join(hfDir, entry.Name()))
	}
}

func (a *app) cleanupSystem(ctx context.Context) {
	a.section("macOS System Caches")
	a.logInfo("Old logs...")
	a.removeContents(filepath.Join(os.Getenv("HOME"), "Library/Logs"))
	a.logInfo("Trash...")
	a.removeContents(filepath.Join(os.Getenv("HOME"), ".Trash"))
	a.logInfo("QuickLook cache...")
	if commandExists("qlmanage") {
		a.runCommand(ctx, "qlmanage", "-r", "cache")
	}
	a.logWarn("Did NOT delete ~/Library/Caches/* (some apps may fail)")
	a.logSuccess("System cleanup complete")
}

func (a *app) analyzeDiskText(ctx context.Context) {
	a.printf("\nData volume:\n")
	a.printCommand(ctx, "sh", "-c", "df -h /System/Volumes/Data | tail -1")

	a.printf("\nTop 15 directories in home:\n")
	a.printCommand(ctx, "sh", "-c", `du -hd 1 "$HOME" 2>/dev/null | sort -hr | head -15 | while read -r size dir; do printf '%-12s %s\n' "$size" "$(basename "$dir")"; done`)

	a.printf("\nLargest dirs in ~/Library:\n")
	a.printCommand(ctx, "sh", "-c", `du -hd 2 "$HOME/Library" 2>/dev/null | sort -hr | head -10 | while read -r size dir; do printf '%-12s %s\n' "$size" "$(basename "$dir")"; done`)

	a.printf("\nLargest dirs in ~/Library/Application Support:\n")
	a.printCommand(ctx, "sh", "-c", `du -hd 1 "$HOME/Library/Application Support" 2>/dev/null | sort -hr | head -10 | while read -r size dir; do printf '%-12s %s\n' "$size" "$(basename "$dir")"; done`)

	a.printf("\nLargest dirs in ~/Library/Caches:\n")
	a.printCommand(ctx, "sh", "-c", `du -hd 1 "$HOME/Library/Caches" 2>/dev/null | sort -hr | head -10 | while read -r size dir; do printf '%-12s %s\n' "$size" "$(basename "$dir")"; done`)

	a.printf("\nFiles > 1GB in home:\n")
	a.printCommand(ctx, "sh", "-c", `find "$HOME" -maxdepth 3 -size +1G -type f 2>/dev/null | head -20 | while read -r file; do ls -lh "$file" | awk '{print $5, $9}'; done`)

	a.printf("\nAI model files (*.gguf, *.safetensors) > 500MB:\n")
	a.printCommand(ctx, "sh", "-c", `find "$HOME" -maxdepth 3 \( -name "*.gguf" -o -name "*.safetensors" \) -size +500M 2>/dev/null | head -20 | while read -r file; do ls -lh "$file" | awk '{print $5, $9}'; done`)

	if commandExists("docker") {
		if _, err := a.r.Run(ctx, "docker", "info"); err == nil {
			a.printf("\nDocker usage:\n")
			a.printCommand(ctx, "docker", "system", "df")
		}
	}

	if commandExists("ollama") {
		a.printf("\nOllama models:\n")
		a.printCommand(ctx, "ollama", "list")
	}

	a.printf("\nPlatformIO (if present):\n")
	platformioPath := filepath.Join(os.Getenv("HOME"), ".platformio")
	if _, err := os.Stat(platformioPath); err == nil {
		a.printCommand(ctx, "du", "-sh", platformioPath)
	} else {
		a.printf("(not installed)\n")
	}

	a.printf("\nCopilot caches (if present):\n")
	copilotPath := filepath.Join(os.Getenv("HOME"), ".copilot")
	if _, err := os.Stat(copilotPath); err == nil {
		a.printCommand(ctx, "du", "-sh", copilotPath)
	}
}

type analyzeReport struct {
	GeneratedAt               string   `json:"generatedAt"`
	DataVolume                string   `json:"dataVolume"`
	TopHomeDirectories        []string `json:"topHomeDirectories"`
	LargestLibraryDirectories []string `json:"largestLibraryDirectories"`
	AppSupportDirectories     []string `json:"appSupportDirectories"`
	CacheDirectories          []string `json:"cacheDirectories"`
	LargeFiles                []string `json:"largeFiles"`
	LargeAIModelFiles         []string `json:"largeAiModelFiles"`
	DockerUsage               []string `json:"dockerUsage,omitempty"`
	OllamaModels              []string `json:"ollamaModels,omitempty"`
	PlatformIO                string   `json:"platformio"`
	CopilotCache              string   `json:"copilotCache,omitempty"`
}

func (a *app) analyzeDiskJSON(ctx context.Context) error {
	report := analyzeReport{
		GeneratedAt:               time.Now().Format(time.RFC3339),
		DataVolume:                a.runCommandCapture(ctx, "sh", "-c", "df -h /System/Volumes/Data | tail -1"),
		TopHomeDirectories:        a.commandLines(ctx, "sh", "-c", `du -hd 1 "$HOME" 2>/dev/null | sort -hr | head -15`),
		LargestLibraryDirectories: a.commandLines(ctx, "sh", "-c", `du -hd 2 "$HOME/Library" 2>/dev/null | sort -hr | head -10`),
		AppSupportDirectories:     a.commandLines(ctx, "sh", "-c", `du -hd 1 "$HOME/Library/Application Support" 2>/dev/null | sort -hr | head -10`),
		CacheDirectories:          a.commandLines(ctx, "sh", "-c", `du -hd 1 "$HOME/Library/Caches" 2>/dev/null | sort -hr | head -10`),
		LargeFiles:                a.commandLines(ctx, "sh", "-c", `find "$HOME" -maxdepth 3 -size +1G -type f 2>/dev/null | head -20 | while read -r file; do ls -lh "$file" | awk '{print $5, $9}'; done`),
		LargeAIModelFiles:         a.commandLines(ctx, "sh", "-c", `find "$HOME" -maxdepth 3 \( -name "*.gguf" -o -name "*.safetensors" \) -size +500M 2>/dev/null | head -20 | while read -r file; do ls -lh "$file" | awk '{print $5, $9}'; done`),
		PlatformIO:                "(not installed)",
	}

	if commandExists("docker") {
		if _, err := a.r.Run(ctx, "docker", "info"); err == nil {
			report.DockerUsage = a.commandLines(ctx, "docker", "system", "df")
		}
	}

	if commandExists("ollama") {
		report.OllamaModels = a.commandLines(ctx, "ollama", "list")
	}

	platformioPath := filepath.Join(os.Getenv("HOME"), ".platformio")
	if _, err := os.Stat(platformioPath); err == nil {
		v := a.runCommandCapture(ctx, "du", "-sh", platformioPath)
		if v != "" {
			report.PlatformIO = v
		}
	}

	copilotPath := filepath.Join(os.Getenv("HOME"), ".copilot")
	if _, err := os.Stat(copilotPath); err == nil {
		report.CopilotCache = a.runCommandCapture(ctx, "du", "-sh", copilotPath)
	}

	enc := json.NewEncoder(a.opts.Output)
	enc.SetIndent("", "  ")
	return enc.Encode(report)
}

func (a *app) commandLines(ctx context.Context, name string, args ...string) []string {
	out := a.runCommandCapture(ctx, name, args...)
	if out == "" {
		return nil
	}
	raw := strings.Split(out, "\n")
	lines := make([]string, 0, len(raw))
	for _, line := range raw {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		lines = append(lines, line)
	}
	return lines
}

func normalizeOptions(opts Options) Options {
	if opts.Level == "" {
		opts.Level = LevelSafe
	}
	return opts
}

func (a *app) printSummary(ctx context.Context) {
	a.section("Cleanup Summary")
	a.printf("Component       Before      After       Reclaimed\n")
	a.printf("----------------------------------------------------\n")
	var totalBefore int64
	var totalAfter int64
	var totalReclaimed int64

	sort.Slice(a.measurements, func(i, j int) bool {
		return a.measurements[i].Component < a.measurements[j].Component
	})

	for _, m := range a.measurements {
		reclaimed := m.Before - m.After
		if reclaimed < 0 {
			reclaimed = 0
		}
		a.printf("%-15s %-11s %-11s %s\n", m.Component, humanSize(m.Before), humanSize(m.After), humanSize(reclaimed))
		totalBefore += m.Before
		totalAfter += m.After
		totalReclaimed += reclaimed
	}
	a.printf("----------------------------------------------------\n")
	a.printf("%-15s %-11s %-11s %s\n", "Total", humanSize(totalBefore), humanSize(totalAfter), humanSize(totalReclaimed))

	a.printf("\nSystem storage:\n")
	a.printCommand(ctx, "sh", "-c", "df -h /System/Volumes/Data | tail -1")
}

// ParseLevel validates and maps level flags.
func ParseLevel(level string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "", LevelSafe:
		return LevelSafe, nil
	case LevelDev:
		return LevelDev, nil
	case LevelAggressive, "all":
		return LevelAggressive, nil
	default:
		return "", fmt.Errorf("invalid cleanup level: %s", strconv.Quote(level))
	}
}
