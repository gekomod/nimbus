package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNormalizeImageRef(t *testing.T) {
	same := [][2]string{
		{"nginx", "nginx:latest"}, {"nginx", "docker.io/library/nginx:latest"}, {"linuxserver/plex", "docker.io/linuxserver/plex:latest"},
		{"ghcr.io/home-assistant/home-assistant:stable", "ghcr.io/home-assistant/home-assistant:stable"},
		{"localhost:5000/app", "localhost:5000/app:latest"},
	}
	for _, p := range same {
		if normalizeImageRef(p[0]) != normalizeImageRef(p[1]) { t.Errorf("%s != %s", p[0], p[1]) }
	}
	if normalizeImageRef("nginx:1.25") == normalizeImageRef("nginx") { t.Error("inne tagi muszą się różnić") }
}

func TestCleanContainerConfigDropsOldImageDefaults(t *testing.T) {
	var cfg, img map[string]any
	json.Unmarshal([]byte(`{"Hostname":"0123456789ab","Image":"app:latest",
		"Env":["PATH=/usr/bin","APP_VERSION=1.0","TZ=Europe/Warsaw"],
		"Labels":{"org.opencontainers.image.version":"1.0","moja":"etykieta"},
		"Cmd":["serve"],"Entrypoint":["/init"],"WorkingDir":"/app",
		"ExposedPorts":{"80/tcp":{},"9000/tcp":{}},"Volumes":{"/data":{}}}`), &cfg)
	json.Unmarshal([]byte(`{"Env":["PATH=/usr/bin","APP_VERSION=1.0"],"Labels":{"org.opencontainers.image.version":"1.0"},
		"Cmd":["serve"],"Entrypoint":["/init"],"WorkingDir":"/app","ExposedPorts":{"80/tcp":{}},"Volumes":{"/data":{}}}`), &img)
	out := cleanContainerConfig(cfg, img, "0123456789abcdef"[:12])
	b, _ := json.Marshal(out)
	s := string(b)
	for _, gone := range []string{"Hostname", `"Image"`, "APP_VERSION", "image.version", `"Cmd"`, "Entrypoint", "WorkingDir", "80/tcp", "/data"} {
		if strings.Contains(s, gone) { t.Errorf("powinno zniknąć %s: %s", gone, s) }
	}
	for _, kept := range []string{"TZ=Europe/Warsaw", `"moja":"etykieta"`, "9000/tcp"} {
		if !strings.Contains(s, kept) { t.Errorf("powinno zostać %s: %s", kept, s) }
	}
}

// fakeDocker: minimalny stan Dockera dla testów odtwarzania kontenera.
type fakeDocker struct {
	calls     []string
	failStart bool
	createdWith map[string]any
}

func (f *fakeDocker) api(method, path string, body any) ([]byte, int, error) {
	f.calls = append(f.calls, method+" "+path)
	switch {
	case method == "GET" && path == "/images/nginx/json":
		return []byte(`{"Id":"sha256:NEW"}`), 200, nil
	case method == "GET" && strings.HasPrefix(path, "/images/sha256:OLD"):
		return []byte(`{"Config":{"Env":["NGINX_VERSION=1.25"]}}`), 200, nil
	case method == "GET" && strings.HasPrefix(path, "/containers/json"):
		return []byte(`[
		 {"Id":"aaaaaaaaaaaa1111","Names":["/web"],"Image":"nginx","ImageID":"sha256:OLD","Labels":{}},
		 {"Id":"bbbbbbbbbbbb2222","Names":["/aktualny"],"Image":"nginx:latest","ImageID":"sha256:NEW","Labels":{}},
		 {"Id":"cccccccccccc3333","Names":["/inny"],"Image":"redis","ImageID":"sha256:R","Labels":{}},
		 {"Id":"dddddddddddd4444","Names":["/stack-web-1"],"Image":"docker.io/library/nginx:latest","ImageID":"sha256:OLD",
		  "Labels":{"com.docker.compose.project":"stack","com.docker.compose.service":"web","com.docker.compose.project.config_files":"/opt/stacks/stack/docker-compose.yml"}}]`), 200, nil
	case method == "GET" && path == "/containers/aaaaaaaaaaaa1111/json":
		return []byte(`{"Id":"aaaaaaaaaaaa1111","Name":"/web","Image":"sha256:OLD","State":{"Running":true},
		  "Config":{"Hostname":"aaaaaaaaaaaa","Image":"nginx","Env":["NGINX_VERSION=1.25","X=1"]},
		  "HostConfig":{"NetworkMode":"siec1","PortBindings":{"80/tcp":[{"HostPort":"8080"}]},"RestartPolicy":{"Name":"unless-stopped"}},
		  "NetworkSettings":{"Networks":{"siec1":{"Aliases":["web","aaaaaaaaaaaa"],"IPAddress":"172.18.0.5"},"siec2":{"IPAMConfig":{"IPv4Address":"172.19.0.9"}}}}}`), 200, nil
	case method == "POST" && strings.HasPrefix(path, "/containers/create"):
		f.createdWith = body.(map[string]any)
		return []byte(`{"Id":"NEWCONTAINER"}`), 201, nil
	case method == "POST" && path == "/containers/NEWCONTAINER/start" && f.failStart:
		return []byte(`{"message":"port is already allocated"}`), 500, nil
	case method == "POST" && strings.HasSuffix(path, "/connect"):
		return []byte(`{}`), 200, nil
	case method == "POST":
		return nil, 204, nil
	case method == "DELETE":
		return nil, 204, nil
	}
	return []byte(`{"message":"nieoczekiwane"}`), 404, nil
}

