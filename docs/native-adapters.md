# Native adapters and cleanup proposals (read-only)

Phase 3.1 adds the first product adapter and a read-only proposal contract. It
does not add an executor and does not re-enable legacy cleanup.

    macdiag clean --proposals
    macdiag clean --proposals --json

## Contract

`native.ProductAdapter` has `ID`, `Version` and `Scan(ctx)`. `Scan` must not
mutate external state. Product adapters may run read-only inspection commands
with explicit timeouts and network-disabling environment variables, but never
cleanup, repair, install or update commands.

A `CleanupProposal` carries:

| Field | Meaning |
|---|---|
| `proposal_id` | stable, path-free proposal identity |
| `adapter_id`, `adapter_version` | producing adapter |
| `candidate_id`, `rule_id` | stable path-free candidate identity and reusable rule |
| `operation_type` | `remove_cache_artifact` for regular cache files, `none` otherwise |
| `target` | absolute path, relative path, device, inode, file type, link target |
| `observed_allocated_bytes` | `st_blocks * 512` observed during inventory |
| `reclaim` | state, conservative min/max and basis |
| `risk` | `cache_artifact`, `incomplete_download`, `lock`, `symlink` or `unknown` |
| `preconditions`, `preconditions_verified` | required checks and whether any ran |
| `verification_state` | `verified`, `unverified` or `unknown` |
| `evidence` | observed values and their source |
| `blocked_reason` | why the proposal is not executable |
| `execution_allowed` | always `false` in this phase |

There is no constructor, flag or environment variable that raises
`execution_allowed`. Reclaim estimates are zero-based upper bounds: APFS clones,
hard links and snapshots can retain extents after removal.

## Homebrew detection

Detection checks only configured executable candidates (default
`/opt/homebrew/bin/brew` and `/usr/local/bin/brew`). For each installation it
records the resolved executable, `brew --prefix`, `--cellar`, `--repository`,
`--cache`, `--version`, prefix ownership evidence from `lstat`, and an
architecture inference marked as prefix-convention evidence only.

An installation is `ambiguous` when the executable resolves outside its reported
prefix, the prefix is a symlink, or the cache root is a symlink. It is
`unsupported` when the version is unparsable or below the verified major
(minimum 4). Inspection failures and timeouts produce `unknown`; they never
produce an empty successful report.

Every inspection command runs with:

- `HOMEBREW_NO_AUTO_UPDATE=1`
- `HOMEBREW_NO_ANALYTICS=1`
- `HOMEBREW_NO_INSTALL_FROM_API=1`
- `HOMEBREW_NO_ENV_HINTS=1`
- `HOMEBREW_NO_BOOTSNAP=1`

Each command has a timeout (8 seconds by default).

## Cache-only inventory

Only the canonical `brew --cache` root is scanned, and only when the
installation is `detected` and its boundary is `detected`. `unsupported`,
`ambiguous`, `partial` and `unknown` installations are never inventoried.

A cache root is rejected when it is relative, the filesystem root, a top-level
system directory, a symlink, or has any symlink, dataless or non-directory
ancestor. Protected roots are Cellar, repository, prefix, the home directory,
Documents, Desktop, Downloads, Pictures, Music, Movies, iCloud Drive,
CloudStorage, Keychains and Application Support, plus the prefix, Cellar and
repository of every other detected installation. A cache root may not equal or
contain a protected root, and may not be inside a sensitive one. A protected
root that exists but cannot be resolved rejects the boundary; a missing one
protects no data. When the home directory cannot be resolved, every cache
boundary is rejected. An installation whose Cellar or repository query fails,
or returns an empty or relative root, is `unknown` and never inventoried: an
unresolved protected root cannot be proven not to overlap the cache.

Without explicit scope, inventory is limited to the recognized locations
`~/Library/Caches/Homebrew` and `~/.cache/Homebrew`. Any other root requires an
entry in `Options.VerifiedCacheRoots`; an unlisted custom root is reported
`unsupported` and never read. A custom root that would include a recognized
cache root is rejected.

A cache root shared by two installations is inventoried once and the sharing is
reported; nested cache roots are rejected so bytes are never counted twice.
Cellars are listed as protected roots.

Inventory:

- classifies a regular file as a downloaded artifact only when its name matches
  Homebrew's download shape (`<name>--<version>` plus a known extension);
  other regular files are `unknown`, never removal candidates;
- keeps `.lock`, `.incomplete`, symlinks and special files explicitly
  preserved;
