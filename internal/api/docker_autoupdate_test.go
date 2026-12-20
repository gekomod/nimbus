package api

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDockerAutoUpdateRun(t *testing.T) {
	var pulls, other []string
	oldAPI, oldRun := dockerAPI, dockerRun
	defer func() { dockerAPI, dockerRun = oldAPI, oldRun }()
	pulled := map[string]bool{}
	dockerAPI = func(method, path string, body any) ([]byte, int, error) {
		switch {
		case method == "GET" && strings.HasPrefix(path, "/containers/json"):
			return []byte(`[
			 {"Id":"a1","Names":["/stack-web-1"],"Image":"nginx","ImageID":"sha256:OLD","State":"running",
			  "Labels":{"com.docker.compose.project":"stack","com.docker.compose.service":"web","com.docker.compose.project.config_files":"/opt/stack/compose.yml"}},
			 {"Id":"a2","Names":["/stack-web-2"],"Image":"docker.io/library/nginx:latest","ImageID":"sha256:OLD","State":"running",
			  "Labels":{"com.docker.compose.project":"stack","com.docker.compose.service":"web","com.docker.compose.project.config_files":"/opt/stack/compose.yml"}},
			 {"Id":"b1","Names":["/redis"],"Image":"redis:7","ImageID":"sha256:R","State":"running","Labels":{}},
			 {"Id":"c1","Names":["/pominiety"],"Image":"postgres:16","ImageID":"sha256:P","State":"running","Labels":{}},
			 {"Id":"d1","Names":["/przypiety"],"Image":"app@sha256:abc","ImageID":"sha256:X","State":"running","Labels":{}},
			 {"Id":"e1","Names":["/lokalny"],"Image":"moja-apka:dev","ImageID":"sha256:L","State":"running","Labels":{}},
			 {"Id":"f1","Names":["/zly"],"Image":"grafana/grafana","ImageID":"sha256:G","State":"exited","Labels":{}}]`), 200, nil
		case method == "GET" && path == "/images/nginx/json":
			if pulled["nginx"] {
				return []byte(`{"Id":"sha256:NEW"}`), 200, nil
			}
			return []byte(`{"Id":"sha256:OLD"}`), 200, nil
		case method == "GET" && path == "/images/redis:7/json":
			return []byte(`{"Id":"sha256:R"}`), 200, nil
		case method == "GET" && strings.HasPrefix(path, "/images/grafana"):
			return []byte(`{"Id":"sha256:G2"}`), 200, nil
		case method == "GET" && path == "/containers/f1/json":
			return nil, 500, errors.New("docker padł")
		}
		return []byte(`{}`), 200, nil
	}
	dockerRun = func(name string, args ...string) (string, error) {
		c := strings.Join(args, " ")
		if args[0] == "pull" {
			pulls = append(pulls, args[1])
			if args[1] == "moja-apka:dev" {
				return "Error response from daemon: pull access denied for moja-apka, repository does not exist", errors.New("exit 1")
			}
			pulled[strings.Split(args[1], ":")[0]] = true
			return "", nil
		}
		other = append(other, c)
		return "", nil
	}
	c := DockerAutoUpdateConfig{All: true, Exclude: []string{"pominiety"}, Prune: true}
	res, err := runDockerAutoUpdate(c)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]DockerAutoUpdateResult{}
	for _, r := range res {
		got[r.Name] = r
	}
	want := map[string]string{"stack-web-1": "updated", "stack-web-2": "updated", "redis": "current", "przypiety": "skipped", "lokalny": "skipped", "zly": "failed"}
	for n, st := range want {
		if got[n].Status != st {
			t.Errorf("%s: %q (%s), oczekiwano %q", n, got[n].Status, got[n].Note, st)
		}
	}
	if _, ok := got["pominiety"]; ok {
		t.Error("wykluczony kontener został sprawdzony")
	}
	if strings.Join(pulls, ",") != "grafana/grafana,moja-apka:dev,nginx,redis:7" {
		t.Errorf("pobrania: %v (nginx ma być pobrany raz, bez przypiętego)", pulls)
	}
	all := strings.Join(other, "\n")
	if strings.Count(all, "compose -p stack") != 1 || !strings.Contains(all, "up -d --no-deps web") {
		t.Errorf("compose: %s", all)
	}
	if !strings.Contains(all, "image prune -f") {
		t.Error("brak sprzątania starych obrazów po aktualizacji")
	}
	msg, sev := dockerAutoSummary(res, nil)
	if !strings.Contains(msg, "Zaktualizowano: stack-web-1, stack-web-2") || !strings.Contains(msg, "Nie udało się: zly") || sev != "warn" {
		t.Errorf("podsumowanie: %q %s", msg, sev)
	}
	if m, _ := dockerAutoSummary([]DockerAutoUpdateResult{{Name: "x", Status: "current"}}, nil); m != "" {
		t.Errorf("bez zmian nie powinno być powiadomienia: %q", m)
	}
}

func TestDockerAutoUpdateCoversAndValidation(t *testing.T) {
	all := DockerAutoUpdateConfig{All: true, Exclude: []string{"db"}}
	sel := DockerAutoUpdateConfig{Include: []string{"web"}}
	if !all.covers("nowy") || all.covers("db") || !sel.covers("web") || sel.covers("nowy") {
		t.Fatal("covers")
	}
	ok := defaultDockerAutoConfig()
	if err := validateDockerAutoConfig(ok); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []func(*DockerAutoUpdateConfig){
		func(c *DockerAutoUpdateConfig) { c.Time = "25:00" },
		func(c *DockerAutoUpdateConfig) { c.Schedule = "hourly" },
		func(c *DockerAutoUpdateConfig) { c.Weekday = 7 },
		func(c *DockerAutoUpdateConfig) { c.Exclude = []string{"; rm -rf /"} },
	} {
		c := defaultDockerAutoConfig()
		bad(&c)
		if validateDockerAutoConfig(c) == nil {
			t.Errorf("przeszło: %+v", c)
		}
	}
}

func TestDockerAutoTickSchedule(t *testing.T) {
	dir := t.TempDir()
	oldC, oldS, oldNow := dockerAutoConfigFile, dockerAutoStateFile, dockerAutoNow
	dockerAutoConfigFile, dockerAutoStateFile = filepath.Join(dir, "c.json"), filepath.Join(dir, "s.json")
	defer func() { dockerAutoConfigFile, dockerAutoStateFile, dockerAutoNow = oldC, oldS, oldNow }()
	slot := time.Date(2026, 12, 20, 4, 0, 0, 0, time.Local)
	// zapisany stan: ostatnia pora wczoraj
	updateDockerAutoState(func(s *DockerAutoUpdateState) { s.LastScheduled = slot.AddDate(0, 0, -1) })
	c := DockerAutoUpdateConfig{Enabled: true, Schedule: "daily", Time: "04:00"}
	due, got := backupDue(BackupJob{Enabled: true, Schedule: c.Schedule, Time: c.Time}, BackupState{LastScheduled: readDockerAutoState().LastScheduled}, slot.Add(3*time.Minute))
	if !due || !got.Equal(slot) {
		t.Fatalf("o 04:03 powinno być do zrobienia (slot %v)", got)
	}
	due, _ = backupDue(BackupJob{Enabled: true, Schedule: c.Schedule, Time: c.Time}, BackupState{LastScheduled: slot}, slot.Add(5*time.Hour))
	if due {
		t.Fatal("po wykonaniu nie powinno się powtarzać tego samego dnia")
	}
}