func withFakeDocker(t *testing.T, f *fakeDocker) *[]string {
	oldAPI, oldRun := dockerAPI, dockerRun
	var cmds []string
	dockerAPI = f.api
	dockerRun = func(name string, args ...string) (string, error) { cmds = append(cmds, name+" "+strings.Join(args, " ")); return "", nil }
	t.Cleanup(func() { dockerAPI, dockerRun = oldAPI, oldRun })
	return &cmds
}

func TestPullRecreatesOutdatedContainers(t *testing.T) {
	f := &fakeDocker{}
	cmds := withFakeDocker(t, f)
	res := updateContainersForImage("nginx")
	if len(res) != 2 { t.Fatalf("oczekiwano 2 (web + stos), jest %+v", res) }
	if res[0].Name != "web" || res[0].Status != "updated" || res[0].Method != "recreate" { t.Errorf("web: %+v", res[0]) }
	if res[1].Method != "compose" || res[1].Status != "updated" { t.Errorf("stos: %+v", res[1]) }
	if len(*cmds) != 1 || (*cmds)[0] != "docker compose -p stack -f /opt/stacks/stack/docker-compose.yml up -d --no-deps web" { t.Errorf("compose: %v", *cmds) }

	all := strings.Join(f.calls, "\n")
	order := []string{"/containers/aaaaaaaaaaaa1111/stop", "/containers/aaaaaaaaaaaa1111/rename?name=web-nimbus-old",
		"/containers/create?name=web", "/networks/siec2/connect", "/containers/NEWCONTAINER/start", "DELETE /containers/aaaaaaaaaaaa1111"}
	pos := 0
	for _, o := range order {
		i := strings.Index(all[pos:], o)
		if i < 0 { t.Fatalf("brak lub zła kolejność %q w:\n%s", o, all) }
		pos += i
	}
	b, _ := json.Marshal(f.createdWith)
	s := string(b)
	for _, want := range []string{`"Image":"nginx"`, `"X=1"`, `"HostPort":"8080"`, `"unless-stopped"`, `"siec1":{"Aliases":["web"]}`} {
		if !strings.Contains(s, want) { t.Errorf("create bez %s: %s", want, s) }
	}
	for _, gone := range []string{"NGINX_VERSION", "172.18.0.5", "aaaaaaaaaaaa\""} {
		if strings.Contains(s, gone) { t.Errorf("create nie powinien zawierać %s: %s", gone, s) }
	}
}

func TestRecreateRollsBackWhenNewContainerFails(t *testing.T) {
	f := &fakeDocker{failStart: true}
	withFakeDocker(t, f)
	err := recreateContainer("aaaaaaaaaaaa1111", "nginx")
	if err == nil || !strings.Contains(err.Error(), "port is already allocated") { t.Fatalf("err=%v", err) }
	all := strings.Join(f.calls, "\n")
	for _, want := range []string{"DELETE /containers/NEWCONTAINER?force=1", "/containers/aaaaaaaaaaaa1111/rename?name=web\n", "POST /containers/aaaaaaaaaaaa1111/start"} {
		if !strings.Contains(all+"\n", want) { t.Errorf("brak %q w:\n%s", want, all) }
	}
	if strings.Contains(all, "DELETE /containers/aaaaaaaaaaaa1111") { t.Error("stary kontener nie może zostać usunięty przy błędzie") }
}
