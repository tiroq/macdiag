// Package native provides read-only product adapters that turn verified cache
// metadata into cleanup proposals. Nothing in this package deletes, moves,
// truncates or writes any target object. Proposals are always non-executable.
package native

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// SchemaVersion identifies the serialized adapter report contract.
const SchemaVersion = 1

// State describes detection or inventory completeness. It is deliberately
// finer than a boolean: missing optional products, ambiguous installations and
// unsupported versions must stay distinguishable from a complete scan.
type State string

const (
	StateDetected    State = "detected"
	StatePartial     State = "partial"
	StateMissing     State = "missing"
	StateAmbiguous   State = "ambiguous"
	StateUnsupported State = "unsupported"
	StateUnknown     State = "unknown"
)

// PreviewState records whether native preview output can be trusted. It is
// never proof that removal is safe.
type PreviewState string

const (
	PreviewVerified    PreviewState = "verified"
	PreviewUnverified  PreviewState = "unverified"
	PreviewUnsupported PreviewState = "unsupported"
	PreviewUnknown     PreviewState = "unknown"
)

// OperationType is the only mutation shape a proposal can carry. This phase
// emits remove_cache_artifact for regular cache files and none otherwise.
type OperationType string

const (
	OperationRemoveCacheArtifact OperationType = "remove_cache_artifact"
	OperationNone                OperationType = "none"
)

// RiskClass is the product-level risk classification of a proposal.
type RiskClass string

const (
	RiskCacheArtifact      RiskClass = "cache_artifact"
	RiskIncompleteDownload RiskClass = "incomplete_download"
	RiskLock               RiskClass = "lock"
	RiskSymlink            RiskClass = "symlink"
	RiskUnknown            RiskClass = "unknown"
)

// VerificationState distinguishes checks that ran from checks that did not.
type VerificationState string

const (
	VerificationVerified   VerificationState = "verified"
	VerificationUnverified VerificationState = "unverified"
	VerificationUnknown    VerificationState = "unknown"
)

// Evidence is one observed fact and where it came from.
type Evidence struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Source string `json:"source"`
}

// TargetIdentity is the filesystem object a proposal refers to. Paths appear
// only in local runtime output; stable IDs never embed them.
type TargetIdentity struct {
	Path         string `json:"path"`
	RelativePath string `json:"relative_path"`
	Device       uint64 `json:"device"`
	Inode        uint64 `json:"inode"`
	FileType     string `json:"file_type"`
	LinkTarget   string `json:"link_target,omitempty"`
}

// ReclaimEstimate is never a promise. MinBytes stays zero for shared or
// unverified data because APFS clones, hardlinks and snapshots can retain
// extents after a target is removed.
type ReclaimEstimate struct {
	State    string  `json:"state"`
	MinBytes *uint64 `json:"min_bytes,omitempty"`
	MaxBytes *uint64 `json:"max_bytes,omitempty"`
	Basis    string  `json:"basis"`
}

// CleanupProposal is the read-only unit of intent. ExecutionAllowed is always
// false in this phase; there is no constructor that can raise it.
type CleanupProposal struct {
	ProposalID             string            `json:"proposal_id"`
	AdapterID              string            `json:"adapter_id"`
	AdapterVersion         string            `json:"adapter_version"`
	CandidateID            string            `json:"candidate_id"`
	RuleID                 string            `json:"rule_id"`
	OperationType          OperationType     `json:"operation_type"`
	Target                 TargetIdentity    `json:"target"`
	ObservedAllocatedBytes uint64            `json:"observed_allocated_bytes"`
	Reclaim                ReclaimEstimate   `json:"reclaim"`
	Risk                   RiskClass         `json:"risk"`
	Preconditions          []string          `json:"preconditions"`
	PreconditionsVerified  bool              `json:"preconditions_verified"`
	VerificationState      VerificationState `json:"verification_state"`
	Evidence               []Evidence        `json:"evidence"`
	BlockedReason          string            `json:"blocked_reason,omitempty"`
	ExecutionAllowed       bool              `json:"execution_allowed"`
}

