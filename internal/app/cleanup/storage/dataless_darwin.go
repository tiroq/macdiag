package storage

import (
	"os"
	"syscall"
)

// SF_DATALESS is defined in Darwin's sys/stat.h. Never read contents to
// distinguish placeholders from sparse or compressed files.
func dataless(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Flags&0x40000000 != 0
}
