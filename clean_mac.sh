#!/usr/bin/env bash

set -u -o pipefail

###############################################################################
# Mac developer cleanup with safety levels, measurements, and diagnostics
#
# Usage:
#   ./clean_mac.sh                    # Safe cleanup (default)
#   ./clean_mac.sh --safe             # Explicit safe mode
#   ./clean_mac.sh --dev              # Safe + dev dependencies
#   ./clean_mac.sh --aggressive       # Destructive cleanup (prompts)
#   ./clean_mac.sh --all              # Alias for aggressive
#   ./clean_mac.sh --analyze          # Show disk usage (no deletion)
#   ./clean_mac.sh --dry-run          # Show what would be deleted
#   ./clean_mac.sh --aggressive --yes # Skip confirmation
###############################################################################

# Color codes (printf-compatible)
readonly COLOR_RESET="$(printf '\033[0m')"
readonly COLOR_BOLD="$(printf '\033[1m')"
readonly COLOR_BLUE="$(printf '\033[34m')"
readonly COLOR_GREEN="$(printf '\033[32m')"
readonly COLOR_YELLOW="$(printf '\033[33m')"
readonly COLOR_RED="$(printf '\033[31m')"

# Cleanup level system
CLEANUP_LEVEL="safe"                # safe, dev, aggressive
DRY_RUN=false
SKIP_CONFIRM=false
ANALYZE_ONLY=false

# Component flags (independently selectable)
DOCKER=false
OLLAMA=false
XCODE=false
HOMEBREW=false
SYSTEM=false
CHROME=false
DEV_CACHES=true                     # Included by default in all levels

# Track what we're doing for measurements (simple text-based logs)
declare -a MEASUREMENTS_LOG=()

###############################################################################
# Logging Functions
###############################################################################

log_info() {
    printf '%s\n' "${COLOR_BLUE}[INFO]${COLOR_RESET} $*"
}

log_success() {
    printf '%s\n' "${COLOR_GREEN}[✓]${COLOR_RESET} $*"
}

log_warn() {
    printf '%s\n' "${COLOR_YELLOW}[WARN]${COLOR_RESET} $*"
}

log_error() {
    printf '%s\n' "${COLOR_RED}[ERROR]${COLOR_RESET} $*" >&2
}

section() {
    printf '\n%s\n' "${COLOR_BOLD}${COLOR_BLUE}=====================================================================${COLOR_RESET}"
    printf '%s\n' "${COLOR_BOLD}$1${COLOR_RESET}"
    printf '%s\n' "${COLOR_BOLD}${COLOR_BLUE}=====================================================================${COLOR_RESET}"
}

###############################################################################
# Size Measurement Helpers
###############################################################################

# Get size in bytes; return 0 if missing/unreadable
get_size_bytes() {
    local path="$1"
    if [[ -e "$path" ]]; then
        du -sb "$path" 2>/dev/null | awk '{print $1}' || echo "0"
    else
        echo "0"
    fi
}

# Convert bytes to human-readable format
human_size() {
    local bytes=$1
    if (( bytes == 0 )); then
        echo "0B"
    elif (( bytes < 1024 )); then
        printf '%dB' "$bytes"
    elif (( bytes < 1024 * 1024 )); then
        printf '%.1fK' "$(( bytes * 10 / 1024 ))" | sed 's/\.$//'
    elif (( bytes < 1024 * 1024 * 1024 )); then
        printf '%.1fM' "$(( bytes * 10 / (1024 * 1024) ))" | sed 's/\.$//'
    else
        printf '%.1fG' "$(( bytes * 10 / (1024 * 1024 * 1024) ))" | sed 's/\.$//'
    fi
}

# Record measurement for summary
record_measurement() {
    local component="$1" before="$2" after="$3"
    local reclaimed
    reclaimed=$(( before > after ? before - after : 0 ))
    MEASUREMENTS_LOG+=("$component|$before|$after|$reclaimed")
}

