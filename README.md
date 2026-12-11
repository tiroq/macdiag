# macdiag

macdiag is a macOS-focused diagnostic CLI and terminal UI for investigating common performance problems such as memory pressure, disk exhaustion, heavy CPU consumers, Spotlight indexing, thermal limits, and battery-related issues.

It collects native system metrics, evaluates them against built-in rules, and presents the results either as a live terminal dashboard, a one-shot snapshot, or an exported session report.

## Why This Exists

When a Mac feels slow, the signal is usually spread across several tools: `top`, `vm_stat`, `iostat`, `pmset`, `ps`, `df`, and others. macdiag pulls those signals together into one workflow so you can:

- inspect the machine live in a terminal UI
- grab a single diagnostic snapshot
- record a session over time for later review
- export a shareable report in Markdown or JSON

## Current Capabilities

macdiag currently provides six user-facing workflows:

- `live`: real-time terminal UI with rolling system status and findings
- `snapshot`: one sample with a human-readable summary or JSON output
- `record`: time-bounded sampling session written to disk and summarized on completion
- `export`: render a recorded session as Markdown or JSON
- `clean`: read-only storage discovery and disk-space analysis (legacy cleanup mutation is disabled)
- `analyze`: read-only disk-space analysis, or `--deep` APFS discovery

The built-in analyzer currently detects:

- elevated or critical memory pressure
- low or critically low free disk space
- Spotlight indexing using excessive CPU
- a single process consuming unusually high CPU
- thermal throttling or very high CPU temperature
- unusually high disk I/O throughput
- low battery or heavily worn battery

## Requirements

- macOS
- Go 1.24+
- Standard macOS command-line utilities available on the host, including `top`, `ps`, `vm_stat`, `df`, `iostat`, `pmset`, `mdutil`, `sysctl`, `sw_vers`, and `system_profiler`

Notes:

- Some collectors are best-effort. If a command is unavailable or blocked, macdiag still returns partial results where possible.
- Thermal metrics may be more limited on some machines depending on what the underlying system commands expose.

## Build

```bash
make build
```

The compiled binary is written to `bin/macdiag`.

To build and install it globally so you can call it directly as `macdiag`:

```bash
just install
```

This runs the build step and copies the binary into the standard macOS CLI path for your architecture (`/opt/homebrew/bin` on Apple Silicon, `/usr/local/bin` on Intel). If your system requires elevated permissions for that directory, run it with `sudo`.

You can also run it directly with Go:

```bash
go run ./cmd/macdiag --help
```

## Quick Start

Show the available commands:

```bash
macdiag --help
```

If you installed it globally from the repo, you can also run the built binary directly:

```bash
./bin/macdiag --help
```

Start the live terminal monitor:

```bash
./bin/macdiag live
```

![live](assets/live.png)

Use a custom refresh interval:

```bash
./bin/macdiag live --interval 1s
```

Take a one-time snapshot:

```bash
./bin/macdiag snapshot
```

Emit a machine-readable snapshot:

```bash
./bin/macdiag snapshot --json
```

Record a timed session and print a summary at the end:

```bash
./bin/macdiag record --duration 2m --interval 5s
```

Record and immediately export a Markdown report:

```bash
./bin/macdiag record --duration 2m --interval 5s --export session.md
```

Export the latest recorded session:

```bash
./bin/macdiag export
```

Export a specific session as JSON:

```bash
./bin/macdiag export --session 20260904-120000 --format json --output report.json
```

Analyze disk usage without deleting files:

```bash
./bin/macdiag clean --analyze
```

Analyze disk usage as JSON:

```bash
./bin/macdiag clean --analyze --json
```

Use the dedicated analyze alias:

```bash
./bin/macdiag analyze
```

Use the dedicated analyze alias with JSON:

```bash
./bin/macdiag analyze --json
```

Inspect storage safely (default `clean` is read-only):

```bash
./bin/macdiag clean
./bin/macdiag clean --plan
```

Read-only native product proposals (non-executable):

```bash
./bin/macdiag clean --proposals
./bin/macdiag clean --proposals --product pip
./bin/macdiag clean --proposals --product chrome
./bin/macdiag clean --proposals --product vscode
./bin/macdiag clean --proposals --product homebrew
./bin/macdiag clean --proposals --json
```

Plan and apply a bounded pip wheel-cache cleanup. Planning writes an immutable
plan; applying requires revalidation and the exact plan ID:

```bash
./bin/macdiag clean --plan --product pip
./bin/macdiag clean --apply plan-0123456789abcdef --confirm plan-0123456789abcdef
```

