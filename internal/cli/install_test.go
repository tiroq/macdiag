package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstallTargetForArch(t *testing.T) {
	if got, want := installTargetForArch("arm64"), "/opt/homebrew/bin"; got != want {
		t.Fatalf("arm64 install target = %q, want %q", got, want)
	}
	if got, want := installTargetForArch("amd64"), "/usr/local/bin"; got != want {
		t.Fatalf("amd64 install target = %q, want %q", got, want)
	}
	if got, want := installTargetForArch("ppc64le"), "/usr/local/bin"; got != want {
		t.Fatalf("unknown arch install target = %q, want %q", got, want)
	}
}

func TestInstallExecutableCopiesBinary(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "macdiag-source")
	dest := filepath.Join(dir, "macdiag-installed")

	if err := os.WriteFile(src, []byte("test-binary"), 0755); err != nil {
		t.Fatalf("write source: %v", err)
	}

	if err := installExecutable(src, dest); err != nil {
		t.Fatalf("install executable: %v", err)
	}

	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read installed binary: %v", err)
	}
	if string(data) != "test-binary" {
		t.Fatalf("installed binary contents = %q, want %q", string(data), "test-binary")
	}
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatalf("stat installed binary: %v", err)
	}
	if info.Mode().Perm()&0111 == 0 {
		t.Fatalf("installed binary is not executable")
	}
}