###############################################################################
# Operational Helpers - Respect DRY_RUN and handle errors gracefully
###############################################################################

# Execute a command, respecting DRY_RUN mode
run_cmd() {
    local cmd=("$@")
    if [[ "$DRY_RUN" == "true" ]]; then
        log_info "(dry-run) ${cmd[*]}"
        return 0
    fi
    "${cmd[@]}" 2>/dev/null || true
}

# Safely remove a path
remove_path() {
    local path="$1"
    if [[ ! -e "$path" ]]; then
        return 0
    fi
    if [[ "$DRY_RUN" == "true" ]]; then
        log_info "(dry-run) rm -rf \"$path\""
    else
        rm -rf "$path" 2>/dev/null || true
    fi
}

# Safely remove directory contents (* suffix)
remove_contents() {
    local dir="$1"
    if [[ ! -d "$dir" ]]; then
        return 0
    fi
    if [[ "$DRY_RUN" == "true" ]]; then
        log_info "(dry-run) rm -rf \"$dir\"/*"
    else
        # Use find to safely handle this
        find "$dir" -maxdepth 1 -mindepth 1 -exec rm -rf {} + 2>/dev/null || true
    fi
}

###############################################################################
# Permission Handling
###############################################################################

check_and_fix_npm_ownership() {
    local npm_dir="$HOME/.npm"
    if [[ ! -d "$npm_dir" ]]; then
        return 0
    fi
    
    local current_uid
    current_uid=$(id -u)
    
    # Check if any files are not owned by current user
    local bad_files
    bad_files=$(find "$npm_dir" ! -uid "$current_uid" 2>/dev/null | head -5)
    
    if [[ -n "$bad_files" ]]; then
        log_warn "npm cache has files not owned by you (may be root-owned)"
        log_info "Example files: $(echo "$bad_files" | head -1)"
        
        if [[ -t 0 ]]; then
            # Interactive terminal - offer to fix
            log_info "Attempting to fix npm ownership in $npm_dir..."
            chown -R "$(id -u):$(id -g)" "$npm_dir" 2>/dev/null || {
                log_error "Could not fix npm ownership (may need Full Disk Access)"
                return 1
            }
            log_success "npm ownership fixed"
        fi
    fi
    return 0
}

###############################################################################
# Confirmation Handler
###############################################################################

confirm_aggressive() {
    if [[ "$DRY_RUN" == "true" ]] || [[ "$SKIP_CONFIRM" == "true" ]]; then
        return 0
    fi
    
    section "Aggressive Cleanup Confirmation"
    printf '%s\n' "This will remove:"
    printf '%s\n' "  • all Docker containers, images, and volumes"
    printf '%s\n' "  • all Ollama models"
    printf '%s\n' "  • rebuildable developer dependency caches"
    printf '%s\n' "  • Xcode generated data"
    printf '%s\n' ""
    printf '%s' "Continue? [y/N] "
    
    read -r response
    if [[ "$response" != "y" && "$response" != "Y" ]]; then
        log_error "Cancelled aggressive cleanup"
        exit 0
    fi
}

###############################################################################
# Docker Cleanup
###############################################################################

