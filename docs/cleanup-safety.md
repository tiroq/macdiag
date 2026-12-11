# Cleanup safety policy (legacy execution disabled)

macdiag's legacy cleanup executor is disabled. `internal/app/cleanup.Run` now
supports read-only analysis only and returns `ErrLegacyMutationDisabled` for
every mutation request. The CLI rejects legacy levels, component selectors,
`--yes` and `--dry-run` before any command or filesystem operation can run.

## Why execution is disabled

The legacy implementation could dispatch high-impact operations without a
reviewed execution policy:

- recursive deletion of caches, logs, Trash and model directories
- Docker container/image/network/build-cache pruning, container stop/rm and
  `docker volume prune -af` at dev/aggressive levels
- `ollama rm` plus `~/.ollama/models` deletion
- Homebrew autoremove/cache cleanup and cache directory removal
- Chrome termination, cache deletion and aggressive model removal
- Xcode DerivedData/DeviceSupport/cache deletion and `simctl delete unavailable`
- `chown -R` on the npm directory
- broad Hugging Face hub deletion with only a narrow `models--handy` exception

Component selection was implicit, Docker volume deletion was level-dependent,
and no reviewed protected-path classification existed. A confirmation prompt is
not a safety boundary, so the gate is enforced in code.

## Supported read-only commands

| Command | Behavior |
|---|---|
| `macdiag clean` | Read-only storage discovery (same as `--plan`) |
| `macdiag clean --plan` | Read-only storage discovery |
| `macdiag clean --plan --json` | Machine-readable read-only discovery |
| `macdiag clean --proposals` | Read-only native product proposals (Homebrew, non-executable) |
| `macdiag clean --proposals --product pip` | Read-only pip wheel-cache proposals (non-executable) |
| `macdiag clean --proposals --product chrome` | Read-only Chrome generated-cache proposals (non-executable) |
| `macdiag clean --proposals --product vscode` | Read-only Microsoft Visual Studio Code cache proposals (non-executable) |
| `macdiag clean --proposals --product homebrew` | Same as the default Homebrew proposals |
| `macdiag clean --proposals --json` | Machine-readable read-only proposals |
| `macdiag clean --plan --product pip\|chrome\|vscode\|homebrew` | Write an immutable, expiring cache plan; deletes nothing |
| `macdiag clean --apply <plan-id> --confirm <plan-id>` | Revalidate and execute exactly that plan |
| `macdiag clean --analyze` | Read-only disk usage report |
| `macdiag clean --analyze --json` | Machine-readable read-only report |
| `macdiag analyze` | Read-only disk usage report |
| `macdiag analyze --deep` | Read-only APFS and candidate discovery (unchanged) |
| `macdiag analyze --deep --json` | Machine-readable deep discovery (unchanged) |

`clean --no-color` remains accepted for read-only output. `--json` requires
`--analyze`, `--plan`, `--proposals` or `--apply`. `--plan`, `--analyze`,
`--proposals` and `--apply` are mutually exclusive. `--product` accepts only
`pip`, `chrome`, `vscode` and `homebrew`; any other value is rejected. Unknown
options are rejected by the command parser.

## pip wheel-cache planning and execution (Phase 3.2)

Planning and execution cover pip wheel caches, Chrome generated caches,
Microsoft Visual Studio Code generated caches and Homebrew downloaded cache
artifacts. Repository, Cellar, tap and configuration data remain read-only.

`clean --proposals --product pip` detects Python interpreters with `python3 -m
pip`, records each interpreter's `sys.prefix`, `sys.base_prefix`, site-packages
and `pip cache dir`, and asks each installed pip for its own inventory with
`pip cache info` and `pip cache list --format=abspath`. Interpreters sharing a
cache root are reconciled into one deduplicated set; a native inventory that is
unsupported, unparsable or outside the verified layout makes the scan `unknown`
instead of guessing. The adapter then walks only `<cache>/wheels` with a bounded
metadata traversal for pip's nested layout
`<cache>/wheels/<h[:2]>/<h[2:4]>/<h[4:6]>/<h[6:]>/*.whl`. A wheel-shaped file
is a candidate only when pip's own inventory named that exact path. The
`http-v2` HTTP cache, `origin.json`, non-wheel files and unknown directories are
recorded as preserved and never inventoried as removable. Cache roots inside
Python prefixes, virtualenvs, Conda environments, Homebrew data or protected
home directories are rejected, as are symlinked roots, symlink ancestry,
multiple distinct cache roots, unreadable inventory and active transient
markers. Symlinks are never traversed; multiply-linked wheels are blocked rather
than counted.

