package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"time"
)

// Po "docker pull" działające kontenery dalej używają starego obrazu — obraz jest
// przypisany do kontenera przy jego tworzeniu, restart tego nie zmienia. Dlatego
// kontenery korzystające z pobranego obrazu odtwarzamy z tymi samymi ustawieniami:
//   - kontener ze stosu Compose: docker compose up -d --no-deps <usługa>
//   - pozostałe (jak Watchtower): stop → zmiana nazwy na <nazwa>-nimbus-old →
//     create z tą samą konfiguracją i nowym obrazem → start → usunięcie starego.
//     Przy błędzie nowy jest usuwany, a stary wraca pod swoją nazwą i startuje.

type dockerContainerUpdate struct {
	Name   string `json:"name"`
	Status string `json:"status"` // updated | failed | skipped
	Method string `json:"method"` // compose | recreate
	Error  string `json:"error,omitempty"`
}

var dockerRun = runCmd

// dockerAPI wywołuje Docker Engine API przez gniazdo unix (podmieniane w testach).
var dockerAPI = func(method, path string, body any) ([]byte, int, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil { return nil, 0, err }
		rd = bytes.NewReader(b)
	}
	client := &http.Client{
		Timeout: 5 * time.Minute,
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", "/var/run/docker.sock")
		}},
	}
	req, err := http.NewRequest(method, "http://docker"+path, rd)
	if err != nil { return nil, 0, err }
	if body != nil { req.Header.Set("Content-Type", "application/json") }
	resp, err := client.Do(req)
	if err != nil { return nil, 0, fmt.Errorf("Docker API: %v", err) }
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return data, resp.StatusCode, nil
}

func dockerAPIErr(data []byte, code int) error {
	var e struct{ Message string `json:"message"` }
	if json.Unmarshal(data, &e) == nil && e.Message != "" { return fmt.Errorf("%s", e.Message) }
	return fmt.Errorf("Docker API: HTTP %d", code)
}

func dockerAPIDo(method, path string, body any, okCodes ...int) ([]byte, error) {
	data, code, err := dockerAPI(method, path, body)
	if err != nil { return nil, err }
	for _, c := range okCodes {
		if code == c { return data, nil }
	}
	return nil, dockerAPIErr(data, code)
}

// normalizeImageRef: "nginx" == "nginx:latest" == "docker.io/library/nginx:latest".
func normalizeImageRef(ref string) string {
	ref = strings.TrimSpace(ref)
	ref = strings.TrimPrefix(ref, "docker.io/")
	ref = strings.TrimPrefix(ref, "index.docker.io/")
	ref = strings.TrimPrefix(ref, "library/")
	if strings.Contains(ref, "@") { return ref }
	last := ref[strings.LastIndex(ref, "/")+1:]
	if !strings.Contains(last, ":") { ref += ":latest" }
	return ref
}

type dockerInspect struct {
	ID     string `json:"Id"`
	Name   string `json:"Name"`
	Image  string `json:"Image"` // ID obrazu, z którego kontener powstał
	State  struct{ Running bool } `json:"State"`
	Config struct {
		Hostname string            `json:"Hostname"`
		Image    string            `json:"Image"`
		Labels   map[string]string `json:"Labels"`
	} `json:"Config"`
	HostConfig struct {
		NetworkMode string `json:"NetworkMode"`
	} `json:"HostConfig"`
	NetworkSettings struct {
		Networks map[string]json.RawMessage `json:"Networks"`
	} `json:"NetworkSettings"`
}