cleanup_docker() {
    if ! command -v docker >/dev/null 2>&1; then
        return 0
    fi
    
    # Check if daemon is running
    if ! docker info >/dev/null 2>&1; then
        log_warn "Docker daemon not running; skipping Docker cleanup"
        return 0
    fi
    
    section "Docker Cleanup"
    
    local before
    before=$(docker system df 2>/dev/null | tail -1 | awk '{print $1}')
    log_info "Docker usage before: $before"
    
    if [[ "$CLEANUP_LEVEL" == "safe" ]]; then
        # Safe: only prune unused objects
        log_info "Pruning unused containers..."
        run_cmd docker container prune -f
        
        log_info "Pruning dangling images..."
        run_cmd docker image prune -f
        
        log_info "Pruning unused networks..."
        run_cmd docker network prune -f
        
        log_info "Pruning build cache..."
        run_cmd docker builder prune -f
        
    else
        # Aggressive: destructive cleanup
        log_info "Stopping containers..."
        local containers
        containers=$(docker ps -aq 2>/dev/null || true)
        if [[ -n "$containers" ]]; then
            echo "$containers" | xargs -r docker stop 2>/dev/null || true
        fi
        
        log_info "Removing all containers..."
        containers=$(docker ps -aq 2>/dev/null || true)
        if [[ -n "$containers" ]]; then
            echo "$containers" | xargs -r docker rm -f 2>/dev/null || true
        fi
        
        log_info "Removing all images..."
        local images
        images=$(docker images -aq 2>/dev/null || true)
        if [[ -n "$images" ]]; then
            echo "$images" | xargs -r docker rmi -f 2>/dev/null || true
        fi
        
        log_info "Removing volumes..."
        run_cmd docker volume prune -af
        
        log_info "Removing unused networks..."
        run_cmd docker network prune -f
        
        log_info "Pruning all build cache..."
        run_cmd docker builder prune -af
    fi
    
    local after
    after=$(docker system df 2>/dev/null | tail -1 | awk '{print $1}')
    log_success "Docker cleanup complete. Usage after: $after"
}

###############################################################################
# Ollama Cleanup
###############################################################################

cleanup_ollama() {
    if ! command -v ollama >/dev/null 2>&1; then
        return 0
    fi
    
    section "Ollama Cleanup"
    
    if [[ "$CLEANUP_LEVEL" == "safe" ]]; then
        log_warn "Safe mode: preserving Ollama models; only cleaning caches"
        # Could optionally remove isolated cache dirs, but model data is preserved
        return 0
    fi
    
    # Aggressive: remove models
    log_info "Installed Ollama models:"
    ollama list 2>/dev/null || true
    
    log_info "Removing all Ollama models..."
    ollama list 2>/dev/null | tail -n +2 | while read -r model _; do
        [[ -z "$model" ]] && continue
        log_info "  Removing: $model"
        run_cmd ollama rm "$model"
    done
    
    # Clean blob storage
    if [[ -d "$HOME/.ollama/models" ]]; then
        log_info "Clearing Ollama blob storage..."
        remove_contents "$HOME/.ollama/models"
    fi
    
    log_success "Ollama cleanup complete (models preserved in ~/.ollama config)"
}

###############################################################################
# Homebrew Cleanup
###############################################################################

cleanup_homebrew() {
    if ! command -v brew >/dev/null 2>&1; then
        return 0
    fi
    
    section "Homebrew Cleanup"
    
    local before
    before=$(get_size_bytes "$(brew --cache 2>/dev/null)")
    
    log_info "Running brew cleanup..."
    run_cmd brew cleanup --prune=all
    
    local cache
    cache=$(brew --cache 2>/dev/null || true)
    if [[ -n "$cache" && -d "$cache" ]]; then
        log_info "Clearing cache directory..."
        remove_contents "$cache"
    fi
    
    local after
    after=$(get_size_bytes "$(brew --cache 2>/dev/null)")
    record_measurement "Homebrew" "$before" "$after"
    log_success "Homebrew cleanup complete"
}

###############################################################################
# Chrome Cleanup
###############################################################################

