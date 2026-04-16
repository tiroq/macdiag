package store_test

import (
	"path/filepath"
	"testing"

	"github.com/tiroq/macdiag/internal/store"
)

func TestWriteReadJSONL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.jsonl")

	type Record struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}

	records := []Record{
		{ID: 1, Name: "alpha"},
		{ID: 2, Name: "beta"},
		{ID: 3, Name: "gamma"},
	}
	for _, rec := range records {
		if err := store.WriteJSONL(path, rec); err != nil {
			t.Fatalf("WriteJSONL: %v", err)
		}
	}

	got, err := store.ReadJSONL[Record](path)
	if err != nil {
		t.Fatalf("ReadJSONL: %v", err)
	}
	if len(got) != len(records) {
		t.Fatalf("expected %d records, got %d", len(records), len(got))
	}
	for i, r := range got {
		if r.ID != records[i].ID || r.Name != records[i].Name {
			t.Errorf("record %d: got %+v, want %+v", i, r, records[i])
		}
	}
}

func TestReadJSONLMissingFile(t *testing.T) {
	_, err := store.ReadJSONL[map[string]any]("/nonexistent/path/file.jsonl")
	if err == nil {
		t.Error("expected error for missing file")
	}
}

func TestSessionStore(t *testing.T) {
	dir := t.TempDir()
	ss, err := store.NewSessionStore(dir)
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}

	// No sessions initially
	sessions, err := ss.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(sessions) != 0 {
		t.Errorf("expected 0 sessions, got %d", len(sessions))
	}

	// GenerateSessionID returns a non-empty string
	sessionID := store.GenerateSessionID()
	if sessionID == "" {
		t.Error("expected non-empty session ID")
	}
}
