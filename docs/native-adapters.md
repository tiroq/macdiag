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

## Blocker and first executor target

Homebrew can produce narrow, per-file cache proposals, but it is a poor first
executor target:

- top-level cache names are symlinks into content-addressed `downloads/` files,
  so the object to remove and the name users see differ;
- unrelated nested caches (`go_cache`, `go_mod_cache`, API metadata) live under
  the same root and contain their own lock files;
- native dry-run output is broad, version-dependent and not proven
  side-effect-free;
- installed package safety depends on Homebrew's own reference graph, which this
  read-only adapter does not rebuild.

pip cache is the first executor integration target (Phase 3.2): its wheel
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

A multiply-linked or dataless entry, a symlink, a non-regular entry, an
unexpected directory layout, an unreadable directory or entry budget exhaustion
makes the scan `partial`; planning refuses `partial` and `unknown` reports.

Browser activity is detected from `/bin/ps` by matching the Chrome bundle path
or its `Contents/MacOS/Google Chrome` executable. Any running browser process
or helper blocks planning and execution; a failed process probe is `unknown`,
so inactivity is never assumed. Chrome is never force-quit.

Plans reuse the shared immutable contract: schema 2 records exact identity
(device, inode, size, link count, modification time, parent identity) for every
entry and every ancestor directory, and the executor revalidates all of it
immediately before each unlink. The Chrome policy version (`1`) adds the
verified-root requirement and the browser-inactivity precondition. The plan is
bounded at 150,000 targets and 64 MiB.
