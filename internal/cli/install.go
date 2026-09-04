package cli

import (
	"fmt"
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
		if err := os.MkdirAll(targetDir, 0o755); err != nil {
			return fmt.Errorf("create install directory %s: %w", targetDir, err)
		}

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

func init() {
	rootCmd.AddCommand(installCmd)
}
