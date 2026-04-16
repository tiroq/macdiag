package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/tiroq/macdiag/internal/model"
)

// SessionStore manages session directories and their data.
type SessionStore struct {
	baseDir string
}

// NewSessionStore creates a SessionStore rooted at baseDir, creating it if needed.
func NewSessionStore(baseDir string) (*SessionStore, error) {
	if err := os.MkdirAll(baseDir, 0700); err != nil {
		return nil, fmt.Errorf("session_store: mkdir %s: %w", baseDir, err)
	}
	return &SessionStore{baseDir: baseDir}, nil
}

// NewSession writes meta.json to a new session subdirectory and returns its path.
func (s *SessionStore) NewSession(meta model.SessionMeta) (string, error) {
	sessionDir := filepath.Join(s.baseDir, meta.SessionID)
	if err := os.MkdirAll(sessionDir, 0700); err != nil {
		return "", fmt.Errorf("session_store: mkdir session: %w", err)
	}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return "", fmt.Errorf("session_store: marshal meta: %w", err)
	}
	if err := os.WriteFile(filepath.Join(sessionDir, "meta.json"), data, 0600); err != nil {
		return "", fmt.Errorf("session_store: write meta: %w", err)
	}
	return sessionDir, nil
}

// AppendSample appends a sample to the session's samples.jsonl.
func (s *SessionStore) AppendSample(sessionDir string, sample *model.Sample) error {
	return WriteJSONL(filepath.Join(sessionDir, "samples.jsonl"), sample)
}

// LoadSamples reads all samples from a session directory.
func (s *SessionStore) LoadSamples(sessionDir string) ([]*model.Sample, error) {
	items, err := ReadJSONL[model.Sample](filepath.Join(sessionDir, "samples.jsonl"))
	if err != nil {
		return nil, err
	}
	result := make([]*model.Sample, len(items))
	for i := range items {
		result[i] = &items[i]
	}
	return result, nil
}

// ListSessions returns metadata for all sessions in the store.
func (s *SessionStore) ListSessions() ([]model.SessionMeta, error) {
	entries, err := os.ReadDir(s.baseDir)
	if err != nil {
		return nil, fmt.Errorf("session_store: readdir: %w", err)
	}
	var metas []model.SessionMeta
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.baseDir, e.Name(), "meta.json"))
		if err != nil {
			continue
		}
		var meta model.SessionMeta
		if err := json.Unmarshal(data, &meta); err != nil {
			continue
		}
		metas = append(metas, meta)
	}
	return metas, nil
}

// GenerateSessionID returns a timestamp-based session ID.
func GenerateSessionID() string {
	return time.Now().UTC().Format("20060102-150405")
}

// DefaultSessionDir returns the default base directory for session storage
// (~/.macdiag/sessions), falling back to ".macdiag/sessions" on error.
func DefaultSessionDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".macdiag", "sessions")
}

// ResolveSessionDir returns dir if non-empty, otherwise DefaultSessionDir.
func ResolveSessionDir(dir string) string {
	if dir != "" {
		return dir
	}
	return DefaultSessionDir()
}
