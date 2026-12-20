package auth

// CheckPassword sprawdza hasło konta systemowego przez PAM bez tworzenia sesji
// panelu i bez wymogu uprawnień administratora. Używają go usługi plików
// (np. WebDAV), które logują zwykłych użytkowników NAS.
func (m *Manager) CheckPassword(username, password string) error {
	return pamAuthenticate(username, password)
}
