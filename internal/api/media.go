package api

import (
	"encoding/json"
 "bytes"
 "context"
 "fmt"
 "net/url"
 "os/exec"
 "path/filepath"
	"net/http"
	"os"
	"strings"
	"sync"
	"io"
	"time"
)

const mediaConfigPath = "/etc/nimbus/media.json"
var mediaWriteMu sync.Mutex

type MediaLibrary struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
}

type MediaServer struct {
 ContainerID string `json:"container_id,omitempty"`
 Type string `json:"type,omitempty"`
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Enabled       bool           `json:"enabled"`
	Port          int            `json:"port"`
	APIKey        string         `json:"api_key"`
	URL           string         `json:"url"`
	Version       string         `json:"version"`
	Libraries     []MediaLibrary `json:"libraries"`
	ActiveStreams int            `json:"active_streams"`
	Transcode     bool           `json:"transcode"`
}

type MediaConfig struct {
	Servers []MediaServer `json:"servers"`
	mu      sync.RWMutex
}

var mediaConfig = &MediaConfig{
	Servers: []MediaServer{
		{ID: "jellyfin", Name: "Jellyfin", Port: 8096, URL: "http://localhost:8096", Enabled: false, Version: "—", Libraries: []MediaLibrary{}, ActiveStreams: 0},
		{ID: "plex", Name: "Plex", Port: 32400, URL: "http://localhost:32400", Enabled: false, Version: "—", Libraries: []MediaLibrary{}, ActiveStreams: 0},
		{ID: "emby", Name: "Emby", Port: 8096, URL: "http://localhost:8096", Enabled: false, Version: "—", Libraries: []MediaLibrary{}, ActiveStreams: 0},
		{ID: "navidrome", Name: "Navidrome", Port: 4533, URL: "http://localhost:4533", Enabled: false, Version: "—", Libraries: []MediaLibrary{}, ActiveStreams: 0},
	},
}

var mediaSvcMap = map[string]string{
	"jellyfin":  "jellyfin",
	"plex":      "plexmediaserver",
	"emby":      "emby-server",
	"navidrome": "navidrome",
}

func init() {
	loadMediaConfig()
}

func loadMediaConfig() {
 data, err := os.ReadFile(mediaConfigPath)
 if os.IsNotExist(err) { data, err = os.ReadFile("/etc/nas-panel/media.json") }
 if err != nil { return }
 var servers []MediaServer
 if json.Unmarshal(data, &servers) != nil { return }
 mediaConfig.mu.Lock(); mediaConfig.Servers = servers; mediaConfig.mu.Unlock()
}
func mediaSnapshot() []MediaServer {
 mediaConfig.mu.RLock(); defer mediaConfig.mu.RUnlock()
 return append([]MediaServer(nil), mediaConfig.Servers...)
}
func writeMediaConfig(servers []MediaServer) error {
 data, err := json.MarshalIndent(servers, "", "  "); if err != nil { return err }
 if err = os.MkdirAll(filepath.Dir(mediaConfigPath), 0755); err != nil { return err }
 f, err := os.CreateTemp(filepath.Dir(mediaConfigPath), ".media-*"); if err != nil { return err }
 name := f.Name(); defer os.Remove(name)
 if _, err = f.Write(data); err != nil { f.Close(); return err }
 if err = f.Close(); err != nil { return err }
 return os.Rename(name, mediaConfigPath)
}
func saveMediaConfig() error {
 mediaWriteMu.Lock(); defer mediaWriteMu.Unlock()
 return writeMediaConfig(mediaSnapshot())
}
func replaceMediaConfig(servers []MediaServer) error {
 mediaWriteMu.Lock(); defer mediaWriteMu.Unlock()
 if err := writeMediaConfig(servers); err != nil { return err }
 mediaConfig.mu.Lock(); mediaConfig.Servers = servers; mediaConfig.mu.Unlock()
 return nil
}
func updateServerInConfig(id string, updater func(*MediaServer)) error {
 mediaWriteMu.Lock(); defer mediaWriteMu.Unlock()
 servers := mediaSnapshot()
 for i := range servers { if servers[i].ID == id { updater(&servers[i]); break } }
 if err := writeMediaConfig(servers); err != nil { return err }
 mediaConfig.mu.Lock(); mediaConfig.Servers = servers; mediaConfig.mu.Unlock()
 return nil
}
func removeMediaServer(id string) error {
 mediaWriteMu.Lock(); defer mediaWriteMu.Unlock()
 servers:=mediaSnapshot(); next:=make([]MediaServer,0,len(servers))
 for _,server:=range servers {if server.ID!=id {next=append(next,server)}}
 if len(next)==len(servers){return fmt.Errorf("Nie znaleziono połączenia: %s",id)}
 if err:=writeMediaConfig(next);err!=nil{return err}
 mediaConfig.mu.Lock();mediaConfig.Servers=next;mediaConfig.mu.Unlock()
 return nil
}
func mediaSystemctl(args ...string) (string,error) {
 ctx,cancel := context.WithTimeout(context.Background(),20*time.Second); defer cancel()
 out,err := exec.CommandContext(ctx,"systemctl",args...).CombinedOutput()
 if err != nil { return string(out), fmt.Errorf("systemctl: %s (%v)",strings.TrimSpace(string(out)),err) }
 return strings.TrimSpace(string(out)),nil
}
func mediaManaged(server MediaServer) bool {
 u,err := url.Parse(server.URL); if err != nil { return false }
 host := u.Hostname(); _,known := mediaSvcMap[server.ID]
 return known && (host == "localhost" || host == "127.0.0.1" || host == "::1")
}
func mediaInstallation(server MediaServer, active bool) (any,bool,string) {
 if server.ContainerID!=""{c,err:=inspectMediaContainer(server.ContainerID);if err!=nil{return nil,false,""};return true,true,c.HostConfig.RestartPolicy.Name}
 if !mediaManaged(server) { if active { return true,false,"" }; return nil,false,"" }
 svc:=mediaSvcMap[server.ID]
 state,err:=mediaSystemctl("show","--property=LoadState","--value",svc)
 if strings.TrimSpace(state)=="not-found" { return false,false,"" }
 if err != nil { return nil,false,"" }
 installed:=state!=""
 autostart,_:=mediaSystemctl("is-enabled",svc)
 return installed,installed,autostart
}

