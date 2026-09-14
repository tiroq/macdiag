package cli

import (
    "os"
    "path/filepath"
    "strings"
    "testing"
)

func TestSnippetForShellBasic(t *testing.T) {
    cases := []struct{
        shell string
        wantSuffix string
    }{
        {"zsh", ".zshrc"},
        {"bash", ".bash_profile"},
        {"fish", filepath.Join(".config","fish","config.fish")},
        {"pwsh", filepath.Join(".config","powershell","Microsoft.PowerShell_profile.ps1")},
    }

    for _, c := range cases {
        snip, path, err := snippetForShell(c.shell)
        if err != nil {
            t.Fatalf("snippetForShell(%q) error: %v", c.shell, err)
        }
        if !strings.Contains(snip, "macdiag snapshot") {
            t.Fatalf("snippet for %s missing macdiag snapshot", c.shell)
        }
        if !strings.HasSuffix(path, c.wantSuffix) {
            t.Fatalf("path for %s = %s, want suffix %s", c.shell, path, c.wantSuffix)
        }
    }
}

func TestInstallSnippetCreatesFile(t *testing.T) {
    dir := t.TempDir()
    path := filepath.Join(dir, "rc", "shellrc")
    snippet := "# macdiag-hook start\nmacdiag snapshot\n# macdiag-hook end"

    if err := installSnippet(path, snippet); err != nil {
        t.Fatalf("installSnippet failed: %v", err)
    }

    data, err := os.ReadFile(path)
    if err != nil {
        t.Fatalf("read installed file: %v", err)
    }
    if !strings.Contains(string(data), "macdiag snapshot") {
        t.Fatalf("installed file missing snippet")
    }

    // installing again should return an error about already installed
    if err := installSnippet(path, snippet); err == nil {
        t.Fatalf("expected error when installing twice, got nil")
    }
}