- skips dataless directories before enumeration and classifies dataless files
  as unknown, using the Storage Discovery `SF_DATALESS` check;
- never follows symlinks and classifies a link whose lexical target escapes the
  canonical root as an escape;
- counts multiply-linked files once across every installation in the report,
  marks their reclaim estimate unknown and
  keeps them blocked;
- skips and reports device boundaries, unreadable directories and special
  files;
- marks the inventory `partial` on permission errors, invalid `st_blocks`
  values, dataless directories, cancellation or entry budget exhaustion;
- reports every unknown object explicitly in `unknown_objects`.

The walk is metadata-only but is not a security boundary: directories and
entries can be replaced between `lstat`, `ReadDir` and any later execution.
A future executor must revalidate canonical path, device and inode immediately
before mutation. No mutation is authorized in this phase.

## Native preview investigation

`brew cleanup --dry-run` semantics were inspected in the installed Homebrew
7.0.19 source. In that version, removal helpers used by `brew cleanup` check the
dry-run flag before unlinking, and unreferenced-download cleanup returns early
for dry runs. That is version-specific source evidence, not a portable
guarantee. Loading Homebrew can still write caches such as bootsnap metadata,
and future versions can change the behavior.

The adapter therefore does not execute a preview at all. It reports
`native_preview.state = unknown` with the command, environment and reason.
Unsupported versions report `unsupported`. Preview output never authorizes
removal. No `cleanup`, `autoremove`, `prune` or `prune=all` command is issued
during discovery.

## Homebrew cache executor (Phase 3.5)

The adapter keeps producing read-only proposals, and the same scan now records
a `CacheInventory` for exactly one verified cache root. The inventory is the
only plan input for Homebrew; proposals remain non-executable evidence.

Native semantics verified against the installed Homebrew 7.0.19 source
(`download_strategy/abstract_file_download_strategy.rb`, `lock_file*`,
`cleanup.rb`):

- completed downloads are `<cache>/downloads/<url sha256>--<safe basename>`;
  casks and bottles use the same naming with different basenames;
- a transfer in progress is `<cached location>.incomplete`; locks are created
  under `HOMEBREW_LOCKS`, not in the cache;
- formula references are top-level `<name>--<version>.<ext>` symlinks, and cask
  references are `<cache>/Cask/<token>--<version>.<ext>` symlinks; Homebrew
  cleans a broken reference on its next prune and recreates it on the next
  download;
- `<url sha256>--<name>.rb` is downloaded formula source, and `api`,
  `api-source`, `bootsnap`, `go_cache`, `go_mod_cache`, `tool-selection`,
  `linkage.json` and command lists are unrelated metadata or nested caches;
- Homebrew's own `brew cleanup` deletes unreferenced downloads and can remove
  nested caches. macdiag implements none of that: it gets no eligibility from
  references, ages or cleanup rules.

Plan-eligible targets are exactly completed, regular, single-link files whose
relative path matches
`downloads/<64 hex sha256>--<name>.<tar.gz|tar.xz|tar.bz2|tbz|zip|dmg|pkg>`.
`IsHomebrewCacheArtifactPath` is shared by discovery, planning and execution.
Non-directory children of `downloads/` that are not targets are recorded as
blocked with a reason: incomplete transfers, locks, symlinks (including
escapes), multiply-linked files, formula source, extensionless downloads and
unknown objects. Directories are never removed and are not reported as
artifacts. Cellar, Caskroom, installed packages, repositories, taps and
configuration are never inventoried as removable.

Planning requires `report.state == detected` and exactly one verified cache
root. A root shared by two installations is inventoried and planned once;
several distinct roots are rejected because a plan carries one root identity.
Shared-root and duplicate-executable notices are advisory and do not block a
single-root plan. Partial, ambiguous or unknown inventory, active transactions
or zero eligible artifacts reject planning; zero artifacts is the
`no_eligible_targets` no-op.

Policy 1 uses schema 2 with the shared immutable contract: canonical root,
device and inode, exact target identity (size, link count, modification time,
parent device and inode), the `downloads` directory identity, preconditions,
blocked operations and a digest-derived plan ID. The executor:

- re-runs installation detection and requires a supported installation to still
  report the plan's canonical cache root;
- revalidates the root boundary, device and inode, the `downloads` ancestor and
  every target immediately before removal;
- re-probes Homebrew activity (`/bin/ps`, matching `bin/brew` or
  `Library/Homebrew/brew.rb`) before preflight (a running process or failed
  probe rejects the whole plan), again before the first removal, and at each
  batch boundary once at least 250 ms of the run have elapsed (it then stops
  the remaining work as `partial`);