// Sprawdza czy serwer odpowiada na HTTP
func checkMediaServerHTTP(url string, timeout time.Duration) bool {
	client := http.Client{Timeout: timeout}
	resp, err := client.Get(url)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == 200 || resp.StatusCode == 302 || resp.StatusCode == 401
}

// Pobiera wersję serwera przez API
func getMediaServerVersion(server *MediaServer) string {
	if server.URL == "" {
		return "—"
	}
	
	var url string
	switch mediaServerKind(*server) {
	case "jellyfin":
		url = server.URL + "/System/Info"
		if server.APIKey != "" {
			url += "?api_key=" + server.APIKey
		}
	case "plex":
		url = server.URL + "/identity"
	case "emby":
		url = server.URL + "/emby/System/Info"
		if server.APIKey != "" {
			url += "?api_key=" + server.APIKey
		}
	default:
		return "—"
	}
	
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return "—"
	}
	defer resp.Body.Close()
	
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "—"
	}
	
	switch mediaServerKind(*server) {
	case "jellyfin":
		var info struct { Version string `json:"Version"` }
		if json.Unmarshal(body, &info) == nil && info.Version != "" {
			return info.Version
		}
	case "plex":
		version := resp.Header.Get("X-Plex-Version")
		if version != "" {
			return version
		}
	case "emby":
		var info struct { Version string `json:"Version"` }
		if json.Unmarshal(body, &info) == nil && info.Version != "" {
			return info.Version
		}
	}
	return "—"
}

// Pobiera aktywne strumienie
func getActiveStreams(server *MediaServer) int {
	if server.URL == "" || server.APIKey == "" {
		return 0
	}
	
	var url string
	switch mediaServerKind(*server) {
	case "jellyfin":
		url = server.URL + "/Sessions?api_key=" + server.APIKey
	case "plex":
		url = server.URL + "/status/sessions?X-Plex-Token=" + server.APIKey
	case "emby":
		url = server.URL + "/emby/Sessions?api_key=" + server.APIKey
	default:
		return 0
	}
	
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0
	}
	
	switch mediaServerKind(*server) {
	case "jellyfin", "emby":
		var sessions []interface{}
		if json.Unmarshal(body, &sessions) == nil {
			return len(sessions)
		}
	case "plex":
		var sessions struct {
			MediaContainer struct {
				Metadata []interface{} `json:"Metadata"`
			} `json:"MediaContainer"`
		}
		if json.Unmarshal(body, &sessions) == nil {
			return len(sessions.MediaContainer.Metadata)
		}
	}
	return 0
}

