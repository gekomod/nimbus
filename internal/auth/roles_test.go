package auth

import "testing"

func TestRoleForAndLogoutUser(t *testing.T) {
	m := &Manager{sessions: map[string]session{}}
	if r := m.roleFor("root", nil); r != RoleAdmin {
		t.Fatal("root to administrator")
	}
	if r := m.roleFor("ola", []string{"users"}); r != "" {
		t.Fatal("bez włączonego dostępu konto nie wchodzi")
	}
	m.UserAllowed = func(u string) bool { return u == "ola" }
	if r := m.roleFor("ola", []string{"users"}); r != RoleUser {
		t.Fatalf("ola: %q", r)
	}
	if r := m.roleFor("ola", []string{"sudo"}); r != RoleAdmin {
		t.Fatal("administrator ma pierwszeństwo przed kontem ograniczonym")
	}
	if r := m.roleFor("kuba", nil); r != "" {
		t.Fatal("inne konto bez dostępu")
	}
	m.sessions["a"] = session{token: "a", username: "ola", role: RoleUser}
	m.sessions["b"] = session{token: "b", username: "ola", role: RoleUser}
	m.sessions["c"] = session{token: "c", username: "jan", role: RoleAdmin}
	m.sessionFile = t.TempDir() + "/s.json"
	if n := m.LogoutUser("ola"); n != 2 || len(m.sessions) != 1 || m.SessionRole("c") != RoleAdmin || m.SessionRole("a") != "" {
		t.Fatalf("wylogowanie: %d %v", n, m.sessions)
	}
}
