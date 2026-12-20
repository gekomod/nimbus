package api

import "os"

// dupeInode — na Windows (tylko testy deweloperskie) bez wykrywania twardych dowiązań.
func dupeInode(fi os.FileInfo) (dev, ino uint64) { return 0, 0 }