- rejects the whole plan when `.lock`, `.tmp`, `.part` or `.incomplete` exists
  in `downloads/` at preflight, and skips later batches when one appears;
- removes only the planned file with `os.Root.Remove`; it never runs
  `brew cleanup`, `autoremove`, `upgrade`, `uninstall` or any other brew
  command, and never deletes a directory.

Limitations: only the recognized standard cache locations are executable,
because apply re-verifies the root with default adapter options. A library
caller can inventory and build a plan for a custom root only by supplying
`Options.VerifiedCacheRoots`; CLI plans never do, and `Apply` rejects such a
custom root. Plans are bounded at 20,000 targets; a Homebrew process starting
between probes can affect at most 250 ms plus one batch of 32 removals. Those
writes are cache artifacts, never installed software. Removing a cask download
leaves its `Cask/` reference dangling until Homebrew recreates or prunes it;
macdiag preserves the reference and does not repair it.

pip cache remains the first executor integration target (Phase 3.2): its wheel
layout is a bounded nested hash chain, entries are independently named, and it
exposes native cache inspection without package-manager dependency resolution.
See [cleanup-safety.md](cleanup-safety.md) for the pip planner and executor
contract.

## pip cache adapter

`macdiag clean --proposals --product pip` detects `python3`/`python` on PATH,
runs `python -m pip --version`, `python -m pip cache dir`, `pip cache info`,
`pip cache list --format=abspath` and a metadata probe for `sys.executable`,
`sys.version`, `sys.prefix`, `sys.base_prefix` and site-packages. It rejects
multiple distinct cache roots, unresolved roots, symlinked roots or ancestry,
and roots overlapping Python prefixes, virtualenvs, Conda environments, Homebrew
data or sensitive home directories.

Only `<cache>/wheels/<h[:2]>/<h[2:4]>/<h[4:6]>/<h[6:]>/*.whl` regular files with
a single link that installed pip itself lists are candidates. The traversal is
bounded in depth and entries, never follows symlinks, never crosses a device
boundary and skips dataless directories. The `http-v2` HTTP cache, `origin.json`,
directories, non-wheel files, unverified wheel-shaped files, symlinks,
multiply-linked files, dataless files and transient `.lock`/`.tmp`/`.part`/
`.incomplete` markers are recorded and never removed. An unsupported or
unverifiable native inventory makes the scan `unknown`; inventory state becomes
`partial` on unreadable directories, entry-budget exhaustion, cancellation or a
pip-listed wheel the walk did not observe. The adapter never calls `pip cache
purge` and never mutates the cache.

## Verification

    GOTOOLCHAIN=local gofmt -l .
    GOTOOLCHAIN=local go test ./...
    GOTOOLCHAIN=local go vet ./...

Tests use temporary fixtures and injected commands. They cover multiple
installations, configured cache overrides with explicit scope, filesystem-root
and relative roots, home and protected-directory rejection, symlinked
ancestors, unresolved protected roots, unresolved Cellar/repository queries,
an unresolved home directory, duplicate executables, overlap with another
installation, shared cache roots counted once, artifact-name and file-type
evidence, symlink escapes, hard
links, unknown objects, active downloads, unsupported versions, command failure
and timeout, partial inventory, protected Cellar roots, unsafe cache roots,
stable path-free IDs, and a before/after metadata snapshot proving discovery
performs zero mutation.

Homebrew executor tests additionally cover realistic `downloads/` layouts,
formula source and extensionless downloads as blocked objects, multiple distinct
roots rejected, shared roots planned once, incomplete downloads, symlink
escapes, hardlinks, changed target identities, replaced `downloads`
directories, wrong confirmation/expiry, activity before and during removal,
mid-run marker detection, 2,000-file discovery, 10,000-target plan persistence
and the 20,000-target bound. The live read-only inventory in this phase was
performed on Homebrew 7.0.19 at `/usr/local` with cache root
`~/Library/Caches/Homebrew`; no cache file was deleted.

## Chrome generated-cache adapter

`native.ChromeAdapter` inventories the generated HTTP and code caches of a
Google Chrome installation on macOS. It is read-only: it never removes, moves,
truncates or writes an object and never quits or signals Chrome.

Supported root: `<home>/Library/Caches/Google/Chrome` only. The root must be a
real directory with a real-directory ancestry; a symlinked, missing or
unreadable root is `ambiguous`, `missing` or `unknown`, never partially
inventoried. Protected data is `~/Library/Application Support/Google/Chrome`,
`~/Library/Keychains` and the home directory; the verified root may contain
none of them.

