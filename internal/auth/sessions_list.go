package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"time"
)

// SessionInfo — sesja panelu bez tokenu (do listy „kto jest połączony”).
type SessionInfo struct {
	ID       string    `json:"id"` // skrót tokenu — token nigdy nie opuszcza serwera
	Username string    `json:"username"`
	Role     string    `json:"role"`
	Started  time.Time `json:"started"`
	Expires  time.Time `json:"expires"`
}

// SessionID: stały identyfikator sesji wyliczony z tokenu.
func SessionID(token string) string {
	s := sha256.Sum256([]byte("nimbus-session:" + token))
	return hex.EncodeToString(s[:12])
}

// Sessions: aktywne (niewygasłe) sesje, najnowsze pierwsze.
func (m *Manager) Sessions() []SessionInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	out := []SessionInfo{}
	for _, s := range m.sessions {
		if now.After(s.expires) {
			continue
		}
		out = append(out, SessionInfo{ID: SessionID(s.token), Username: s.username, Role: s.role,
			Started: s.expires.Add(-sessionTTL), Expires: s.expires})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Started.After(out[j].Started) })
	return out
}

// LogoutID kończy jedną sesję wskazaną identyfikatorem z Sessions().
func (m *Manager) LogoutID(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, s := range m.sessions {
		if SessionID(s.token) == id {
			delete(m.sessions, k)
			m.saveSessions()
			return true
		}
	}
	return false
}
