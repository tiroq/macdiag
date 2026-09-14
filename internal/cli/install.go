package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/spf13/cobra"
)

var installCmd = &cobra.Command{
	Use:   "install",
	Short: "Install macdiag to a directory on your PATH",
	Long:  `Install the current macdiag binary into your system PATH so it can be invoked as a CLI utility.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		src, err := os.Executable()
		if err != nil {
			return fmt.Errorf("determine executable path: %w", err)
		}

		targetDir := installTargetForArch(runtime.GOARCH)
		// try a list of candidate directories in order until one can be created
		candidates := []string{targetDir, "/usr/local/bin"}
		// finally try user's ~/bin
		if home, herr := os.UserHomeDir(); herr == nil {
			candidates = append(candidates, filepath.Join(home, "bin"))
		}

		created, err := createInstallDir(cmd.OutOrStdout(), candidates)
		if err != nil {
			return err
		}
		targetDir = created

		target := filepath.Join(targetDir, "macdiag")
		if err := installExecutable(src, target); err != nil {
			return err
		}

		fmt.Fprintf(cmd.OutOrStdout(), "Installed macdiag to %s\n", target)
		return nil
	},
}

func installTargetForArch(goarch string) string {
	switch goarch {
	case "arm64":
		return "/opt/homebrew/bin"
	default:
		return "/usr/local/bin"
	}
}

func installExecutable(src, dest string) error {
	info, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("stat source binary %s: %w", src, err)
	}

	data, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("read source binary %s: %w", src, err)
	}

	if err := os.WriteFile(dest, data, info.Mode().Perm()); err != nil {
		return fmt.Errorf("install macdiag to %s: %w", dest, err)
	}

	if err := os.Chmod(dest, info.Mode().Perm()|0o111); err != nil {
		return fmt.Errorf("make installed binary executable %s: %w", dest, err)
	}

	return nil
}

// createInstallDir tries to create each path in order, writing informational
// messages to out. It returns the path that was successfully created.
func createInstallDir(out io.Writer, paths []string) (string, error) {
	var firstErr error
	for i, p := range paths {
		if err := os.MkdirAll(p, 0o755); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("create install directory %s: %w", p, err)
			}
			// If permission denied, try next candidate; otherwise fail early
			if os.IsPermission(err) {
				// log and continue to next
				if i+1 < len(paths) {
					fmt.Fprintf(out, "Permission denied creating %s; trying %s\n", p, paths[i+1])
					continue
				}
				// last candidate failed with permission error
				return "", firstErr
			}
			return "", fmt.Errorf("create install directory %s: %w", p, err)
		}
		return p, nil
	}
	if firstErr != nil {
		return "", firstErr
	}
	return "", fmt.Errorf("no install paths provided")
}

func init() {
	rootCmd.AddCommand(installCmd)
}