Only `<pip cache>/wheels/<h[:2]>/<h[2:4]>/<h[4:6]>/<h[6:]>/*.whl` files that
installed pip itself lists are removed. HTTP cache, `origin.json`,
environments, installed packages and configuration are preserved. An empty
verified inventory is a `no_eligible_targets` no-op: no plan is saved and no
Apply command is printed.

Plan and apply a bounded Chrome generated-cache cleanup the same way:

```bash
./bin/macdiag clean --plan --product chrome
./bin/macdiag clean --apply plan-0123456789abcdef --confirm plan-0123456789abcdef
```

Only generated cache entry files (`<16 hex>_<stream>`) inside
`~/Library/Caches/Google/Chrome/<profile>/Cache/Cache_Data` and
`Code Cache/{js,wasm}` are eligible. Chrome must not be running: the executor
re-checks for any Chrome process or helper before removal and at each batch
boundary once at least 250 ms of the run have elapsed, stops the remaining work
when one appears (or when the check cannot be made), and never quits or signals
the browser. Cookies, passwords, history, bookmarks, IndexedDB, Local Storage,
Service Workers, extensions, profiles, AI models, `GPUCache`, `Storage`,
`image_cache`, cache index files and Application Support data are preserved.
The Chromium cache index is left in place; it is rebuilt from the remaining
entry files on the next browser start.
Removal is batched, so per-target cost is constant instead of re-reading the
cache leaf before every unlink: a full profile with ~110k eligible entries is a
bounded run of tens of seconds rather than a quadratic one.

Plan and apply a bounded VS Code generated-cache cleanup the same way:

```bash
./bin/macdiag clean --plan --product vscode
./bin/macdiag clean --apply plan-0123456789abcdef --confirm plan-0123456789abcdef
```

Only generated code-cache entries (`CachedData/<40 hex commit>/chrome/js|wasm/
<16 hex>_<stream>`) and upstream-named cached VSIX downloads directly under
`CachedExtensionVSIXs` are eligible. Signature archives (`.sigzip`), temporary
and in-flight downloads, `.trash`, cache indexes, settings, keybindings,
snippets, profiles, workspace/global storage, installed extensions, extension
credentials, local history, backups, recovery state, AI models, updater caches
and project files are preserved. VS Code must not be running: the executor
re-checks for any editor process or helper before removal and at each batch
boundary once at least 250 ms of the run have elapsed, stops on a running editor
or a failed probe, and never quits or signals it.

Discovery, planning and execution share one path predicate, so a forged plan
naming a preserved object (for example a platform-suffixed `.sigzip` or a
dot-prefixed temporary download) is rejected before any removal.

Plan and apply a bounded Homebrew download-cache cleanup the same way:

```bash
./bin/macdiag clean --plan --product homebrew
./bin/macdiag clean --apply plan-0123456789abcdef --confirm plan-0123456789abcdef
```

Only completed, content-addressed downloaded artifacts directly under
`$(brew --cache)/downloads/` (`<64 hex sha256>--<name>` with a `.tar.gz`,
`.tar.xz`, `.tar.bz2`, `.tbz`, `.zip`, `.dmg` or `.pkg` extension) are eligible.
Cellar and Caskroom content, installed packages, repositories and taps,
configuration, `Cask/` reference links, formula source (`.rb`), extensionless
downloads, in-flight `.incomplete` transfers, locks, directories and every
unknown object are preserved. Planning requires exactly one verified Homebrew
cache root; multiple distinct roots are rejected rather than merged. Homebrew
must not be running: the executor re-probes for any `brew`/`brew.rb` process
before removal and at each batch boundary once at least 250 ms of the run have
elapsed, stops on activity or a failed probe, and never runs `brew cleanup`,
`autoremove`, `upgrade`, `uninstall` or any other brew command. Removing a cask
download leaves its `Cask/` reference dangling until Homebrew recreates or
prunes it; macdiag preserves the reference and does not repair it.

Cleanup reporting is compact by default and bounded on large inventories:
`--verbose` prints every path, `--json` emits one machine-readable document for
plans and applies, and every apply writes a durable, non-clobbering JSON
execution report under `~/Library/Application Support/macdiag/reports` (or
`$MACDIAG_STATE_DIR/reports`) and prints its path.

Read-only disk usage analysis:

```bash
./bin/macdiag clean --analyze
./bin/macdiag clean --analyze --json
```

Deeper APFS and candidate discovery:

```bash
./bin/macdiag analyze --deep
./bin/macdiag analyze --deep --json
```

