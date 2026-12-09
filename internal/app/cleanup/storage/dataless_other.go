//go:build !darwin

package storage

import "os"

// Non-Darwin fixture tests do not have APFS file-provider flags.
func dataless(_ os.FileInfo) bool { return false }
