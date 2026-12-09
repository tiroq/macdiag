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
| `macdiag clean --proposals` | Read-only native product proposals (non-executable) |
| `macdiag clean --proposals --json` | Machine-readable read-only proposals |
| `macdiag clean --analyze` | Read-only disk usage report |
| `macdiag clean --analyze --json` | Machine-readable read-only report |
| `macdiag analyze` | Read-only disk usage report |
| `macdiag analyze --deep` | Read-only APFS and candidate discovery (unchanged) |
| `macdiag analyze --deep --json` | Machine-readable deep discovery (unchanged) |

`clean --no-color` remains accepted for read-only output. `--json` requires
`--analyze`, `--plan` or `--proposals`. `--plan`, `--analyze` and `--proposals`
are mutually exclusive. Unknown options are rejected by the command parser.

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

Path classification alone does not make deletion safe. This phase implements no
executor and makes no claim that a path match is sufficient authorization.

## Native proposals

`clean --proposals` runs the Homebrew adapter. Every proposal keeps
`execution_allowed=false`, verifies only cache-root boundaries and metadata, and
never executes a native preview or cleanup command. Cellar contents, installed
packages, configuration and persistent data are outside inventory scope. See
[native-adapters.md](native-adapters.md) for the contract, detection rules,
inventory limits, native preview evidence and the recommended pip cache first
executor target.

## Deferred behavior

- a reviewed planner that turns discovery candidates into ordered actions
- explicit authorization for each action class and scope
- an executor with TOCTOU-safe targeting, revalidation and an audit log
- residual-disk and snapshot reconciliation
- per-product adapters and measured before/after deltas
- redacted export

## Future boundaries

1. **Planner**: read-only, deterministic, emits candidates with provenance and
   uncertainty; never mutates.
2. **Authorization**: separate reviewed policy plus explicit user approval for
   the concrete plan; no ambient or environment bypass.
3. **Executor**: consumes only authorized actions, enforces protected paths,
   revalidates identity before removal, records an audit trail and reports
   partial failure honestly.

Until all three exist and are reviewed, legacy mutation stays unreachable.