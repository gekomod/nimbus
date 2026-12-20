package auth

const (
	RoleAdmin = "admin"
	RoleUser  = "user" // ograniczony dostęp: tylko własne foldery, linki i limity
)

// roleFor: administrator ma pierwszeństwo; konto spoza grup administratorów
// dostaje rolę "user" tylko wtedy, gdy włączono mu dostęp do panelu.
func (m *Manager) roleFor(username string, groups []string) string {
	if m.isAdmin(username, groups) {
		return RoleAdmin
	}
	if m.UserAllowed != nil && m.UserAllowed(username) {
		return RoleUser
	}
	return ""
}

// SessionRole zwraca rolę sesji ("" dla nieznanego tokenu).
func (m *Manager) SessionRole(token string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions[token].role
}

// LogoutUser kończy wszystkie sesje danego konta (np. po odebraniu dostępu).
func (m *Manager) LogoutUser(username string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for k, s := range m.sessions {
		if s.username == username {
			delete(m.sessions, k)
			n++
		}
	}
	if n > 0 {
		m.saveSessions()
	}
	return n
}
