package export

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/tiroq/macdiag/internal/model"
)

// WriteJSON writes a pretty-printed JSON report for the given session summary.
func WriteJSON(w io.Writer, summary model.SessionSummary) error {
	data, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return fmt.Errorf("export/json: marshal: %w", err)
	}
	_, err = fmt.Fprintln(w, string(data))
	return err
}