`clean --plan --product pip` refuses partial, ambiguous or unsafe scans and
writes an owner-only plan under `~/Library/Application Support/macdiag/plans`
(or `$MACDIAG_STATE_DIR/plans`), schema 2 / policy 2. A plan contains schema and
policy versions, creation and expiration times, the canonical pip cache root and
its device/inode, exact target identities (device, inode, parent device/inode,
size, link count, modification time), every verified ancestor directory
(relative path, device, inode), verified preconditions, blocked operations, a
conditional `0..observed_st_blocks*512` estimate, and a SHA-256 integrity digest.
The plan ID is derived from that digest. Planning performs no deletion. Older
schema or policy plans are rejected at load.

A verified inventory with zero removable wheels is a `no_eligible_targets`
no-op: no plan is saved and no Apply command is printed. Partial, ambiguous or
unsupported discovery is an error, never an empty plan.

`clean --apply <plan-id> --confirm <plan-id>` rejects the whole operation unless
all of these hold:

- the plan file is a regular, owner-owned, non-group/other-writable file with a
  matching ID and integrity digest, inside its validity window;
- confirmation equals the exact plan ID (interactive users must type it);
- no pip process is detectable and no `.lock`, `.tmp`, `.part` or `.incomplete`
  marker exists under `wheels` or on any nested hash directory of a target;
- the cache root is still a configured pip cache root, canonical, with unchanged
  device and inode;
- every ancestor directory is still a real directory, not a symlink, with its
  planned device and inode; a replaced or symlinked ancestor rejects the plan;
- every target still has the planned regular-file identity, a single link and
  the expected parent directory identity; hardlinks, symlinks and replaced
  directories are rejected.

Removal uses `os.Root`-scoped `Remove` on individual nested
`wheels/<h[:2]>/.../<file>.whl` paths only. There is no shell, no recursive
directory deletion, no `pip cache purge`, and blocked or unplanned files are
never touched. A failure after preflight produces a partial report; failed
targets remain on disk. The plan is renamed to `*.executed` so it cannot be
replayed.

The report records planned, executed, skipped and failed operations, observed
allocation, available filesystem bytes before and after, and the actual signed
free-space delta. Deleted allocation is not equated with reclaimed space; the
delta can be zero or negative because of APFS snapshots, clones, purgeable
state and unrelated disk activity.

Residual limitation: identity checks and `os.Root` narrow but cannot eliminate
the final unlink race against a writer that controls the cache directory
itself. The cache owner can already delete these files; macdiag adds no
privilege. A plan's state directory is trusted as user-owned local state.

## Chrome generated-cache planning and execution

The Chrome path uses the same plan, confirmation and report contract with its
own policy (schema 2, policy 1). Eligible targets are only `<16 hex>_<stream>`
entry files directly inside `<profile>/Cache/Cache_Data`,
`<profile>/Code Cache/js` and `<profile>/Code Cache/wasm` below
`~/Library/Caches/Google/Chrome`. `index`, `index-dir`, `Storage`,
`image_cache`, `GPUCache`, `No_Vary_Search`, profiles, AI models and
`~/Library/Application Support/Google/Chrome` are never inventoried for
removal.

- Planning refuses while any Google Chrome process or helper is running, and a
  failed process probe is `unknown` rather than assumed idle.
- Applying repeats that check before preflight, again before the first
  removal, and at every batch boundary once at least 250 ms of the run have
  elapsed. A browser that appears, or a probe that fails, stops the run and
  reports the remaining targets as skipped (`partial`). Chrome is never
  signalled, quit or killed.
- Removal is bounded: ancestor and transient-marker revalidation runs once per
  batch of 256 targets and per directory instead of once per unlink, while each
  target's identity and parent are still revalidated immediately before its own
  removal. Per-target work is constant; the remaining superlinear term is one
  directory read per batch, 256× less than per-unlink revalidation. The apply
  budget is derived from the plan size, not a flat timeout.
- Chromium's SimpleCache index is intentionally left in place. It records the
  cache directory's modification time, so removing entry files makes it stale,
  and the next browser start rebuilds it by enumerating the remaining entries.
  A partially removed entry (only possible when a sibling stream is blocked)
  is a cache miss whose leftover file is evicted later. Verified against the
  Chromium sources and by cold-starting an isolated test profile.

Residual limitation: a browser that starts between two activity probes can
write cache files for up to 250 ms plus one batch before the run stops. Those
writes happen in a cache whose index is stale by then, which the next start
reconciles; no cache operation is atomic against a process that owns the
directory.

## VS Code generated-cache planning and execution

Microsoft Visual Studio Code uses the same plan and apply contract with its own
policy (schema 2, policy 1). The verified user-data root is
`~/Library/Application Support/Code`; the supported app is identified by the
bundle name `Code` and the bundle identifier `com.microsoft.VSCode`. Cursor,
Windsurf, VSCodium and Insiders are not detected.

