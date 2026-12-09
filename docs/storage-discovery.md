# Storage discovery v1 (read-only)

This first increment adds a separate, non-executing diagnostic path:

    macdiag analyze --deep
    macdiag analyze --deep --json
    macdiag clean --plan
    macdiag clean --plan --json

The new paths never call the legacy cleanup executor. They do not launch package managers, Docker, Go, shell scripts or removal operations. They use metadata and, on macOS, absolute paths to diskutil and plutil to obtain APFS container/volume accounting.

## Semantics

- Sizes are integer bytes. Logical file length and st_blocks*512 are separate; the latter is not exclusive physical storage or a promise of reclaim.
- Device and inode deduplication is local to each scan. Never sum candidate sizes or reclaim estimates: candidates can overlap and APFS clones, hard links and snapshots can retain space.
- A candidate marked conditional_safe is **not** approved for execution. Preconditions have not been verified. Its estimate is a zero-based conditional range, not measured reclaimed bytes. Review/manual candidates have an unknown estimate; protected and diagnostic-only candidates are excluded.
- Missing, unknown, partial and skipped are distinct states. A permission error or timeout is not evidence of an empty directory.
- Dataless files use the Darwin SF_DATALESS flag. A reduced allocation ratio is not proof of a sparse file; compression may also explain it. Known CloudStorage trees are not traversed.
- Traversal does not follow symlinks and skips different devices; this is not a TOCTOU-safe deletion boundary. No deletion is implemented.
- APFS capacity comes from diskutil, not sums of the directory footprint. Missing capacity and purgeable space remain unknown. Data container identification is explicit.

Registry v1 contains conservative discovery rules for common app, developer, updater, runtime, model, container and system paths. Chrome profile-specific paths are discovered dynamically. Paths are conventions, not proof of ownership or installation, and no precondition has been verified. The scanner is limited to known candidate paths, not a whole-device inventory.

## Known limitations and next steps

- Legacy clean execution is unchanged and must NOT be treated as governed by the new registry. In particular default components, dev/aggressive Docker pruning, broad model/cache deletion, and component selection require a separate safety review. Do not use legacy clean for this investigation.
- No native cleanup previews, live process/owner checks, installed-version discovery, snapshot-exclusive space, deleted-open-file accounting, Docker daemon inventory or complete filesystem reconciliation yet.
- No executor, target-free optimizer or measured after-cleanup delta.
- A metadata walk is time/entry bounded on a best-effort basis; an individual filesystem syscall may block.
- Output can contain local paths; keep reports local or redact before sharing.

## Verification

Run in a development checkout with the required Go version already installed (avoid an automatic toolchain download on a full disk):

    GOTOOLCHAIN=local go test ./internal/app/cleanup/storage
    GOTOOLCHAIN=local go test ./...
    GOTOOLCHAIN=local go vet ./...

On macOS, after the disk is stabilized, compare the new read-only report with diskutil and check actual provider placeholders, APFS volume roles and CLI error behavior. Review fixture coverage and formatting before merge.