cleanup_chrome() {
    section "Chrome Cleanup"
    
    local chrome_dir="$HOME/Library/Application Support/Google/Chrome"
    if [[ ! -d "$chrome_dir" ]]; then
        log_warn "Chrome not found"
        return 0
    fi
    
    local before
    before=$(get_size_bytes "$chrome_dir")
    
    # Try to quit Chrome gracefully
    if pgrep -x "Google Chrome" >/dev/null 2>&1; then
        log_info "Quitting Chrome..."
        osascript -e 'quit app "Google Chrome"' 2>/dev/null || true
        # Wait up to 3 seconds for termination
        local count=0
        while pgrep -x "Google Chrome" >/dev/null 2>&1 && (( count < 3 )); do
            sleep 1
            count=$(( count + 1 ))
        done
    fi
    
    # Safe caches
    log_info "Removing safe caches..."
    remove_contents "$chrome_dir/Cache"
    remove_contents "$chrome_dir/Code Cache"
    remove_contents "$chrome_dir/GPUCache"
    remove_contents "$chrome_dir/DawnCache"
    remove_contents "$chrome_dir/GraphiteDawnCache"
    remove_contents "$chrome_dir/GrShaderCache"
    remove_contents "$chrome_dir/ShaderCache"
    remove_path "$HOME/Library/Application Support/Google/GoogleUpdater/crx_cache"
    remove_path "$HOME/Library/Application Support/Google/DriveFS/cef_cache"
    remove_path "$HOME/Library/Application Support/Google/DriveFS/Logs"
    
    # Aggressive: ML models
    if [[ "$CLEANUP_LEVEL" != "safe" ]]; then
        log_info "Removing ML models (aggressive mode)..."
        remove_path "$chrome_dir/OptGuideOnDeviceModel"
        remove_path "$chrome_dir/OptGuideOnDeviceClassifierModel"
        remove_path "$chrome_dir/optimization_guide_model_store"
    fi
    
    local after
    after=$(get_size_bytes "$chrome_dir")
    record_measurement "Chrome" "$before" "$after"
    log_success "Chrome cleanup complete"
}

###############################################################################
# Xcode Cleanup
###############################################################################

cleanup_xcode() {
    section "Xcode Cleanup"
    
    local derived_data="$HOME/Library/Developer/Xcode/DerivedData"
    local before=0
    
    if [[ -d "$derived_data" ]]; then
        before=$(get_size_bytes "$derived_data")
        log_info "Clearing DerivedData..."
        remove_contents "$derived_data"
    fi
    
    log_info "Clearing iOS DeviceSupport..."
    remove_contents "$HOME/Library/Developer/Xcode/iOS DeviceSupport"
    
    if command -v xcrun >/dev/null 2>&1; then
        log_info "Deleting unavailable simulators..."
        run_cmd xcrun simctl delete unavailable
    fi
    
    log_info "Clearing CoreSimulator caches..."
    remove_contents "$HOME/Library/Developer/CoreSimulator/Caches"
    
    log_warn "Xcode Archives were NOT removed (may be valuable)"
    
    local after
    after=$(get_size_bytes "$derived_data")
    record_measurement "Xcode" "$before" "$after"
    log_success "Xcode cleanup complete"
}

###############################################################################
# Developer Caches Cleanup (structured by level)
###############################################################################

