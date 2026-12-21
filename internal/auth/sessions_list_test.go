package auth

import (
	"testing"
	"time"
)

func TestSessionsListAndLogoutID(t *testing.T) {
	m := &Manager{sessions: map[string]session{}, sessionFile: t.TempDir() + "/s.json"}
	now := time.Now()
	m.sessions["tok-old"] = session{token: "tok-old", username: "jan", role: RoleAdmin, expires: now.Add(2 * time.Hour)}
	m.sessions["tok-new"] = session{token: "tok-new", username: "ola", role: RoleUser, expires: now.Add(23 * time.Hour)}
	m.sessions["tok-dead"] = session{token: "tok-dead", username: "x", expires: now.Add(-time.Minute)}
	l := m.Sessions()
	if len(l) != 2 || l[0].Username != "ola" || l[1].Username != "jan" {
		t.Fatalf("lista: %+v", l)
	}
	if l[1].ID != SessionID("tok-old") || len(l[1].ID) != 24 || l[1].ID == "tok-old" {
		t.Fatalf("identyfikator: %q", l[1].ID)
	}
	if d := now.Sub(l[1].Started); d < 21*time.Hour || d > 23*time.Hour {
		t.Fatalf("początek sesji: %v", d)
	}
	if !m.LogoutID(SessionID("tok-old")) || m.Valid("tok-old") || !m.Valid("tok-new") {
		t.Fatal("wylogowanie jednej sesji")
	}
	if m.LogoutID("nieznany") {
		t.Fatal("nieznany identyfikator")
	}
}
