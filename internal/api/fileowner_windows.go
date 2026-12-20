package api

// fileOwner — na Windows (tylko testy deweloperskie) właściciel nie jest dostępny.
func fileOwner(path string) (int, int, bool) { return 0, 0, false }