## Cleanup Safety

Legacy cleanup execution stays disabled while a reviewed execution policy is
designed. This is enforced in code, not by a confirmation prompt.

- `macdiag clean` performs read-only storage discovery, not legacy cleanup.
- `clean --plan` without `--product`, `clean --proposals`, `clean --analyze` and
  `analyze` remain read-only.
- `clean --plan --product pip|chrome|vscode|homebrew` writes a bounded,
  expiring,
  digest-protected plan and deletes nothing.
- `clean --apply <plan-id> --confirm <plan-id>` is the only mutation path. It
  revalidates digest, expiry, cache boundary, target identities, hardlinks,
  symlinks, transient markers and concurrent activity before removing verified
  cache files. For Chrome and VS Code it also refuses while any browser or
  editor process exists; for Homebrew while any brew process exists. Every
  attempt writes a durable execution report.
- `analyze --deep` is unchanged.
- `--safe`, `--dev`, `--aggressive`, `--all`, `--docker`, `--ollama`,
  `--chrome`, `--brew`, `--xcode`, `--system`, `--yes` and `--dry-run` return
  explicit errors. They are not silently ignored.
- Direct `cleanup.Run` mutation requests also fail closed. No environment
  variable, configuration file or noninteractive invocation bypasses the gate.

Protected data includes user documents and repositories, Docker volumes and
persistent databases, active containers and application state, AI agent
sessions/history/credentials, local models and datasets, Python and Conda
environments, browser site storage, cloud-synchronized data, Trash contents,
system-managed snapshots and swap, and unknown filesystem objects.

Discovery and path classification alone do not make deletion safe. Cleanup
mutation exists only through the immutable-plan path described above and stays
disabled for every legacy selector. Native proposals remain non-executable. See
[docs/cleanup-safety.md](docs/cleanup-safety.md) for the policy and
[docs/native-adapters.md](docs/native-adapters.md) for the adapter and proposal
contract.

## Session Storage

Recorded sessions are stored under:

```text
~/.macdiag/sessions
```

Each session gets its own directory containing:

- `meta.json`: session metadata
- `samples.jsonl`: newline-delimited raw samples collected during the run

You can override the storage root with `--session-dir` on commands that work with recorded sessions.

## Output Model

macdiag gathers data from several sources in parallel and rolls the result into a single sample. That sample may include:

- host identity and OS version
- load average and top CPU processes
- memory pressure and swap usage
- root disk capacity and free space
- disk I/O throughput
- Spotlight and background indexing activity
- power source, battery percentage, and cycle count
- thermal hints and CPU temperature when available

Recorded sessions are summarized into:

- total sample count
- peak system load
- peak swap usage
- peak CPU process
- minimum free disk percentage
- deduplicated findings with severity, confidence, evidence, and recommendations

## Development

Run the test suite:

```bash
make test
```

Run static checks:

```bash
make lint
```

## Potential Next Steps

The current codebase already covers the core collection, rule evaluation, session recording, and export pipeline. The following features would be reasonable next additions:

1. Configurable rule thresholds so teams can tune alert sensitivity for disk, CPU, memory, and battery conditions.
2. Historical session comparison to answer questions like "what changed since yesterday" or "which session was worse".
3. Additional diagnostic rules for network pressure, login items, runaway launch agents, and external disk bottlenecks.
4. Session replay inside the TUI so recorded data can be inspected without exporting it first.
5. Richer exports such as HTML reports, CSV summaries, or redacted support bundles.
6. Optional continuous background capture with rotation for intermittent problems that are hard to reproduce on demand.
7. Machine-readable exit codes for CI, fleet checks, or scripted health gates.
8. Rule configuration files and named profiles such as developer workstation, laptop-on-battery, or build machine.
9. Simple trend charts in the TUI for load, swap, disk usage, and battery drain over time.
10. Privacy controls for redacting hostnames, usernames, and process names during export.

## Project Shape

- `cmd/macdiag`: main entry point
- `internal/cli`: Cobra command definitions
- `internal/collector`: native macOS metric collectors
- `internal/parser`: parsers for command output
- `internal/analyzer`: rule engine and session rollups
- `internal/app`: workflow implementations for live, snapshot, record, and export
- `internal/export`: Markdown and JSON report writers
- `internal/store`: session persistence helpers
- `internal/tui`: rendering helpers for terminal output

## Status

This project already has working collection, parsing, analysis, persistence, tests, and export primitives. The README roadmap above is intentionally separated from the implemented feature set so future work can be tracked without overstating what exists today.