// cleanContainerConfig usuwa z konfiguracji kontenera wartości odziedziczone ze
// STAREGO obrazu (zmienne, etykiety, cmd, entrypoint…), żeby nowy obraz mógł
// dostarczyć swoje — zostaje tylko to, co ustawił użytkownik.
func cleanContainerConfig(cfg, oldImg map[string]any, shortID string) map[string]any {
	out := map[string]any{}
	for k, v := range cfg { out[k] = v }
	if h, _ := out["Hostname"].(string); h != "" && strings.HasPrefix(shortID, h) { delete(out, "Hostname") }
	if env, ok := out["Env"].([]any); ok {
		imgEnv := map[string]bool{}
		if ie, ok := oldImg["Env"].([]any); ok {
			for _, e := range ie { imgEnv[fmt.Sprint(e)] = true }
		}
		kept := []any{}
		for _, e := range env {
			if !imgEnv[fmt.Sprint(e)] { kept = append(kept, e) }
		}
		out["Env"] = kept
	}
	if lb, ok := out["Labels"].(map[string]any); ok {
		il, _ := oldImg["Labels"].(map[string]any)
		kept := map[string]any{}
		for k, v := range lb {
			if iv, ok := il[k]; ok && reflect.DeepEqual(iv, v) { continue }
			kept[k] = v
		}
		out["Labels"] = kept
	}
	for _, k := range []string{"Cmd", "Entrypoint", "WorkingDir", "User", "Healthcheck", "StopSignal", "Shell", "OnBuild"} {
		if v, ok := out[k]; ok && reflect.DeepEqual(v, oldImg[k]) { delete(out, k) }
	}
	for _, k := range []string{"ExposedPorts", "Volumes"} {
		m, ok := out[k].(map[string]any)
		if !ok { continue }
		im, _ := oldImg[k].(map[string]any)
		kept := map[string]any{}
		for p, v := range m {
			if _, inImg := im[p]; !inImg { kept[p] = v }
		}
		out[k] = kept
	}
	delete(out, "Image")
	return out
}

// cleanEndpoint zostawia tylko ustawienia sieci podane przez użytkownika.
func cleanEndpoint(raw json.RawMessage, shortID string) map[string]any {
	var ep map[string]any
	json.Unmarshal(raw, &ep)
	out := map[string]any{}
	if v, ok := ep["IPAMConfig"]; ok && v != nil { out["IPAMConfig"] = v }
	if v, ok := ep["Links"]; ok && v != nil { out["Links"] = v }
	if v, ok := ep["DriverOpts"]; ok && v != nil { out["DriverOpts"] = v }
	if al, ok := ep["Aliases"].([]any); ok {
		kept := []any{}
		for _, a := range al {
			if s := fmt.Sprint(a); s != "" && !strings.HasPrefix(shortID, s) { kept = append(kept, a) }
		}
		if len(kept) > 0 { out["Aliases"] = kept }
	}
	return out
}

func recreateContainer(id, newImageRef string) error {
	raw, err := dockerAPIDo("GET", "/containers/"+url.PathEscape(id)+"/json", nil, 200)
	if err != nil { return err }
	var ins dockerInspect
	var full map[string]any
	if err := json.Unmarshal(raw, &ins); err != nil { return err }
	json.Unmarshal(raw, &full)
	name := strings.TrimPrefix(ins.Name, "/")
	shortID := ins.ID
	if len(shortID) > 12 { shortID = shortID[:12] }

	oldImgCfg := map[string]any{}
	if b, err := dockerAPIDo("GET", "/images/"+url.PathEscape(ins.Image)+"/json", nil, 200); err == nil {
		var img struct{ Config map[string]any `json:"Config"` }
		json.Unmarshal(b, &img)
		if img.Config != nil { oldImgCfg = img.Config }
	}
	cfg, _ := full["Config"].(map[string]any)
	create := cleanContainerConfig(cfg, oldImgCfg, shortID)
	create["Image"] = newImageRef
	create["HostConfig"] = full["HostConfig"]

	mode := ins.HostConfig.NetworkMode
	var primary string
	extra := map[string]map[string]any{}
	if mode != "host" && mode != "none" && !strings.HasPrefix(mode, "container:") {
		primary = mode
		if primary == "" || primary == "default" { primary = "bridge" }
		for netName, ep := range ins.NetworkSettings.Networks {
			e := cleanEndpoint(ep, shortID)
			if netName == primary {
				create["NetworkingConfig"] = map[string]any{"EndpointsConfig": map[string]any{netName: e}}
			} else {
				extra[netName] = e
			}
		}
	}

	wasRunning := ins.State.Running
	oldName := name + "-nimbus-old"
	if wasRunning {
		if _, err := dockerAPIDo("POST", "/containers/"+url.PathEscape(id)+"/stop?t=30", nil, 204, 304); err != nil { return fmt.Errorf("zatrzymanie: %v", err) }
	}
	restoreOld := func() {
		dockerAPIDo("POST", "/containers/"+url.PathEscape(id)+"/rename?name="+url.QueryEscape(name), nil, 204)
		if wasRunning { dockerAPIDo("POST", "/containers/"+url.PathEscape(id)+"/start", nil, 204, 304) }
	}
	if _, err := dockerAPIDo("POST", "/containers/"+url.PathEscape(id)+"/rename?name="+url.QueryEscape(oldName), nil, 204); err != nil {
		if wasRunning { dockerAPIDo("POST", "/containers/"+url.PathEscape(id)+"/start", nil, 204, 304) }
		return fmt.Errorf("zmiana nazwy: %v", err)
	}
	b, err := dockerAPIDo("POST", "/containers/create?name="+url.QueryEscape(name), create, 201)
	if err != nil { restoreOld(); return fmt.Errorf("tworzenie nowego kontenera: %v", err) }
	var created struct{ ID string `json:"Id"` }
	json.Unmarshal(b, &created)
	removeNew := func() { dockerAPIDo("DELETE", "/containers/"+url.PathEscape(created.ID)+"?force=1", nil, 204) }
	for netName, e := range extra {
		if _, err := dockerAPIDo("POST", "/networks/"+url.PathEscape(netName)+"/connect", map[string]any{"Container": created.ID, "EndpointConfig": e}, 200); err != nil {
			removeNew(); restoreOld()
			return fmt.Errorf("podłączenie do sieci %s: %v", netName, err)
		}
	}
	if wasRunning {
		if _, err := dockerAPIDo("POST", "/containers/"+url.PathEscape(created.ID)+"/start", nil, 204, 304); err != nil {
			removeNew(); restoreOld()
			return fmt.Errorf("uruchomienie nowego kontenera: %v — przywrócono poprzedni", err)
		}
	}
	if _, err := dockerAPIDo("DELETE", "/containers/"+url.PathEscape(id)+"?v=0", nil, 204); err != nil {
		return fmt.Errorf("nowy kontener działa, ale nie usunięto starego (%s): %v", oldName, err)
	}
	return nil
}

