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

Only the canonical `brew --cache` root is scanned. Cellar, repository, prefix,
home and any ancestor of those paths are rejected as cache roots. The cache root
itself must be a real directory, not a symlink. Inventory:

- records regular downloaded artifacts individually;
- distinguishes incomplete downloads (`.incomplete`), lock files (`.lock`) and
  symlinks from regular artifacts;
- never follows symlinks and classifies a link whose lexical target escapes the
  canonical root as an escape;
- counts multiply-linked files once and marks their reclaim estimate unknown;
- skips and reports device boundaries, unreadable directories and special
  files;
- marks the inventory `partial` on permission errors, cancellation or entry
  budget exhaustion;
- reports every unknown object explicitly in `unknown_objects`.

Installed packages, Cellar contents, configuration and persistent data are never
scanned as reclaimable cache. Cellars are listed as protected roots.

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

pip cache is the recommended first executor integration target: its layout is
flat, its cache entries are independently named, and it exposes native cache
inspection without requiring package-manager dependency resolution. This phase
does not implement that adapter or any executor.

## Verification

    GOTOOLCHAIN=local gofmt -l .
    GOTOOLCHAIN=local go test ./...
    GOTOOLCHAIN=local go vet ./...

Tests use temporary fixtures and injected commands. They cover multiple
installations, configured cache overrides, symlink escapes, hard links, unknown
objects, active downloads, unsupported versions, command failure and timeout,
partial inventory, protected Cellar roots, unsafe cache roots, stable path-free
IDs, and a before/after metadata snapshot proving discovery performs zero
mutation.