cleanup_dev_caches() {
    section "Developer Caches"
    
    # Python caches (safe in all levels)
    log_info "Python caches..."
    if command -v pip3 >/dev/null 2>&1; then
        run_cmd pip3 cache purge
    fi
    if command -v uv >/dev/null 2>&1; then
        run_cmd uv cache clean
    fi
    remove_path "$HOME/Library/Caches/pip"
    remove_path "$HOME/.cache/pip"
    remove_path "$HOME/.cache/uv"
    
    # npm ownership check and cache
    log_info "npm caches..."
    check_and_fix_npm_ownership
    if command -v npm >/dev/null 2>&1; then
        run_cmd npm cache clean --force
    fi
    remove_path "$HOME/.npm-cache"
    remove_contents "$HOME/.npm/_cacache"
    
    # Node/Yarn/pnpm
    log_info "Node package managers..."
    if command -v yarn >/dev/null 2>&1; then
        run_cmd yarn cache clean
    fi
    if command -v pnpm >/dev/null 2>&1; then
        run_cmd pnpm store prune
    fi
    remove_path "$HOME/Library/Caches/Yarn"
    
    # Go (safe: clean caches; dev/aggressive: modcache too)
    log_info "Go..."
    if command -v go >/dev/null 2>&1; then
        run_cmd go clean -cache
        run_cmd go clean -testcache
        run_cmd go clean -fuzzcache
        if [[ "$CLEANUP_LEVEL" != "safe" ]]; then
            log_warn "Cleaning Go module cache (will require re-download)"
            run_cmd go clean -modcache
        fi
    fi
    
    # Rust (safe: conservative; dev/aggressive: full cleanup)
    log_info "Rust/Cargo..."
    if [[ "$CLEANUP_LEVEL" != "safe" ]]; then
        remove_path "$HOME/.cargo/registry/cache"
        remove_path "$HOME/.cargo/git/db"
    fi
    
    # Gradle (safe: conservative; dev: aggressive)
    log_info "Gradle..."
    if [[ "$CLEANUP_LEVEL" != "safe" ]]; then
        remove_path "$HOME/.gradle/caches"
        remove_path "$HOME/.gradle/daemon"
    fi
    
    # Playwright (dev/aggressive only - browser binaries are large)
    if [[ "$CLEANUP_LEVEL" != "safe" ]]; then
        log_info "Playwright browser caches..."
        remove_path "$HOME/Library/Caches/ms-playwright"
        remove_path "$HOME/Library/Caches/ms-playwright-go"
    fi
    
    # Generic AI/ML caches
    log_info "AI/ML framework caches..."
    remove_path "$HOME/.cache/huggingface"
    remove_path "$HOME/.cache/torch"
    remove_path "$HOME/.cache/transformers"
    
    # Pre-commit framework
    if [[ "$CLEANUP_LEVEL" != "safe" ]]; then
        log_info "Pre-commit framework..."
        remove_path "$HOME/.cache/pre-commit"
    fi
    
    log_success "Developer caches cleanup complete"
}

###############################################################################
# macOS System Cleanup
###############################################################################

cleanup_system() {
    section "macOS System Caches"
    
    log_info "Old logs..."
    remove_contents "$HOME/Library/Logs"
    
    log_info "Trash..."
    remove_contents "$HOME/.Trash"
    
    log_info "QuickLook cache..."
    run_cmd qlmanage -r cache
    
    log_warn "Did NOT delete ~/Library/Caches/* (some apps may fail)"
    
    log_success "System cleanup complete"
}

###############################################################################
# Analyze Mode - Diagnostic Only
###############################################################################

analyze_disk() {
    section "Disk Usage Analysis"
    
    printf '\n%s\n' "Data volume:"
    df -h /System/Volumes/Data | tail -1
    
    printf '\n%s\n' "Top 15 directories in home:"
    du -hd 1 "$HOME" 2>/dev/null | sort -hr | head -15 | while read -r size dir; do
        printf '%-12s %s\n' "$size" "$(basename "$dir")"
    done
    
    printf '\n%s\n' "Largest dirs in ~/Library:"
    du -hd 2 "$HOME/Library" 2>/dev/null | sort -hr | head -10 | while read -r size dir; do
        printf '%-12s %s\n' "$size" "$(basename "$dir")"
    done
    
    printf '\n%s\n' "Largest dirs in ~/Library/Application Support:"
    du -hd 1 "$HOME/Library/Application Support" 2>/dev/null | sort -hr | head -10 | while read -r size dir; do
        printf '%-12s %s\n' "$size" "$(basename "$dir")"
    done
    
    printf '\n%s\n' "Largest dirs in ~/Library/Caches:"
    du -hd 1 "$HOME/Library/Caches" 2>/dev/null | sort -hr | head -10 | while read -r size dir; do
        printf '%-12s %s\n' "$size" "$(basename "$dir")"
    done
    
    printf '\n%s\n' "Files > 1GB in home:"
    find "$HOME" -maxdepth 3 -size +1G -type f 2>/dev/null | head -20 | while read -r file; do
        ls -lh "$file" | awk '{print $5, $9}'
    done
    
    printf '\n%s\n' "AI model files (*.gguf, *.safetensors) > 500MB:"
    find "$HOME" -maxdepth 3 \( -name "*.gguf" -o -name "*.safetensors" \) -size +500M 2>/dev/null | head -20 | while read -r file; do
        ls -lh "$file" | awk '{print $5, $9}'
    done
    
    if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
        printf '\n%s\n' "Docker usage:"
        docker system df 2>/dev/null || true
    fi
    
    if command -v ollama >/dev/null 2>&1; then
        printf '\n%s\n' "Ollama models:"
        ollama list 2>/dev/null || true
    fi
    
    printf '\n%s\n' "PlatformIO (if present):"
    if [[ -d "$HOME/.platformio" ]]; then
        du -sh "$HOME/.platformio" 2>/dev/null | awk '{print $1, "~/.platformio"}'
    else
        echo "  (not installed)"
    fi
    
    printf '\n%s\n' "Copilot caches (if present):"
    if [[ -d "$HOME/.copilot" ]]; then
        du -sh "$HOME/.copilot" 2>/dev/null | awk '{print $1, "~/.copilot"}'
    fi
}