// updateContainersForImage odtwarza kontenery używające obrazu ref, które działają
// na innej (starszej) wersji niż świeżo pobrana.
func updateContainersForImage(ref string) []dockerContainerUpdate {
	return updateContainersForImageFiltered(ref, nil)
}

// updateContainersForImageFiltered jak wyżej, ale tylko dla kontenerów, które
// przepuszcza allow (nil = wszystkie).
func updateContainersForImageFiltered(ref string, allow func(name string) bool) []dockerContainerUpdate {
	res := []dockerContainerUpdate{}
	b, err := dockerAPIDo("GET", "/images/"+url.PathEscape(ref)+"/json", nil, 200)
	if err != nil { return res }
	var img struct{ ID string `json:"Id"` }
	json.Unmarshal(b, &img)
	b, err = dockerAPIDo("GET", "/containers/json?all=1", nil, 200)
	if err != nil { return res }
	var list []struct {
		ID      string            `json:"Id"`
		Names   []string          `json:"Names"`
		Image   string            `json:"Image"`
		ImageID string            `json:"ImageID"`
		Labels  map[string]string `json:"Labels"`
	}
	json.Unmarshal(b, &list)
	want := normalizeImageRef(ref)
	done := map[string]bool{} // usługi compose odtwarzane raz
	for _, c := range list {
		if c.ImageID == img.ID || normalizeImageRef(c.Image) != want { continue }
		name := c.ID
		if len(c.Names) > 0 { name = strings.TrimPrefix(c.Names[0], "/") }
		if strings.HasSuffix(name, "-nimbus-old") { continue }
		if allow != nil && !allow(name) { continue }
		u := dockerContainerUpdate{Name: name, Status: "updated", Method: "recreate"}
		project, service := c.Labels["com.docker.compose.project"], c.Labels["com.docker.compose.service"]
		files, wd := c.Labels["com.docker.compose.project.config_files"], c.Labels["com.docker.compose.project.working_dir"]
		if project != "" && service != "" && files != "" {
			u.Method = "compose"
			key := project + "/" + service
			if done[key] { continue }
			done[key] = true
			args := []string{"compose", "-p", project}
			for _, f := range strings.Split(files, ",") {
				if f = strings.TrimSpace(f); f != "" {
					if !strings.HasPrefix(f, "/") && wd != "" { f = wd + "/" + f }
					args = append(args, "-f", f)
				}
			}
			args = append(args, "up", "-d", "--no-deps", service)
			if out, err := dockerRun("docker", args...); err != nil {
				u.Status, u.Error = "failed", dockerCommandError(out, err)
			}
		} else if err := recreateContainer(c.ID, ref); err != nil {
			u.Status, u.Error = "failed", err.Error()
		}
		res = append(res, u)
	}
	return res
}
