//go:build !windows

package api

import (
	"os"
	"syscall"
)

// spaceStat: miejsce faktycznie zajęte na dysku (po kompresji ZFS, dziury w plikach rzadkich)
// oraz identyfikator i-węzła — twarde dowiązania liczymy raz.
func spaceStat(fi os.FileInfo) (alloc int64, ino uint64, links uint64) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return st.Blocks * 512, uint64(st.Ino), uint64(st.Nlink)
	}
	return fi.Size(), 0, 1
}
