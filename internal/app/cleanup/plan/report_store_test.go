package plan

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func syntheticReport(n int) Report {
	started := time.Unix(1700000000, 0).UTC()
	report := Report{
		SchemaVersion:         ReportSchemaVersion,
		PlanID:                "plan-0123456789abcdef",
		PlanDigest:            strings.Repeat("a", 64),
		PlanCreatedAt:         started,
		PlanExpiresAt:         started.Add(15 * time.Minute),
		Product:               "chrome",
		AdapterID:             "chrome",
		AdapterVersion:        "1",
		PolicyVersion:         ChromePolicyVersion,
		Status:                "partial",
		StartedAt:             started,
		FinishedAt:            started.Add(time.Second),
		Planned:               n,
		PlannedAllocatedBytes: uint64(n) * 512,
		Operations:            make([]Operation, n),
	}
	for index := range n {
		report.Operations[index] = Operation{
			RelativePath: fmt.Sprintf("Default/Cache/Cache_Data/%016x_0", index),
			Status:       "skipped",
			Reason:       "identity changed after preflight: target inode changed",
			Allocated:    512,
		}
	}
	report.Skipped = n
	report.Partial = true
	return report
}

func TestReportStorePersistsLargeReportWithoutOverwrite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "reports")
	store := ReportStore{Dir: dir}
	report := syntheticReport(150000)

	first, err := store.Write(report)
	if err != nil {
		t.Fatalf("write report: %v", err)
	}
	second, err := store.Write(report)
	if err != nil {
		t.Fatalf("second write: %v", err)
	}
	if first == second {
		t.Fatal("second attempt overwrote the first report")
	}
	for _, path := range []string{first, second} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("report mode = %o, want 600", info.Mode().Perm())
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var loaded Report
		if err := json.Unmarshal(data, &loaded); err != nil {
			t.Fatalf("decode report: %v", err)
		}
		if loaded.SchemaVersion != ReportSchemaVersion || len(loaded.Operations) != 150000 {
			t.Fatalf("report lost operations: schema=%d operations=%d", loaded.SchemaVersion, len(loaded.Operations))
		}
		if loaded.PlanDigest != strings.Repeat("a", 64) || loaded.Status != "partial" {
			t.Fatalf("report metadata lost: %+v", loaded)
		}
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("report directory mode = %o, want 700", info.Mode().Perm())
	}
}

func TestReportStoreRejectsSymlinkDirectory(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "reports")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := (ReportStore{Dir: link}).Write(syntheticReport(1)); err == nil {
		t.Fatal("symlinked report directory must be rejected")
	}
}

func TestReportStoreReportsWriteFailure(t *testing.T) {
	base := t.TempDir()
	blocked := filepath.Join(base, "reports")
	if err := os.WriteFile(blocked, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (ReportStore{Dir: blocked}).Write(syntheticReport(1)); err == nil {
		t.Fatal("report write failure must be reported")
	}
}