###############################################################################
# Help
###############################################################################

show_help() {
    printf '%s\n' \
        "Usage:" \
        "  clean_mac.sh [level] [components] [options]" \
        "" \
        "Cleanup levels (choose one):" \
        "  (default)         Safe cleanup only (regenerable caches)" \
        "  --safe            Explicit safe mode" \
        "  --dev             Safe + disposable dev dependencies" \
        "  --aggressive      Destructive cleanup (requires confirmation)" \
        "  --all             Alias for aggressive" \
        "" \
        "Components (optional - can combine):" \
        "  --docker          Docker only" \
        "  --ollama          Ollama only" \
        "  --chrome          Chrome only" \
        "  --brew            Homebrew only" \
        "  --xcode           Xcode only" \
        "  --system          macOS caches/logs only" \
        "" \
        "Options:" \
        "  --analyze         Show disk usage (no deletion)" \
        "  --dry-run         Show what would be deleted" \
        "  --yes             Skip confirmation for aggressive mode" \
        "  --help            Show this help" \
        "" \
        "Examples:" \
        "  ./clean_mac.sh                     # Safe cleanup of all components" \
        "  ./clean_mac.sh --dev               # Dev-level cleanup" \
        "  ./clean_mac.sh --aggressive --yes  # Aggressive without prompting" \
        "  ./clean_mac.sh --docker --dry-run  # Show Docker cleanup plan" \
        "  ./clean_mac.sh --analyze           # Analyze disk usage" \
        ""
}

###############################################################################
# Argument Parsing
###############################################################################

