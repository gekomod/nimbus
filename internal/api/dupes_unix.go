//go:build !windows

package api

import (
	"os"
	"syscall"
)

// dupeInode: urządzenie + i-węzeł — twarde dowiązania to ten sam plik, nie duplikat.
func dupeInode(fi os.FileInfo) (dev, ino uint64) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev), uint64(st.Ino)
	}
	return 0, 0
}
