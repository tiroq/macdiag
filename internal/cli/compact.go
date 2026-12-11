package cli

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/tiroq/macdiag/internal/app/cleanup/plan"
)

// sampleLimit bounds how many individual paths compact output prints. The
// complete set stays available through --verbose, JSON and the persisted
// execution report.
const (
	sampleLimit       = 10
	failureGroupLimit = 20
)

func sampleNote(total int) string {
	if total <= sampleLimit {
		return fmt.Sprintf("Sample (%d):", total)
	}
	return fmt.Sprintf("Sample (%d of %d; use --verbose for all):", sampleLimit, total)
}

// printSample formats at most sampleLimit entries, so compact output costs
// O(sampleLimit) formatting and memory regardless of inventory size.
func printSample(out io.Writer, total int, line func(int) string) {
	limit := total
	if limit > sampleLimit {
		limit = sampleLimit
	}
	for index := range limit {
		fmt.Fprintln(out, line(index))
	}
	if total > limit {
		fmt.Fprintf(out, "  ... %d more\n", total-limit)
	}
}

type failureGroup struct {
	Reason string
	Count  int
}

// groupOperationReasons groups skipped and failed operations by a bounded
// reason. A path embedded in an error is replaced with <path> so one failing
// file cannot produce an unbounded group per target.
func groupOperationReasons(operations []plan.Operation) []failureGroup {
	counts := make(map[string]int)
	for _, operation := range operations {
		if operation.Status == "executed" || operation.Reason == "" {
			continue
		}
		reason := operation.Reason
		if operation.RelativePath != "" {
			reason = strings.ReplaceAll(reason, operation.RelativePath, "<path>")
		}
		reason = strings.TrimSpace(reason)
		if len(reason) > 200 {
			reason = reason[:200] + "..."
		}
		counts[reason]++
	}
	groups := make([]failureGroup, 0, len(counts))
	for reason, count := range counts {
		groups = append(groups, failureGroup{Reason: reason, Count: count})
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Count != groups[j].Count {
			return groups[i].Count > groups[j].Count
		}
		return groups[i].Reason < groups[j].Reason
	})
	return groups
}

func operationLine(operation plan.Operation) string {
	line := fmt.Sprintf("  %s %s", operation.Status, operation.RelativePath)
	if operation.Reason != "" {
		line += " (" + operation.Reason + ")"
	}
	return line
}

func operationSample(operations []plan.Operation) []string {
	lines := make([]string, 0, len(operations))
	for _, operation := range operations {
		lines = append(lines, operationLine(operation))
	}
	return lines
}

func targetLine(target plan.Target) string {
	return fmt.Sprintf("  remove %s allocated=%d", target.RelativePath, target.Allocated)
}

func verboseTargetLine(target plan.Target) string {
	return fmt.Sprintf("  remove %s allocated=%d inode=%d mtime=%d",
		target.RelativePath, target.Allocated, target.Inode, target.ModTimeUnixNano)
}

func blockedLine(blocked plan.BlockedOperation) string {
	return fmt.Sprintf("  blocked %s: %s", blocked.RelativePath, blocked.Reason)
}