Eligible targets are exactly the generated code-cache entries
`CachedData/<40 hex commit>/chrome/js|wasm/<16 hex>_<stream>` and upstream-named
cached extension VSIX downloads directly under `CachedExtensionVSIXs`. A single
predicate (`IsVSCodeCacheEntryPath`) is used by discovery, planning and
execution. It rejects signature archives (`.sigzip`), dot-prefixed in-flight
and temporary downloads, `.tmp`, `.part`, `.lock`, `.incomplete` names, cache
index files and every path outside those two shapes. Signature archives can
otherwise resemble a platform-suffixed VSIX name, so the exclusion is explicit
rather than incidental.

Discovery preserves, and planning never accepts: `User` settings, keybindings,
snippets, profiles, workspace and global storage, local history, backups,
open-editor recovery state, installed extensions and extension configuration
and credentials, AI models, updater and ShipIt caches, `.trash`, cache indexes
and project files. Unknown objects stay explicitly reported.

- Planning refuses while any Microsoft Visual Studio Code process or helper is
  running; a failed process probe is `unknown`, not idle.
- Applying re-proves the installation identity and the user-data root boundary,
  revalidates every ancestor and target identity, and re-probes activity before
  preflight, before the first removal, and at each batch boundary once at least
  250 ms of the run have elapsed. A running editor or a failed probe stops the
  remaining work and reports it as skipped. The editor is never quit, signalled
  or killed.
- Removal uses `os.Root`-scoped removal of individual generated cache files.
  No directory is recursively deleted, and no settings, extension or project
  data is touched.

Verified behavior reference: VS Code regenerates `CachedData` entries and
re-downloads cached VSIX archives on demand; removing these files is a cache
miss, not an extension uninstall. An isolated live cold-restart with disposable
user-data and extension directories is not run automatically by the test suite
because it requires an interactive GUI session; the unit and integration suites
use disposable fixtures and a real `.app` bundle only for identity metadata.

## Compact reporting and durable execution reports

Proposal, plan and execution output is compact by default: long path lists are
bounded to a sample and the summary reports counts and totals. `--verbose`
prints every path. `--json` prints exactly one machine-readable document, so an
apply never mixes a prompt or prose into JSON stdout; non-interactive
confirmation must use `--confirm`. Every apply attempt, including a rejected
one, writes a complete, owner-only JSON report to a new file under
`~/Library/Application Support/macdiag/reports` (relocatable with
`$MACDIAG_STATE_DIR`) and reports the path. Existing reports are never
overwritten.
## Homebrew downloaded-cache planning and execution (Phase 3.5)

Homebrew uses the same plan, confirmation and report contract with its own
policy (schema 2, policy 1). The supported root is the canonical `brew --cache`
root reported by a supported installation (Homebrew 4 or newer). Planning
requires exactly one verified root across all detected installations: a cache
root shared by several installations is inventoried once and planned once,
while multiple distinct roots are rejected because the immutable plan carries a
single root identity.

The installed Homebrew 7.0.19 implementation establishes the semantics:

- downloads live in `<cache>/downloads/<url sha256>--<safe basename>`, and
  completed artifacts are independent copies; installed software lives in the
  Cellar and does not reference them;
- an in-progress transfer is `<cached location>.incomplete`, and download locks
  live in Homebrew's `HOMEBREW_LOCKS` directory, not in the cache;
- formula references are top-level `<name>--<version>.<ext>` symlinks into
  `downloads/`, while cask references are `<cache>/Cask/<token>--<version>.<ext>`
  symlinks; Homebrew treats a broken reference as prunable and recreates it on
  the next download;
- `<url sha256>--<name>.rb` files are downloaded formula source, not package
  payloads, and `api`, `api-source`, `bootsnap`, `go_cache`, `go_mod_cache`,
  `tool-selection`, `linkage.json` and command lists are unrelated metadata or
  nested caches.

Eligible targets are only completed regular single-link files matching
`downloads/<64 hex sha256>--<name>.<tar.gz|tar.xz|tar.bz2|tbz|zip|dmg|pkg>`.
Discovery, planning and execution share `IsHomebrewCacheArtifactPath`.
Everything else is preserved: Cellar and Caskroom content, installed packages,
repositories and taps, configuration, formula and cask reference symlinks,
formula source, extensionless downloads, directories, dataless objects,
symlinks, multiply-linked files, `.incomplete` transfers, locks and unknown
objects. Non-directory children of `downloads/` that are not targets are also
reported as blocked operations; directories are never removed or reported as
artifacts.

- Planning refuses when incomplete-download evidence exists, when the report or
  inventory is partial, ambiguous or unknown, or when no eligible artifact
  exists (`no_eligible_targets`, no plan written).
- The executor re-discovers a supported installation and requires it to report
  the plan's cache root. It revalidates the canonical root, device and inode,
  every ancestor, and every target's identity before removal.
