//go:build !windows

package api

import (
	"os"
	"syscall"
)

// fileOwner zwraca właściciela pliku (uid, gid).
func fileOwner(path string) (int, int, bool) {
	fi, err := os.Stat(path)
	if err != nil { return 0, 0, false }
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok { return 0, 0, false }
	return int(st.Uid), int(st.Gid), true
}
