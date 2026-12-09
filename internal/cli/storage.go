package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/tiroq/macdiag/internal/app/cleanup/storage"
)

func runStorageDiscovery(cmd *cobra.Command, jsonOutput bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("resolve home: %w", err)
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 90*time.Second)
	defer cancel()
	report := storage.Analyze(ctx, home)
	out := cmd.OutOrStdout()
	if jsonOutput {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	}
	fmt.Fprintln(out, "Storage discovery (metadata only; no cleanup performed)")
	fmt.Fprintf(out, "Discovery state: %s\n", report.DiscoveryState)
	fmt.Fprintf(out, "APFS: %s; Data container: %s\n", report.APFS.State, report.APFS.DataContainer)
	for _, container := range report.APFS.Containers {
		fmt.Fprintf(out, "  %s capacity=%s free=%s\n", container.ContainerReference, byteValue(container.CapacityCeiling), byteValue(container.CapacityFree))
		for _, volume := range container.Volumes {
			fmt.Fprintf(out, "    %s %v consumed=%s\n", volume.DeviceIdentifier, volume.Roles, byteValue(volume.CapacityInUse))
		}
	}
	for _, note := range report.APFS.Notes {
		fmt.Fprintln(out, "  APFS:", note)
	}
	fmt.Fprintln(out, "Candidates (bytes; not additive):")
	omitted := 0
	for _, candidate := range report.Candidates {
		f := candidate.Footprint
		if f.State == storage.Missing {
			omitted++
			continue
		}
		fmt.Fprintf(out, "  %s [%s/%s] %s", candidate.Rule.ID, candidate.Rule.Risk, f.State, candidate.Path)
		if f.State == storage.Complete || f.State == storage.Partial {
			fmt.Fprintf(out, " logical=%d allocated=%d", f.LogicalBytes, f.AllocatedBytes)
		}
		if candidate.Reclaim.State == storage.ReclaimEstimated {
			fmt.Fprintf(out, " reclaim=estimated %d..%d (%s)", *candidate.Reclaim.MinBytes, *candidate.Reclaim.MaxBytes, candidate.Reclaim.Basis)
		} else {
			fmt.Fprintf(out, " reclaim=%s (%s)", candidate.Reclaim.State, candidate.Reclaim.Basis)
		}
		fmt.Fprintln(out)
		for _, note := range f.Notes {
			fmt.Fprintln(out, "    ", note)
		}
	}
	if omitted > 0 {
		fmt.Fprintf(out, "  (%d missing candidates omitted; use --json for all states)\n", omitted)
	}
	for _, exclusion := range report.PolicyExclusions {
		fmt.Fprintln(out, "Excluded:", exclusion)
	}
	for _, note := range report.CoverageNotes {
		fmt.Fprintln(out, "Note:", note)
	}
	return nil
}

func byteValue(value *uint64) string {
	if value == nil {
		return "unknown"
	}
	return fmt.Sprintf("%d B", *value)
}