// PreviewCapability records the safe outcome of the native preview
// investigation. A preview that cannot be proven side-effect-free is
// unverified or unsupported, never silently executed.
type PreviewCapability struct {
	State       PreviewState `json:"state"`
	Command     string       `json:"command,omitempty"`
	SideEffects string       `json:"side_effects"`
	Reason      string       `json:"reason"`
	Environment []string     `json:"environment,omitempty"`
}

// Ownership is the observed owner of an installation root.
type Ownership struct {
	UID                uint32 `json:"uid"`
	GID                uint32 `json:"gid"`
	Mode               string `json:"mode"`
	OwnedByCurrentUser bool   `json:"owned_by_current_user"`
}

// ArchitectureEvidence separates the inferred architecture from the evidence
// used to infer it. Prefix convention alone is not proof of the running ABI.
type ArchitectureEvidence struct {
	Architecture string `json:"architecture"`
	Source       string `json:"source"`
	Detail       string `json:"detail"`
}

// Installation is one detected Homebrew executable. Cellar is never scanned as
// reclaimable data; it is recorded so its protection is explicit.
type Installation struct {
	State              State                `json:"state"`
	Invocation         string               `json:"invocation"`
	Executable         string               `json:"executable"`
	Prefix             string               `json:"prefix"`
	Cellar             string               `json:"cellar"`
	Repository         string               `json:"repository"`
	CacheRoot          string               `json:"cache_root"`
	CacheCanonicalRoot string               `json:"cache_canonical_root"`
	CacheState         State                `json:"cache_state"`
	Version            string               `json:"version"`
	VersionMajor       int                  `json:"version_major"`
	Architecture       ArchitectureEvidence `json:"architecture"`
	Ownership          Ownership            `json:"ownership"`
	ActiveTransactions bool                 `json:"active_transactions"`
	Blockers           []string             `json:"blockers,omitempty"`
	Evidence           []Evidence           `json:"evidence,omitempty"`
}

// UnknownObject explicitly names an object that inventory refuses to classify
// as a removable cache artifact.
type UnknownObject struct {
	Path         string `json:"path"`
	RelativePath string `json:"relative_path"`
	Kind         string `json:"kind"`
	Reason       string `json:"reason"`
}

// CacheInventory is the plan-eligible inventory of one verified Homebrew cache
// root. It is present only when exactly one distinct cache root was verified:
// the immutable plan contract carries a single root identity.
type CacheInventory struct {
	Root               string           `json:"root"`
	CanonicalRoot      string           `json:"canonical_root"`
	Device             uint64           `json:"device"`
	Inode              uint64           `json:"inode"`
	State              State            `json:"state"`
	ActiveTransactions bool             `json:"active_transactions"`
	Targets            []CacheTarget    `json:"targets"`
	Directories        []CacheDirectory `json:"directories,omitempty"`
	Blocked            []CacheBlocked   `json:"blocked_operations,omitempty"`
}

// Report is the complete read-only result of one adapter scan.
type Report struct {
	SchemaVersion  int               `json:"schema_version"`
	GeneratedAt    time.Time         `json:"generated_at"`
	AdapterID      string            `json:"adapter_id"`
	AdapterVersion string            `json:"adapter_version"`
	Product        string            `json:"product"`
	State          State             `json:"state"`
	Preview        PreviewCapability `json:"native_preview"`
	Installations  []Installation    `json:"installations"`
	Proposals      []CleanupProposal `json:"proposals"`
	Inventory      *CacheInventory   `json:"inventory,omitempty"`
	UnknownObjects []UnknownObject   `json:"unknown_objects,omitempty"`
	ProtectedRoots []string          `json:"protected_roots,omitempty"`
	Blockers       []string          `json:"blockers,omitempty"`
	Evidence       []Evidence        `json:"evidence,omitempty"`
}

// ProductAdapter is the reusable contract for product-specific, read-only
// cleanup discovery. Scan must not mutate external state. Implementations may
// execute read-only inspection commands, but never cleanup or repair commands.
type ProductAdapter interface {
	ID() string
	Version() string
	Scan(ctx context.Context) Report
}

// stableID returns a short, deterministic, path-free identifier.
func stableID(parts ...string) string {
	hash := sha256.New()
	for index, part := range parts {
		if index > 0 {
			hash.Write([]byte{0})
		}
		hash.Write([]byte(part))
	}
	return hex.EncodeToString(hash.Sum(nil)[:12])
}