Each profile directory directly below the root is inventoried one level deep,
without following symlinks or crossing a device boundary. Only:

- `<profile>/Cache/Cache_Data/<16 hex>_<stream>`
- `<profile>/Code Cache/js/<16 hex>_<stream>`
- `<profile>/Code Cache/wasm/<16 hex>_<stream>`

is eligible, where `<stream>` is a numeric stream index or the sparse-data
suffix `s`. Cache index and metadata files (`index`, `index-dir`,
`the-real-index`), `No_Vary_Search`, `Storage`, `image_cache`, `GPUCache` and
every other file or directory are reported as preserved or unknown. Directories
are never recursively deleted, and no profile is inventoried when it has none
of the supported cache directories.

Entry-level anomalies are blocked and kept out of the plan rather than making
the scan incomplete: a multiply-linked or dataless entry, a symlink, a
non-regular entry and an entry whose name does not match the supported shape
are reported as blocked or unknown, and the rest of the inventory stays
plannable. The scan is `partial` — and planning refuses it — only when the
inventory itself is unreliable: an unexpected directory layout, an unreadable
directory or entry, a device boundary, a dataless profile or entry-budget
exhaustion.

Browser activity is detected from `/bin/ps` by matching the Chrome bundle path
or its `Contents/MacOS/Google Chrome` executable. Any running browser process
or helper blocks planning and execution; a failed process probe is `unknown`,
so inactivity is never assumed. Chrome is never force-quit.

Plans reuse the shared immutable contract: schema 2 records exact identity
(device, inode, size, link count, modification time, parent identity) for every
entry and every ancestor directory, and the executor revalidates all of it
before and during removal. The Chrome policy version (`1`) adds the
verified-root requirement and the browser-inactivity precondition. The plan is
bounded at 150,000 targets and 64 MiB (a full live profile plans ~110k entries
and a ~39 MB document).

### Entry files and the Chromium SimpleCache index

An entry is a set of stream files sharing one 16-hex key: `<key>_0`, `<key>_1`,
`<key>_2` and the sparse file `<key>_s`. Chromium's own doom path removes those
files individually (`SimpleSynchronousEntry::DeleteFilesForEntryHash`,
`net/disk_cache/simple/simple_synchronous_entry.cc`), so per-file removal is
the unit Chromium itself uses. macdiag never removes `index`,
`index-dir/the-real-index` or any other metadata.

Removing entry files while the index stays behind is supported and
self-recovering. `SimpleIndexFile::SyncLoadIndexEntries`
(`net/disk_cache/simple/simple_index_file.cc`) compares the cache directory's
modification time with the value recorded in the index; when the directory is
newer, the index is stale, `index-dir/the-real-index` is deleted and the index
is rebuilt by enumerating the entry files that remain
(`SimpleIndexFile::SyncRestoreFromDisk`). Deleting entry files changes the
directory mtime, so the next browser start always reconciles the index; index
entries for removed files simply disappear with the rebuild.

