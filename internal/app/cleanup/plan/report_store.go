package plan

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// ReportStore persists every execution attempt in one owner-only directory.
// Reports are evidence: a new file is created per attempt and an existing file
// is never replaced.
type ReportStore struct {
	Dir string
}

// OpenReportStore locates the execution-report directory beside plans.
func OpenReportStore() (ReportStore, error) {
	base, err := stateBaseDir()
	if err != nil {
		return ReportStore{}, err
	}
	return ReportStore{Dir: filepath.Join(base, "reports")}, nil
}

// Write persists one complete report and returns its path. Finalization is
// atomic and non-clobbering: the report is written to an owner-only temporary
// file and linked into place, so a concurrent attempt or a pre-existing file
// can never be overwritten.
func (s ReportStore) Write(report Report) (string, error) {
	if s.Dir == "" {
		return "", fmt.Errorf("execution report directory is empty")
	}
	if err := ensurePrivateDir(s.Dir); err != nil {
		return "", err
	}
	if report.SchemaVersion == 0 {
		report.SchemaVersion = ReportSchemaVersion
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return "", fmt.Errorf("encode execution report: %w", err)
	}
	tmp, err := os.CreateTemp(s.Dir, ".report-*.tmp")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return "", err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}

	stamp := report.StartedAt.UTC()
	if stamp.IsZero() {
		stamp = time.Now().UTC()
	}
	for range 5 {
		suffix, err := randomReportSuffix()
		if err != nil {
			return "", err
		}
		name := fmt.Sprintf("report-%s-%s-%s.json", reportLabel(report.PlanID), stamp.Format("20060102T150405.000000000Z"), suffix)
		final := filepath.Join(s.Dir, name)
		if err := os.Link(tmpName, final); err != nil {
			if os.IsExist(err) {
				continue
			}
			return "", err
		}
		return final, nil
	}
	return "", fmt.Errorf("execution report name collision after 5 attempts")
}

func reportLabel(planID string) string {
	if planIDPattern.MatchString(planID) {
		return planID
	}
	return "unknown"
}

func randomReportSuffix() (string, error) {
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}