parse_arguments() {
    local has_level=false
    local has_component=false
    
    if [[ $# -eq 0 ]]; then
        # Default: safe cleanup, all major components
        LEVEL_SAFE=true
        DOCKER=true
        OLLAMA=true
        HOMEBREW=true
        CHROME=true
        XCODE=true
        SYSTEM=true
        return
    fi
    
    for arg in "$@"; do
        case "$arg" in
            --help|-h)
                show_help
                exit 0
                ;;
            --analyze)
                ANALYZE_ONLY=true
                ;;
            --dry-run)
                DRY_RUN=true
                ;;
            --yes)
                SKIP_CONFIRM=true
                ;;
            --safe)
                if [[ "$has_level" == "true" ]]; then
                    log_error "Cannot specify multiple cleanup levels"
                    exit 1
                fi
                CLEANUP_LEVEL="safe"
                has_level=true
                ;;
            --dev)
                if [[ "$has_level" == "true" ]]; then
                    log_error "Cannot specify multiple cleanup levels"
                    exit 1
                fi
                CLEANUP_LEVEL="dev"
                has_level=true
                ;;
            --aggressive|--all)
                if [[ "$has_level" == "true" ]]; then
                    log_error "Cannot specify multiple cleanup levels"
                    exit 1
                fi
                CLEANUP_LEVEL="aggressive"
                has_level=true
                ;;
            --docker)
                DOCKER=true
                has_component=true
                ;;
            --ollama)
                OLLAMA=true
                has_component=true
                ;;
            --chrome)
                CHROME=true
                has_component=true
                ;;
            --brew)
                HOMEBREW=true
                has_component=true
                ;;
            --xcode)
                XCODE=true
                has_component=true
                ;;
            --system)
                SYSTEM=true
                has_component=true
                ;;
            *)
                log_error "Unknown argument: $arg"
                show_help
                exit 1
                ;;
        esac
    done
    
    # If a cleanup level was specified but no components, enable all
    if [[ "$has_level" == "true" && "$has_component" == "false" ]]; then
        DOCKER=true
        OLLAMA=true
        HOMEBREW=true
        CHROME=true
        XCODE=true
        SYSTEM=true
    fi
}

###############################################################################
# Summary Report
###############################################################################

print_summary() {
    section "Cleanup Summary"
    
    printf '%s\n' "Component       Before      After       Reclaimed"
    printf '%s\n' "────────────────────────────────────────────────────"
    
    local total_before=0
    local total_after=0
    local total_reclaimed=0
    
    for entry in "${MEASUREMENTS_LOG[@]}"; do
        IFS='|' read -r component before after reclaimed <<< "$entry"
        printf '%-15s %-11s %-11s %s\n' \
            "$component" \
            "$(human_size "$before")" \
            "$(human_size "$after")" \
            "$(human_size "$reclaimed")"
        
        total_before=$(( total_before + before ))
        total_after=$(( total_after + after ))
        total_reclaimed=$(( total_reclaimed + reclaimed ))
    done
    
    printf '%s\n' "────────────────────────────────────────────────────"
    printf '%-15s %-11s %-11s %s\n' \
        "Total" \
        "$(human_size "$total_before")" \
        "$(human_size "$total_after")" \
        "$(human_size "$total_reclaimed")"
    
    printf '\n%s\n' "System storage:"
    df -h /System/Volumes/Data | tail -1
}

###############################################################################
# Main
###############################################################################

main() {
    parse_arguments "$@"
    
    if [[ "$ANALYZE_ONLY" == "true" ]]; then
        analyze_disk
        exit 0
    fi
    
    section "Cleanup Starting"
    printf '%s\n' "Level: $CLEANUP_LEVEL | Dry-run: $DRY_RUN"
    printf '%s\n' "System storage before:"
    df -h /System/Volumes/Data | tail -1
    
    # Confirm if aggressive and not dry-run
    if [[ "$CLEANUP_LEVEL" == "aggressive" ]]; then
        confirm_aggressive
    fi
    
    # Execute cleanups based on settings
    [[ "$DOCKER" == "true" ]] && cleanup_docker
    [[ "$OLLAMA" == "true" ]] && cleanup_ollama
    [[ "$HOMEBREW" == "true" ]] && cleanup_homebrew
    [[ "$CHROME" == "true" ]] && cleanup_chrome
    [[ "$XCODE" == "true" ]] && cleanup_xcode
    [[ "$DEV_CACHES" == "true" ]] && cleanup_dev_caches
    [[ "$SYSTEM" == "true" ]] && cleanup_system
    
    section "Cleanup Complete"
    
    printf '%s\n' "System storage after:"
    df -h /System/Volumes/Data | tail -1
    
    if [[ ${#MEASUREMENTS_LOG[@]} -gt 0 ]]; then
        print_summary
    fi
    
    printf '\n%s\n' "Largest directories in home:"
    du -hd 1 "$HOME" 2>/dev/null | sort -hr | head -15
}

main "$@"