Observed on macOS with Chrome 158.0.8127.108 and an isolated
`--user-data-dir` profile (never the user's profile):

- after removing 16 of 32 entry files and keeping the index, a cold headless
  start exited 0, loaded the page, rewrote `index-dir/the-real-index` and
  re-cached the re-fetched page; no disk-cache error;
- after removing every entry file and keeping the index, a cold start exited 0,
  rebuilt the empty index and repopulated entries;
- a synthetic entry left with only its `_1` stream was indexed by the rebuild,
  never opened, and stayed on disk for later eviction: the only outcome of a
  partially removed entry is a harmless leftover, never a cache failure.

Because the executor removes every matching stream file of a key, a partial
entry arises only when a sibling stream is blocked (multiply-linked, dataless,
non-regular or replaced). No live Chrome cache was cleaned while establishing
this behavior.

### Executor cost, batching and limits

Removal is bounded, and per-target work is constant. Pip plans revalidate each
target's ancestors and transient markers before every unlink (`batchSize 1`):
wheel directories hold one file. A Chrome leaf holds tens of thousands of
entries, so re-scanning it per unlink would be quadratic in the leaf size;
Chrome scans each unique ancestor and its transient markers once per
`ChromeBatchSize` (256) batch and still revalidates each target's identity and
parent immediately before its own unlink.

The marker pass therefore costs one directory read per batch: for a leaf of `L`
entries the directory is read `ceil(n/256)` times instead of `n` times, which is
256× less directory work than per-unlink revalidation and flat per target at the
measured sizes (`L`=45k, `n`=110k: 0.26 ms per target). It is not a strictly
linear algorithm; the residual term is `L·n/256` dirents, and the apply budget
is sized for it. Transient markers block the remaining targets of the affected
chain at the next batch boundary, not at the next unlink.

Browser activity is re-probed whenever 250 ms of the run have elapsed at a batch
boundary, in addition to the checks before preflight and before the first
removal. A probe that reports Chrome, or a probe that fails, stops the run: the
remaining targets are reported as skipped with that reason and the report is
`partial`. Chrome is never signalled, quit or killed.

Residual concurrency limitation: a browser that starts between two probes can
have written cache files for at most 250 ms plus one batch (256 Chrome entries)
before execution stops. Those writes are ordinary cache writes to a cache whose
index is stale; the next start reconciles it as described above. Deletion
cannot be atomic against a writer that owns the cache directory; macdiag adds no
privilege the cache owner does not already have.

Measured on this implementation (disposable fixtures and a read-only live
inventory): about 0.19 ms per removed entry at 2,000 entries and 0.26 ms at
20,000 entries (flat scaling), a 110,720-entry live scan in 0.33 s, plan build
0.09 s, plan validation 0.08 s, plan save 0.15 s and load 0.17 s. The previous
per-target re-scan measured 0.79 ms per entry at 500 entries, 2.18 ms at 2,000
and 3.20 ms at 4,000, and grows with directory size. The apply budget is derived
from the plan size (`ExecutionTimeout`: one minute plus one millisecond per
target, capped at ten minutes), not a flat value.

## VS Code generated-cache adapter

`native.VSCodeAdapter` inventories the generated code caches and cached
extension VSIX downloads of Microsoft Visual Studio Code 1.150.0 on macOS. It
is read-only: it never removes, moves, truncates or writes a target and never
signals the editor.

Supported root: `<home>/Library/Application Support/Code` only, and only after
the app bundle is verified as `Code` with bundle identifier
`com.microsoft.VSCode`. A symlinked or non-canonical user-data root, an
unreadable root or an unresolved protected root rejects the boundary. Cursor,
Windsurf, VSCodium and Insiders are never detected as VS Code.

Eligible paths are one shared classification used by discovery, planning and
execution:

- `CachedData/<40 hex commit>/chrome/js/<16 hex>_<stream>`
- `CachedData/<40 hex commit>/chrome/wasm/<16 hex>_<stream>`
- `CachedExtensionVSIXs/<publisher>.<name>-<version>[-<platform>]`

`IsVSCodeCacheEntryPath` rejects names that are reserved or preserved before the
VSIX pattern is applied: `.sigzip` signature archives (a platform-suffixed
signature name otherwise matches the VSIX shape), dot-prefixed in-flight
downloads, `.tmp`, `.part`, `.lock`, `.incomplete`, `.trash`, cache indexes and
anything outside those shapes. The inventory walk only reaches the commit cache
directory chain and the VSIX cache directory; it never descends into other
user-data directories, never follows a symlink and never crosses a device
boundary.

Entry-level anomalies (symlink, multiply-linked, dataless, non-regular,
unexpected name) are blocked and reported; the rest stays plannable. The scan is
`partial` when the layout or the inventory itself is unreliable. A failed
process probe is `unknown`, never idle. A running editor is reported and
planning refuses.

Plans use schema 2 and policy 1 and are bounded at 150,000 targets. The
executor revalidates installation identity, the user-data boundary, every
ancestor and every target identity before removal, and re-probes editor
activity before preflight, before the first removal, and at each batch boundary
once at least 250 ms of the run have elapsed. A running editor stops the run;
remaining targets are reported as skipped.

Preserved, never inventoried as removable: `User` settings, keybindings,
snippets, profiles, workspace and global storage, installed extensions and
extension configuration/credentials, local history, backups and open-editor
recovery state, AI models, updater and ShipIt caches, `.trash`, cache index
files and project files.

The public `IsVSCodeCacheEntryPath`/`IsVSCodeCacheDirectoryPath` predicates are
the only path gates. The native test suite asserts that discovery never emits a
target the planner rejects, and plan tests include forged `.sigzip`, `.tmp`,
`.trash` and dot-prefixed targets. A live cold-restart test with disposable
user-data and extension directories requires an interactive GUI session and is
therefore not part of the automated suite.
