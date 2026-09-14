package cli

import (
    "fmt"
    "os"
    "path/filepath"
    "strings"

    "github.com/spf13/cobra"
)

var hookInstall bool

var hookCmd = &cobra.Command{
    Use:   "hook [shell]",
    Short: "Generate shell snippet to run `macdiag snapshot` on new sessions",
    Long: `Generate a small shell snippet that runs ` + "`macdiag snapshot`" + ` when a new interactive shell session starts.
If no shell is provided the current user's shell (from $SHELL) is used.
With --install the snippet is appended to the shell's rc file (e.g. ~/.zshrc).`,
    Args: cobra.MaximumNArgs(1),
    RunE: func(cmd *cobra.Command, args []string) error {
        var shell string
        if len(args) == 1 {
            shell = strings.ToLower(args[0])
        } else {
            shell = detectShellFromEnv()
        }

        snippet, target, err := snippetForShell(shell)
        if err != nil {
            return err
        }

        if hookInstall {
            if err := installSnippet(target, snippet); err != nil {
                return err
            }
            fmt.Fprintf(cmd.OutOrStdout(), "Added macdiag startup snippet to %s\n", target)
            return nil
        }

        // Print the snippet and an install hint.
        fmt.Fprintln(cmd.OutOrStdout(), snippet)
        fmt.Fprintf(cmd.OutOrStdout(), "\n# To install, run: macdiag hook %s --install\n", shell)
        return nil
    },
}

func snippetForShell(shell string) (string, string, error) {
    home, err := os.UserHomeDir()
    if err != nil {
        return "", "", err
    }

    switch strings.ToLower(shell) {
    case "", "zsh":
        return `# macdiag startup snapshot — macdiag-hook start
if [[ $- == *i* ]]; then
  macdiag snapshot
fi
# macdiag-hook end`, filepath.Join(home, ".zshrc"), nil
    case "bash":
        // Use .bash_profile on macOS as the common login rc, fallbacks are possible.
        return `# macdiag startup snapshot — macdiag-hook start
if [[ $- == *i* ]]; then
  macdiag snapshot
fi
# macdiag-hook end`, filepath.Join(home, ".bash_profile"), nil
    case "fish":
        return `# macdiag startup snapshot — macdiag-hook start
if status --is-interactive
    macdiag snapshot
end
# macdiag-hook end`, filepath.Join(home, ".config", "fish", "config.fish"), nil
    case "powershell", "pwsh":
        return "# macdiag startup snapshot — macdiag-hook start\nmacdiag snapshot\n# macdiag-hook end", filepath.Join(home, ".config", "powershell", "Microsoft.PowerShell_profile.ps1"), nil
    default:
        return "", "", fmt.Errorf("unsupported shell %q", shell)
    }
}

func detectShellFromEnv() string {
    sh := os.Getenv("SHELL")
    if sh == "" {
        return "zsh"
    }
    return strings.ToLower(filepath.Base(sh))
}

func installSnippet(path, snippet string) error {
    dir := filepath.Dir(path)
    if err := os.MkdirAll(dir, 0o755); err != nil {
        return fmt.Errorf("create config dir: %w", err)
    }

    existing, err := os.ReadFile(path)
    if err != nil && !os.IsNotExist(err) {
        return fmt.Errorf("read %s: %w", path, err)
    }

    if strings.Contains(string(existing), "macdiag-hook start") {
        return fmt.Errorf("macdiag hook already installed in %s", path)
    }

    f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
    if err != nil {
        return fmt.Errorf("open %s: %w", path, err)
    }
    defer f.Close()

    if len(existing) > 0 && existing[len(existing)-1] != '\n' {
        if _, err := f.Write([]byte("\n")); err != nil {
            return fmt.Errorf("write newline: %w", err)
        }
    }

    if _, err := f.Write([]byte(snippet + "\n")); err != nil {
        return fmt.Errorf("append snippet: %w", err)
    }
    return nil
}

func init() {
    hookCmd.Flags().BoolVar(&hookInstall, "install", false, "Append snippet to the shell rc file")
    rootCmd.AddCommand(hookCmd)
}
