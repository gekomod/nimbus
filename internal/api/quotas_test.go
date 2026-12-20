package api

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func quotaTestEnv(t *testing.T) *[]string {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "passwd"), []byte("root:x:0:0::/root:/bin/bash\nwww-data:x:33:33::/var/www:/usr/sbin/nologin\njan:x:1000:1000::/home/jan:/bin/bash\nola:x:1001:1001::/home/ola:/bin/bash\nnobody:x:65534:65534::/:/usr/sbin/nologin\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "group"), []byte("root:x:0:\nusers:x:100:\nrodzina:x:1002:jan,ola\n"), 0o644)
	oldP, oldG, oldRun, oldZ := quotaPasswdFile, quotaGroupFile, quotaRun, quotaHaveZFS
	quotaPasswdFile, quotaGroupFile = filepath.Join(dir, "passwd"), filepath.Join(dir, "group")
	quotaHaveZFS = func() bool { return true }
	var calls []string
	quotaRun = func(name string, args ...string) (string, error) {
		c := strings.Join(args, " ")
		calls = append(calls, c)
		switch {
		case strings.HasPrefix(c, "list"):
			return "tank\t/tank\t5000000000\t9000000000\ntank/dane\t/tank/dane\t3000000000\t9000000000", nil
		case strings.HasPrefix(c, "userspace"):
			return "root\t1000\tnone\njan\t9500000000\t10000000000\n1005\t4096\tnone", nil
		case strings.HasPrefix(c, "groupspace"):
			return "root\t1000\tnone\nrodzina\t2000\tnone", nil
		}
		return "", nil
	}
	t.Cleanup(func() { quotaPasswdFile, quotaGroupFile, quotaRun, quotaHaveZFS = oldP, oldG, oldRun, oldZ })
	return &calls
}

func TestQuotaListAndSet(t *testing.T) {
	calls := quotaTestEnv(t)
	rec := httptest.NewRecorder()
	(&Server{}).handleQuotas(rec, httptest.NewRequest("GET", "/api/quotas?dataset=tank/dane", nil))
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var d struct {
		Entries []quotaEntry
	}
	json.Unmarshal(rec.Body.Bytes(), &d)
	var got []string
	for _, e := range d.Entries {
		got = append(got, e.Type+":"+e.Name)
	}
	// root i nieznane UID bez limitu pominięte; ola (bez plików) dołożona
	if strings.Join(got, ",") != "user:jan,user:ola,group:rodzina" {
		t.Fatalf("wpisy: %v", got)
	}
	if d.Entries[0].Used != 9500000000 || d.Entries[0].Quota != 10000000000 {
		t.Fatalf("jan: %+v", d.Entries[0])
	}
	post := func(body map[string]any) int {
		b, _ := json.Marshal(body)
		r := httptest.NewRecorder()
		(&Server{}).handleQuotas(r, httptest.NewRequest("POST", "/api/quotas", bytes.NewReader(b)))
		return r.Code
	}
	if c := post(map[string]any{"dataset": "tank/dane", "type": "user", "name": "ola", "quota": 50 << 30}); c != 200 {
		t.Fatal(c)
	}
	if c := post(map[string]any{"dataset": "tank/dane", "type": "group", "name": "rodzina", "quota": 0}); c != 200 {
		t.Fatal(c)
	}
	all := strings.Join(*calls, "\n")
	if !strings.Contains(all, "set userquota@ola=53687091200 tank/dane") || !strings.Contains(all, "set groupquota@rodzina=none tank/dane") {
		t.Fatalf("polecenia:\n%s", all)
	}
	for _, bad := range []map[string]any{
		{"dataset": "tank/inny", "type": "user", "name": "ola", "quota": 1 << 30},
		{"dataset": "tank/dane", "type": "user", "name": "root", "quota": 1 << 30},
		{"dataset": "tank/dane", "type": "user", "name": "ola;rm", "quota": 1 << 30},
		{"dataset": "tank/dane", "type": "project", "name": "ola", "quota": 1 << 30},
		{"dataset": "tank/dane", "type": "user", "name": "ola", "quota": 100},
		{"dataset": "tank/dane", "type": "user", "name": "ola", "quota": -1},
	} {
		if c := post(bad); c == 200 {
			t.Errorf("przeszło: %v", bad)
		}
	}
}

func TestQuotaAlertsOnceUntilBelow(t *testing.T) {
	quotaAlerted = map[string]bool{}
	e := []quotaEntry{{Type: "user", Name: "jan", Used: 95, Quota: 100}, {Type: "user", Name: "ola", Used: 10, Quota: 100}, {Type: "group", Name: "x", Used: 999}}
	if m := quotaAlerts("tank/dane", e); len(m) != 1 || !strings.Contains(m[0], "jan zajmuje 95%") {
		t.Fatalf("pierwsze: %v", m)
	}
	if m := quotaAlerts("tank/dane", e); len(m) != 0 {
		t.Fatalf("powtórka: %v", m)
	}
	e[0].Used = 80
	quotaAlerts("tank/dane", e)
	e[0].Used = 91
	if m := quotaAlerts("tank/dane", e); len(m) != 1 {
		t.Fatalf("po spadku i ponownym wzroście: %v", m)
	}
}
