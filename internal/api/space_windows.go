package api

import "os"

// spaceStat — na Windows (tylko testy deweloperskie) rozmiar pozorny.
func spaceStat(fi os.FileInfo) (alloc int64, ino uint64, links uint64) {
	return fi.Size(), 0, 1
}