- Homebrew activity is detected from `/bin/ps` by matching a `bin/brew` entry
  point or `Library/Homebrew/brew.rb`. Applying probes before preflight (a
  running process or failed probe rejects the whole plan), again before the
  first removal, and at each batch boundary once at least 250 ms of the run
  have elapsed (a process or failed probe then stops the remaining work as
  `partial`). Homebrew is never signalled, quit or killed.
- `.lock`, `.tmp`, `.part` and `.incomplete` markers in `downloads/` reject the
  whole plan at preflight, and stop later batches if they appear mid-run.
- Only `os.Root`-scoped removal of that one downloaded file is performed. No
  `brew cleanup`, `autoremove`, `upgrade`, `uninstall`, `prune` or other brew
  command is executed, and no directory is recursively deleted.

Residual limitation: a Homebrew process that starts between two probes can
finish or start a download for up to 250 ms plus one batch (32 removals). The
worst case is a completed artifact removed immediately after it was downloaded
or a transfer restarted later; installed software, Cellar and configuration are
never in scope. Removing a cask download leaves its `Cask/` reference dangling
until Homebrew recreates or prunes it; macdiag preserves the reference and does
not repair it. Custom cache roots can be inventoried and planned by library
callers that supply `Options.VerifiedCacheRoots`, but apply re-verifies the root
by rediscovering installations with default options, so only the recognized
standard cache locations are executable and CLI plans always use them. The
cache owner can already delete these files, so macdiag adds no privilege.
## Compact reporting and durable execution reports

Proposal, plan and execution output is compact by default: long path lists are
bounded to a sample and the summary reports counts and totals. `--verbose`
prints every path. `--json` prints exactly one machine-readable document, so an
apply never mixes a prompt or prose into JSON stdout; non-interactive
confirmation must use `--confirm`. Every apply attempt, including a rejected
one, writes a complete, owner-only JSON report to a new file under
`~/Library/Application Support/macdiag/reports` (relocatable with
`$MACDIAG_STATE_DIR`) and reports the path. Existing reports are never
overwritten.

## Rejected compatibility surface

These flags now return an explicit error instead of mutating or being silently
ignored:

- `--safe`, `--dev`, `--aggressive`, `--all`
- `--docker`, `--ollama`, `--chrome`, `--brew`, `--xcode`, `--system`
- `--yes`, `--dry-run`

No environment variable, configuration file, noninteractive invocation or
`--yes` bypass exists. Direct `cleanup.Run` calls without `AnalyzeOnly` also
fail closed. `AnalyzeOnly` combined with any level/component selector is
rejected rather than silently dropping the selector.

## Safe inspection workflow

1. `macdiag clean --plan` or `macdiag analyze --deep` for candidate footprints.
2. `macdiag clean --analyze` for large directories, files and model files.
3. Review paths manually before acting outside macdiag.
4. Never treat discovery sizes as additive or as proof that deletion is safe.

## Protected data policy

The following categories are protected from automatic legacy cleanup and must
remain protected in any future executor unless an explicit, reviewed rule
authorizes access:

- user documents and repositories
- Docker volumes and persistent databases
- active containers and application state
- AI agent sessions, history and credentials
- local models and downloaded datasets
- Python and Conda environments
- browser site storage
- cloud-synchronized data
- Trash contents
- system-managed snapshots and swap
- unknown filesystem objects

Path classification alone does not make deletion safe. Mutation exists only
through an immutable, confirmed plan, and no path match alone authorizes
removal.

## Native proposals

`clean --proposals` runs the Homebrew adapter by default; `--product pip` runs
the pip wheel-cache adapter. Every adapter emits read-only proposals with
`execution_allowed=false` and never executes a native preview or cleanup
command; mutation requires the separate plan and apply steps above. Cellar
contents, installed packages, configuration and persistent data are outside
inventory scope. See [native-adapters.md](native-adapters.md) for the
contract, detection rules and inventory limits.

## Deferred behavior

- adapters beyond pip, Chrome, VS Code and Homebrew for executable plans
- APFS snapshot and purgeable reconciliation
- durable audit logging beyond the execution report
- redacted export of plans and reports

## Future boundaries

1. **Planner**: read-only, deterministic, emits candidates with provenance and
   uncertainty; never mutates. Implemented for pip wheel caches, Chrome
   generated caches, VS Code generated caches and Homebrew downloaded cache
   artifacts.
2. **Authorization**: separate reviewed policy plus explicit user approval for
   the concrete plan; no ambient or environment bypass. Implemented as exact
   plan-ID confirmation.
3. **Executor**: consumes only authorized actions, enforces protected paths,
   revalidates identity before removal and reports partial failure honestly.
   Implemented for individual pip wheel files, Chrome and VS Code generated
   cache entry files, and Homebrew downloaded cache artifacts.

Legacy cleanup mutation remains unreachable.