func (s *Server) handleMediaHealth(w http.ResponseWriter, r *http.Request) {
	jsonOK(w, map[string]any{"ok": true})
}

func (s *Server) handleMediaConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		mediaConfig.mu.RLock()
		defer mediaConfig.mu.RUnlock()
		jsonOK(w, map[string]any{"servers": mediaConfig.Servers})

	case http.MethodPost:
		var req struct {
			Servers []MediaServer `json:"servers"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonErr(w, "invalid request", http.StatusBadRequest)
			return
		}
        seen := map[string]bool{}
        for _,server := range req.Servers {
         if server.ID == "" || seen[server.ID] { jsonErr(w,"Nieprawidłowy lub powtórzony identyfikator",400); return }; seen[server.ID]=true
         u,err:=url.Parse(server.URL); if err!=nil || (u.Scheme!="http"&&u.Scheme!="https") || u.Host=="" { jsonErr(w,"Nieprawidłowy adres serwera",400); return }
        }
        if err:=replaceMediaConfig(req.Servers);err!=nil { jsonErr(w,err.Error(),500);return }
		jsonOK(w, map[string]string{"status": "ok"})

	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleMediaStatusAll(w http.ResponseWriter, r *http.Request) {
	servers := mediaSnapshot()

	result := map[string]any{}
	for _, svr := range servers {
		// Sprawdź czy serwer odpowiada na HTTP
		url := strings.TrimSuffix(svr.URL, "/")
		healthURL := url
		switch mediaServerKind(svr) {
		case "jellyfin":
			healthURL = url + "/health"
		case "plex":
			healthURL = url + "/identity"
		case "emby":
			healthURL = url + "/emby/System/Info"
		default:
			healthURL = url
		}
		
		isActive := checkMediaServerHTTP(healthURL, 2*time.Second)
		
		// Pobierz wersję
		version := svr.Version
		if isActive {
			version = getMediaServerVersion(&svr)
		}
		
		// Pobierz aktywne strumienie
		activeStreams := 0
		if isActive && svr.APIKey != "" {
			activeStreams = getActiveStreams(&svr)
		}
		
		installed,managed,autostart := mediaInstallation(svr,isActive)
		result[svr.ID] = map[string]any{
			"active":         isActive,
			"installed": installed,
 "managed": managed,
 "autostart": autostart,
			"version":        version,
			"active_streams": activeStreams,
			"port":           svr.Port,
			"url":            svr.URL,
			"name":           svr.Name,
		}
	}
	

	
	jsonOK(w, result)
}

func (s *Server) handleMediaStatusSingle(w http.ResponseWriter, r *http.Request) {
	svcID := strings.TrimPrefix(r.URL.Path, "/api/media/status/")
	
	mediaConfig.mu.RLock()
	defer mediaConfig.mu.RUnlock()
	
	var server *MediaServer
	for i := range mediaConfig.Servers {
		if mediaConfig.Servers[i].ID == svcID {
			server = &mediaConfig.Servers[i]
			break
		}
	}
	
	if server == nil {
		jsonErr(w, "service not found", http.StatusNotFound)
		return
	}
	
	// Sprawdź status
	url := strings.TrimSuffix(server.URL, "/")
	healthURL := url
	switch mediaServerKind(*server) {
	case "jellyfin":
		healthURL = url + "/health"
	case "plex":
		healthURL = url + "/identity"
	case "emby":
		healthURL = url + "/emby/System/Info"
	default:
		healthURL = url
	}
	
	isActive := checkMediaServerHTTP(healthURL, 2*time.Second)
	version := getMediaServerVersion(server)
	activeStreams := 0
	if isActive && server.APIKey != "" {
		activeStreams = getActiveStreams(server)
	}
	
	jsonOK(w, map[string]any{
		"active":         isActive,
		"installed":      true,
		"version":        version,
		"port":           server.Port,
		"url":            server.URL,
		"active_streams": activeStreams,
		"libraries":      server.Libraries,
	})
}

func (s *Server) handleMediaItem(w http.ResponseWriter, r *http.Request) {
	// /api/media/:serviceId/:action
	path := strings.TrimPrefix(r.URL.Path, "/api/media/")
	parts := strings.SplitN(path, "/", 2)
	svcID := parts[0]
	action := ""
	if len(parts) > 1 {
		action = parts[1]
	}

	mediaConfig.mu.RLock()
	var server *MediaServer
	for i := range mediaConfig.Servers {
		if mediaConfig.Servers[i].ID == svcID {
			copy := mediaConfig.Servers[i]
 server = &copy
			break
		}
	}
	mediaConfig.mu.RUnlock()

	if server == nil {
		jsonErr(w, "unknown service: "+svcID, http.StatusBadRequest)
		return
	}

	switch action {
	case "status":
		url := strings.TrimSuffix(server.URL, "/")
		healthURL := url
		switch mediaServerKind(*server) {
		case "jellyfin":
			healthURL = url + "/health"
		case "plex":
			healthURL = url + "/identity"
		case "emby":
			healthURL = url + "/emby/System/Info"
		default:
			healthURL = url
		}
		isActive := checkMediaServerHTTP(healthURL, 2*time.Second)
		jsonOK(w, map[string]any{
			"active":    isActive,
			"installed": true,
			"version":   server.Version,
		})

 case "start", "stop", "restart", "enable", "disable":
  if r.Method != http.MethodPost { jsonErr(w,"method not allowed",405); return }
  if server.ContainerID!="" {
   if action!="start"&&action!="stop"&&action!="restart"{jsonErr(w,"Politykę restartu kontenera zmień w Dockerze",400);return}
   if _,err:=inspectMediaContainer(server.ContainerID);err!=nil{jsonErr(w,err.Error(),400);return}
   if _,err:=mediaDocker(action,server.ContainerID);err!=nil{jsonErr(w,err.Error(),500);return};jsonOK(w,map[string]string{"status":"ok"});return
  }
  if !mediaManaged(*server) { jsonErr(w,"Sterowanie dostępne tylko dla lokalnej usługi systemd",400); return }
  out,err:=mediaSystemctl(action,mediaSvcMap[svcID])
  if err!=nil { jsonErr(w,err.Error(),500);return }
  jsonOK(w,map[string]any{"status":"ok","output":out})

	case "config":
		switch r.Method {
        case http.MethodDelete:
            if err:=removeMediaServer(svcID);err!=nil{jsonErr(w,err.Error(),500);return}
            jsonOK(w,map[string]string{"status":"deleted","id":svcID})
		case http.MethodGet:
			jsonOK(w, server)
		case http.MethodPost:
			var updated MediaServer
			if err := json.NewDecoder(r.Body).Decode(&updated); err != nil {
				jsonErr(w, "invalid request", http.StatusBadRequest)
				return
			}
			err := updateServerInConfig(svcID, func(s *MediaServer) {
				s.Name = updated.Name
				s.Port = updated.Port
				s.APIKey = updated.APIKey
				s.URL = updated.URL
				s.Libraries = updated.Libraries
			})
            if err != nil { jsonErr(w,err.Error(),500);return }
			jsonOK(w, map[string]string{"status": "ok"})
		default:
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		}

	default:
		jsonOK(w, map[string]any{"service": svcID, "action": action})
	}
}

func (s *Server) handleMediaSync(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// Synchronizacja konfiguracji mediów
	saveMediaConfig()
	jsonOK(w, map[string]string{"status": "ok"})
}

func (s *Server) handleMediaLibraries(w http.ResponseWriter, r *http.Request) {
	svcID := strings.TrimPrefix(r.URL.Path, "/api/media/libraries/")
	
	mediaConfig.mu.RLock()
	defer mediaConfig.mu.RUnlock()
	
	var server *MediaServer
	for i := range mediaConfig.Servers {
		if mediaConfig.Servers[i].ID == svcID {
			server = &mediaConfig.Servers[i]
			break
		}
	}
	
	if server == nil {
		jsonErr(w, "service not found", http.StatusNotFound)
		return
	}
	
	switch r.Method {
	case http.MethodGet:
		jsonOK(w, map[string]any{"libraries": server.Libraries})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// Proxy known media API operations so tokens, localhost addresses and CORS stay on the NAS.
func (s *Server) handleMediaProxy(w http.ResponseWriter,r *http.Request) {
 id:=strings.TrimPrefix(r.URL.Path,"/api/media/proxy/")
 var server *MediaServer
 for _,v:=range mediaSnapshot(){ if v.ID==id {copy:=v;server=&copy;break} }
 if server==nil {jsonErr(w,"Nieznany serwer",404);return}
 if server.APIKey=="" {jsonErr(w,"Skonfiguruj klucz API serwera",400);return}
 kind:=mediaServerKind(*server)
 base,err:=url.Parse(strings.TrimRight(server.URL,"/"));if err!=nil||(base.Scheme!="http"&&base.Scheme!="https"){jsonErr(w,"Nieprawidłowy adres serwera",400);return}
 action:=r.URL.Query().Get("action");item:=r.URL.Query().Get("id")
 plex:=strings.Contains(kind,"plex");emby:=strings.Contains(kind,"emby");jelly:=strings.Contains(kind,"jellyfin")
 if !plex&&!emby&&!jelly {jsonErr(w,"Ta aplikacja nie obsługuje tej operacji API w Nimbusie",400);return}
 method:=http.MethodGet;path:="";var body []byte
 switch action {
 case "path-add","path-remove":
  if !jelly||r.Method!=http.MethodPost{jsonErr(w,"Edycja folderów dostępna dla Jellyfin",400);return}
  var input struct{Name string;Path string}
  if json.NewDecoder(http.MaxBytesReader(w,r.Body,8192)).Decode(&input)!=nil||strings.TrimSpace(input.Name)==""||!strings.HasPrefix(input.Path,"/"){jsonErr(w,"Podaj bibliotekę i bezwzględną ścieżkę folderu",400);return}
  path="/Library/VirtualFolders/Paths";method=http.MethodPost
  if action=="path-add"{body,_=json.Marshal(map[string]any{"Name":input.Name,"Path":input.Path});path+="?refreshLibrary=true"}else{method=http.MethodDelete;path+="?"+url.Values{"name":{input.Name},"path":{input.Path},"refreshLibrary":{"true"}}.Encode()}
 case "sessions": path="/Sessions";if plex{path="/status/sessions"}
 case "libraries":path="/Library/VirtualFolders";if plex{path="/library/sections"}
 case "refresh":
  if r.Method!=http.MethodPost{jsonErr(w,"method not allowed",405);return};method=http.MethodPost;path="/Library/Refresh"
  if plex {if item==""{jsonErr(w,"Brak identyfikatora biblioteki",400);return};path="/library/sections/"+url.PathEscape(item)+"/refresh";method=http.MethodGet}
 case "stop":
  if r.Method!=http.MethodPost||plex||item==""{jsonErr(w,"Nieobsługiwana operacja",400);return};method=http.MethodPost;path="/Sessions/"+url.PathEscape(item)+"/Playing/Stop"
 default:jsonErr(w,"Nieznana operacja",400);return
 }
 if (action=="sessions"||action=="libraries")&&r.Method!=http.MethodGet{jsonErr(w,"method not allowed",405);return}
 if emby{path="/emby"+path}
 target:=strings.TrimRight(base.String(),"/")+path
 req,err:=http.NewRequestWithContext(r.Context(),method,target,bytes.NewReader(body));if err!=nil{jsonErr(w,"Nieprawidłowe żądanie",400);return}
 req.Header.Set("Accept","application/json");if body!=nil{req.Header.Set("Content-Type","application/json")}
 if plex{req.Header.Set("X-Plex-Token",server.APIKey)}else{req.Header.Set("X-Emby-Token",server.APIKey)}
 client:=http.Client{Timeout:12*time.Second,CheckRedirect:func(req *http.Request,via []*http.Request)error{return http.ErrUseLastResponse}}
 resp,err:=client.Do(req);if err!=nil{jsonErr(w,"Nie udało się połączyć z API serwera mediów",502);return};defer resp.Body.Close()
 if resp.StatusCode<200||resp.StatusCode>=300{jsonErr(w,fmt.Sprintf("API serwera mediów: HTTP %d",resp.StatusCode),502);return}
 if action=="refresh"||action=="stop"||action=="path-add"||action=="path-remove"{jsonOK(w,map[string]bool{"ok":true});return}
 w.Header().Set("Content-Type","application/json");io.Copy(w,io.LimitReader(resp.Body,10<<20))
}
