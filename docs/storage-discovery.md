# Storage discovery v1 (read-only)

This first increment adds a separate, non-executing diagnostic path:

    macdiag analyze --deep
    macdiag analyze --deep --json
    macdiag clean --plan
    macdiag clean --plan --json

The new paths never call the legacy cleanup executor. They do not launch package managers, Docker, Go, shell scripts or removal operations. They use metadata and, on macOS, absolute paths to diskutil and plutil to obtain APFS container/volume accounting.

## Semantics

- `discovery_state` is `complete`, `partial` or `unknown` for candidate discovery. Absent optional products are `missing` candidates and do not by themselves make the report partial. Permission errors, entry/time budget exhaustion, cancellation and an invalid or missing home are `partial` or `unknown`, never `complete` and never an empty successful report.
- `policy_exclusions` lists rules intentionally excluded from recursive discovery (for example File Provider trees and system volumes). They are documented separately from failed or absent candidates.
- `candidate_id` identifies a discovered candidate; `rule.id` remains the reusable rule identity. The candidate id is derived from the rule id and the home-relative path template, so it is stable across repeated scans and machines and never contains the username or absolute home path. Chrome profiles, cache leaves and discovery roots produce distinct ids. If two candidates ever share a base id, a deterministic `.2`, `.3` suffix keeps ids unique within the report.
- `reclaim.state` is `estimated`, `unknown` or `excluded`. Only `estimated` carries `min_bytes`/`max_bytes`; excluded policy targets are not encoded as a zero-byte physical estimate. Review/manual candidates and incomplete scans are `unknown`.
- Sizes are integer bytes. Logical file length and st_blocks*512 are separate; the latter is not exclusive physical storage or a promise of reclaim. Allocated-block conversion and cumulative sums are overflow-guarded; overflowing metadata yields `partial`/`unknown` accounting rather than wrapped byte values.
- Device and inode deduplication is local to each scan. Never sum candidate sizes or reclaim estimates: candidates can overlap and APFS clones, hard links and snapshots can retain space.
- A candidate marked conditional_safe is **not** approved for execution. Preconditions have not been verified. Its estimate is a zero-based conditional range, not measured reclaimed bytes.
- Missing, unknown, partial and skipped are distinct footprint states. A permission error or timeout is not evidence of an empty directory.
- Dataless files use the Darwin SF_DATALESS flag. A reduced allocation ratio is not proof of a sparse file; compression may also explain it. Known CloudStorage trees are not traversed.
- Traversal does not follow symlinks and skips different devices; this is not a TOCTOU-safe deletion boundary. No deletion is implemented.
- APFS capacity comes from diskutil, not sums of the directory footprint. Missing capacity and purgeable space remain unknown; free capacity greater than the ceiling and an uncorrelated Data container make the APFS section `partial`. The APFS section has its own `state`, and an APFS `partial`/`unknown` state also makes the report-level `discovery_state` at most `partial`.
- Fixtures under `internal/app/cleanup/storage/testdata` follow the `diskutil apfs list -plist` and `diskutil info -plist` schema after plutil JSON conversion and contain no machine-specific identifiers.

Registry v1 contains conservative discovery rules for common app, developer, updater, runtime, model, container and system paths. Chrome profile-specific paths are discovered dynamically. Paths are conventions, not proof of ownership or installation, and no precondition has been verified. The scanner is limited to known candidate paths, not a whole-device inventory.

## JSON contract (schema_version 1)

- Top level: `schema_version`, `generated_at`, `discovery_state`, `apfs`, `candidates`, `policy_exclusions`, `coverage_notes`.
- `discovery_state`: `complete`, `partial` or `unknown`.
- `apfs.state`: `complete`, `partial` or `unknown`; `data_container` and containers are explicit. APFS contributes to report-level coverage.
- `candidates[].candidate_id`: stable, path-free candidate identity. `candidates[].rule.id` stays the reusable rule identity.
- `candidates[].path`: absolute discovery root; this field is not redacted in v1.
- `candidates[].footprint.state`: `complete`, `partial`, `missing`, `unknown` or `skipped`.
- `candidates[].reclaim.state`: `estimated`, `unknown` or `excluded`. `min_bytes`/`max_bytes` are present only for `estimated`; `min_bytes` is 0 (conservative) and `max_bytes` is the same-scan allocated total. Estimates remain non-additive.
- `preconditions_verified` and `execution_allowed` remain false for every v1 candidate.

## Known limitations and next steps

- Legacy clean execution is unchanged and must NOT be treated as governed by the new registry. In particular default components, dev/aggressive Docker pruning, broad model/cache deletion, and component selection require a separate safety review. Do not use legacy clean for this investigation.
- No native cleanup previews, live process/owner checks, installed-version discovery, snapshot-exclusive space, deleted-open-file accounting, Docker daemon inventory or complete filesystem reconciliation yet.
- No executor, target-free optimizer or measured after-cleanup delta.
- A metadata walk is time/entry bounded on a best-effort basis; an individual filesystem syscall may block.
- Output can contain local paths. `candidate_id` is path-free, but `candidate.path` is the absolute discovery root. Keep reports local or redact before sharing. A full redacted output mode is a follow-up, not part of v1.

## Verification

Run in a development checkout with the required Go version already installed (avoid an automatic toolchain download on a full disk):

    GOTOOLCHAIN=local go test ./internal/app/cleanup/storage
    GOTOOLCHAIN=local go test ./...
    GOTOOLCHAIN=local go vet ./...

On macOS, after the disk is stabilized, compare the new read-only report with diskutil and check actual provider placeholders, APFS volume roles and CLI error behavior. Review fixture coverage and formatting before merge.
