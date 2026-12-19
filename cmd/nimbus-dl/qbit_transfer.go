package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type qbitTransferFile struct {
	Name string `json:"name"`
	Size int64 `json:"size"`
	Priority int `json:"priority"`
	Progress float64 `json:"progress"`
}
type nodeTransferJob struct {
	ID string `json:"id"`
	Status string `json:"status"`
	Files []string `json:"files"`
	Error string `json:"error"`
	SHA256 map[string]string `json:"sha256"`
	ProgressPercent float64 `json:"progress_percent"`
	TransferredBytes int64 `json:"transferred_bytes"`
	TotalBytes int64 `json:"total_bytes"`
	SpeedBytesPerSec int64 `json:"speed_bytes_per_sec"`
}
type nodeTransferEnvelope struct { Job nodeTransferJob `json:"job"` }
type qbitTransferRecord struct {
	Status string `json:"status"`
	CommandID int64 `json:"command_id,omitempty"`
	StagingPath string `json:"-"`
	UpdatedAt time.Time `json:"updated_at"`
	Error string `json:"error,omitempty"`
	ImportedPath string `json:"imported_path,omitempty"`
	DownloadID string `json:"download_id,omitempty"`
	ServiceID string `json:"service_id,omitempty"`
	MovieID int64 `json:"movie_id,omitempty"`
	MovieTitle string `json:"movie_title,omitempty"`
	MoviePath string `json:"movie_path,omitempty"`
	SeasonNumber int `json:"season_number,omitempty"`
	Files []string `json:"files,omitempty"`
	ProgressPercent float64 `json:"progress_percent,omitempty"`
	TransferredBytes int64 `json:"transferred_bytes,omitempty"`
	TotalBytes int64 `json:"total_bytes,omitempty"`
	SpeedBytesPerSec int64 `json:"speed_bytes_per_sec,omitempty"`
	UploadToken string `json:"upload_token,omitempty"`
	ExpectedFiles map[string]string `json:"expected_files,omitempty"`
}
type qbitTransferState struct {
	mu sync.Mutex
	seen map[string]qbitTransferRecord
}

type qbitPipelineHealth struct {
	LastPollAt time.Time `json:"last_poll_at"`
	LastSuccessAt time.Time `json:"last_success_at,omitempty"`
	Stage string `json:"stage"`
	LastError string `json:"last_error,omitempty"`
	QbitStatus string `json:"qbit_status"`
	AgentStatus string `json:"agent_status"`
	RadarrStatus string `json:"radarr_status"`
	SonarrStatus string `json:"sonarr_status"`
	TorrentCount int `json:"torrent_count"`
	CompletedCount int `json:"completed_count"`
	EligibleCount int `json:"eligible_count"`
}
var qbitHealth = struct { sync.RWMutex; value qbitPipelineHealth }{
	value: qbitPipelineHealth{Stage:"Oczekiwanie na pierwszy cykl", QbitStatus:"Nieznany", AgentStatus:"Nieznany", RadarrStatus:"Nieznany", SonarrStatus:"Nieznany"},
}
func updateQbitHealth(fn func(*qbitPipelineHealth)) {
	qbitHealth.Lock(); defer qbitHealth.Unlock(); fn(&qbitHealth.value)
}
func qbitHealthSnapshot() qbitPipelineHealth {
	qbitHealth.RLock(); defer qbitHealth.RUnlock(); return qbitHealth.value
}
func qbitPipelineFailure(stage string, err error) {
	message := "Nieznany błąd"
	if err != nil { message = err.Error() }
	updateQbitHealth(func(h *qbitPipelineHealth) { h.Stage=stage; h.LastError=message })
}
var qbitTransfer = qbitTransferState{seen: map[string]qbitTransferRecord{}}
func qbitTransferStatePath() string { return filepath.Join(*flagStateDir,"qbit-transfers.json") }
func loadQbitTransferState() {
	b,err:=os.ReadFile(qbitTransferStatePath()); if err!=nil{return}
	var records map[string]qbitTransferRecord
	if json.Unmarshal(b,&records)!=nil{return}
	qbitTransfer.mu.Lock(); qbitTransfer.seen=records; qbitTransfer.mu.Unlock()
}
func saveQbitTransferStateLocked() {
	b,err:=json.MarshalIndent(qbitTransfer.seen,"","  "); if err!=nil{return}
	path:=qbitTransferStatePath(); tmp:=path+".tmp"
	if os.WriteFile(tmp,b,0600)==nil { _=os.Rename(tmp,path) }
}
func setQbitTransfer(id,status,staging string,commandID int64,errText string) {
	qbitTransfer.mu.Lock(); defer qbitTransfer.mu.Unlock()
	r:=qbitTransfer.seen[id]; r.Status=status; r.UpdatedAt=time.Now().UTC()
	if staging!=""{r.StagingPath=staging}; if commandID!=0{r.CommandID=commandID}; r.Error=errText
	qbitTransfer.seen[id]=r; saveQbitTransferStateLocked()
}

func newPinnedAgentClient(c RsyncAgentConfig) (*http.Client, error) {
	pin, err := hexDecodeFingerprint(c.Fingerprint); if err != nil { return nil, err }
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion:tls.VersionTLS12, InsecureSkipVerify:true, VerifyPeerCertificate:func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
		if len(rawCerts)==0 { return fmt.Errorf("agent nie przedstawił certyfikatu") }
		sum:=sha256.Sum256(rawCerts[0]); if !equalBytes(sum[:],pin) { return fmt.Errorf("fingerprint certyfikatu nie zgadza się") }; return nil
	}}}
	return &http.Client{Transport:tr,Timeout:30*time.Minute},nil
}
// qbitUploadURL — adres, pod który Node Agent odsyła pliki. Wcześniej był zaszyty na
// sztywno (http://192.168.31.170:80), więc transfery działały tylko na jednym hoście.
// Kolejność: NIMBUS_UPLOAD_URL, potem lokalny adres IP, z którego widać hosta agenta
// (port panelu z NIMBUS_PORT, domyślnie 80).
func qbitUploadURL(agent RsyncAgentConfig) string {
	if v := strings.TrimSpace(os.Getenv("NIMBUS_UPLOAD_URL")); v != "" { return v }
	port := strings.TrimSpace(os.Getenv("NIMBUS_PORT")); if port == "" { port = "80" }
	host := "127.0.0.1"
	if u, err := url.Parse(agent.URL); err == nil && u.Hostname() != "" {
		if conn, err := net.Dial("udp", net.JoinHostPort(u.Hostname(), "9")); err == nil {
			if la, ok := conn.LocalAddr().(*net.UDPAddr); ok { host = la.IP.String() }
			conn.Close()
		}
	}
	return "http://" + net.JoinHostPort(host, port) + "/api/downloads/qbit-transfers/upload"
}

func agentRequest(c RsyncAgentConfig, method, path string, body any) ([]byte,int,error) {
	client,err:=newPinnedAgentClient(c); if err!=nil{return nil,0,err}
	var rd io.Reader
	if body!=nil { b,e:=json.Marshal(body); if e!=nil{return nil,0,e}; rd=bytes.NewReader(b) }
	req,err:=http.NewRequest(method,strings.TrimRight(c.URL,"/")+path,rd); if err!=nil{return nil,0,err}
	req.Header.Set("Authorization","Bearer "+c.Token); if body!=nil {req.Header.Set("Content-Type","application/json")}
	resp,err:=client.Do(req); if err!=nil{return nil,0,err}; defer resp.Body.Close()
	b,err:=io.ReadAll(io.LimitReader(resp.Body,2<<20)); return b,resp.StatusCode,err
}
func qbitPost(svc ArrService,path string,values url.Values) (int,error) {
	sid,err:=qbitGetSID(svc); if err!=nil{return 0,err}
	req,err:=http.NewRequest(http.MethodPost,strings.TrimRight(svc.URL,"/")+path,strings.NewReader(values.Encode())); if err!=nil{return 0,err}
	req.Header.Set("Content-Type","application/x-www-form-urlencoded"); if sid!="" {req.AddCookie(&http.Cookie{Name:"SID",Value:sid})}
	resp,err:=(&http.Client{Timeout:15*time.Second}).Do(req); if err!=nil{return 0,err}; defer resp.Body.Close(); io.Copy(io.Discard,resp.Body); return resp.StatusCode,nil
}
// qbitDeleteTorrent removes a torrent from qBittorrent and deletes its downloaded data.
// qBittorrent also removes the corresponding torrent metadata from its managed session.
func qbitDeleteTorrent(svc ArrService, hash string) error {
	if strings.TrimSpace(hash)=="" { return fmt.Errorf("brak hash torrenta do usunięcia") }
	status,err:=qbitPost(svc,"/api/v2/torrents/delete",url.Values{
		"hashes": []string{hash},
		"deleteFiles": []string{"true"},
	})
	if err!=nil { return fmt.Errorf("qBittorrent delete request: %w",err) }
	if status!=http.StatusOK { return fmt.Errorf("qBittorrent delete HTTP %d",status) }
	return nil
}

func qbitTorrentFiles(svc ArrService, sid, hash string) ([]qbitTransferFile,error) {
	path:="/api/v2/torrents/files?hash="+url.QueryEscape(hash)
	body,code,err:=qbitGet(svc.URL,path,sid); if err!=nil{return nil,err}; if code!=200{return nil,fmt.Errorf("qBittorrent files HTTP %d",code)}
	var files []qbitTransferFile; if err=json.Unmarshal(body,&files); err!=nil{return nil,err}; return files,nil
}
func qbitSourceRelative(root, contentPath, fileName string) (string,error) {
	if strings.TrimSpace(root)=="" || strings.TrimSpace(contentPath)=="" {
		return "",fmt.Errorf("brak katalogu źródłowego lub content_path z qBittorrent")
	}
	name:=filepath.ToSlash(strings.TrimSpace(fileName))
	if name=="" || filepath.IsAbs(filepath.FromSlash(name)) || strings.Contains(name,"\\") {
		return "",fmt.Errorf("nieprawidłowa ścieżka pliku torrent: %q",fileName)
	}
	for _,part:=range strings.Split(name,"/") {
		if part==".." || part=="." || part=="" { return "",fmt.Errorf("nieprawidłowa ścieżka pliku torrent: %q",fileName) }
	}
	rootAbs,err:=filepath.Abs(filepath.Clean(root)); if err!=nil{return "",err}
	contentAbs,err:=filepath.Abs(filepath.Clean(contentPath)); if err!=nil{return "",err}
	// qBittorrent's content_path is the complete file path for single-file
	// torrents and the release directory for multi-file torrents. Do not stat
	// it on Nimbus: qBittorrent and the Node Agent may see the same mount while
	// the Nimbus process itself runs in a different container namespace.
	candidate:=contentAbs
	if filepath.Base(contentAbs)==filepath.Base(filepath.FromSlash(name)) {
		// Single-file torrent: content_path already names the file.
	} else {
		candidate=filepath.Join(contentAbs,filepath.FromSlash(name))
		// Some qBittorrent versions include the release directory in file.name
		// even though content_path already points at that directory.
		parts:=strings.Split(name,"/")
		if len(parts)>1 && parts[0]==filepath.Base(contentAbs) {
			candidate=filepath.Join(filepath.Dir(contentAbs),filepath.FromSlash(name))
		}
	}
	candidate,err=filepath.Abs(filepath.Clean(candidate)); if err!=nil{return "",err}
	rel,err:=filepath.Rel(rootAbs,candidate)
	if err!=nil || rel=="." || rel==".." || strings.HasPrefix(rel,".."+string(filepath.Separator)) {
		return "",fmt.Errorf("plik %q poza katalogiem źródłowym %q",candidate,rootAbs)
	}
	return filepath.ToSlash(rel),nil
}
func hashLocalFile(path string) (string,error) { f,err:=os.Open(path); if err!=nil{return "",err}; defer f.Close(); h:=sha256.New(); if _,err=io.Copy(h,f); err!=nil{return "",err}; return hex.EncodeToString(h.Sum(nil)),nil }
func qbitTransferPollInterval() time.Duration {
	qbitTransfer.mu.Lock()
	defer qbitTransfer.mu.Unlock()
	interval := 30 * time.Second
	for _, record := range qbitTransfer.seen {
		switch record.Status {
		case "starting", "running":
			return 3 * time.Second
		case "refresh-running":
			interval = 10 * time.Second
		case "scan-wait", "destination-error", "retry", "cleanup-error", "cleanup-running":
			// These states need retry/reconciliation, not a live progress refresh.
			if interval > 30*time.Second {
				interval = 30 * time.Second
			}
		}
	}
	return interval
}

func qbitTransferPoller() {
	loadQbitTransferState()
	runQbitTransferPass()
	for {
		time.Sleep(qbitTransferPollInterval())
		runQbitTransferPass()
	}
}
func runQbitTransferPass() {
	updateQbitHealth(func(h *qbitPipelineHealth) { h.LastPollAt=time.Now().UTC(); h.Stage="Sprawdzanie konfiguracji"; h.LastError=""; h.TorrentCount=0; h.EligibleCount=0 })
	agent:=loadRsyncAgentConfig(); if !agent.Enabled || agent.Token=="" || agent.Fingerprint=="" {
		qbitPipelineFailure("Node Agent nie jest skonfigurowany", fmt.Errorf("włącz Node Agent i uzupełnij token oraz fingerprint certyfikatu")); return
	}
	updateQbitHealth(func(h *qbitPipelineHealth) { h.AgentStatus="Skonfigurowany"; h.Stage="Łączenie z usługami" })
	cfg:=loadArrConfig(); var qbit,radarr,sonarr *ArrService
	for i:=range cfg.Services { s:=&cfg.Services[i]; if !s.Enabled {continue}; if s.ID=="qbit"{qbit=s}; if s.ID=="radarr" && s.APIKey!="" {radarr=s}; if s.ID=="sonarr" && s.APIKey!="" {sonarr=s} }
	if qbit==nil { qbitPipelineFailure("Brak integracji qBittorrent", fmt.Errorf("włącz integrację qBittorrent w ustawieniach")); return }
	if radarr==nil && sonarr==nil { qbitPipelineFailure("Brak integracji Radarr/Sonarr", fmt.Errorf("włącz Radarr lub Sonarr i uzupełnij API key")); return }
	updateQbitHealth(func(h *qbitPipelineHealth) { h.RadarrStatus="Nie skonfigurowany"; if radarr!=nil {h.RadarrStatus="Skonfigurowany"}; h.SonarrStatus="Nie skonfigurowany"; if sonarr!=nil {h.SonarrStatus="Skonfigurowany"}; h.Stage="Łączenie z qBittorrent" })
	sid,err:=qbitGetSID(*qbit); if err!=nil { updateQbitHealth(func(h *qbitPipelineHealth){h.QbitStatus="Błąd połączenia"}); qbitPipelineFailure("Nie można zalogować się do qBittorrent",err); return }
	updateQbitHealth(func(h *qbitPipelineHealth) { h.QbitStatus="Połączono"; h.Stage="Pobieranie listy torrentów" })
	body,code,err:=qbitGet(qbit.URL,"/api/v2/torrents/info",sid); if err!=nil { qbitPipelineFailure("Błąd odczytu qBittorrent",err); return }; if code!=200 { qbitPipelineFailure("qBittorrent zwrócił błąd",fmt.Errorf("HTTP %d",code)); return }
	var torrents []struct{ Hash string `json:"hash"`; Name string `json:"name"`; ContentPath string `json:"content_path"`; SavePath string `json:"save_path"`; State string `json:"state"`; Progress float64 `json:"progress"` }
	if err=json.Unmarshal(body,&torrents); err!=nil { qbitPipelineFailure("Nieprawidłowa odpowiedź qBittorrent",err); return }
	// Delete only torrents whose files have already been verified and indexed by Radarr.
	// Recover cleanup after a restart: "cleanup-running" is retried, and a missing hash
	// means qBittorrent has already removed the torrent and its data.
	present:=make(map[string]bool,len(torrents))
	for _,t:=range torrents { present[strings.ToLower(t.Hash)]=true }
	qbitTransfer.mu.Lock()
	cleanupPending:=make(map[string]qbitTransferRecord)
	for id,record:=range qbitTransfer.seen {
		if record.Status=="imported" || record.Status=="cleanup-error" || record.Status=="cleanup-running" {
			cleanupPending[id]=record
		}
	}
	qbitTransfer.mu.Unlock()
	for id,record:=range cleanupPending {
		hash:=strings.TrimSpace(record.DownloadID)
		if hash=="" {
			setQbitTransfer(id,"cleanup-error","",0,"Brak hash torrenta — nie można bezpiecznie usunąć źródła")
			continue
		}
		if !present[strings.ToLower(hash)] {
			setQbitTransfer(id,"cleaned","",0,"")
			continue
		}
		setQbitTransfer(id,"cleanup-running","",0,"")
		if deleteErr:=qbitDeleteTorrent(*qbit,hash); deleteErr!=nil {
			setQbitTransfer(id,"cleanup-error","",0,deleteErr.Error())
			updateQbitHealth(func(h *qbitPipelineHealth){h.Stage="Import zakończony, błąd usuwania torrenta";h.LastError=deleteErr.Error()})
			continue
		}
		setQbitTransfer(id,"cleaned","",0,"")
	}
	completed,eligible:=0,0
	for _,t:=range torrents {
		if t.Progress >= 0.999999 { completed++ }
		if qbitReadyForImport(t.Progress,t.State) { eligible++ }
	}
	updateQbitHealth(func(h *qbitPipelineHealth) { h.TorrentCount=len(torrents); h.CompletedCount=completed; h.EligibleCount=eligible; h.LastSuccessAt=time.Now().UTC(); h.Stage="Analiza ukończonych torrentów" })
	root:=strings.TrimSpace(os.Getenv("NIMBUS_QBIT_SOURCE_ROOT")); if root=="" {root="/root/Downloads"}
	for _,t:=range torrents {
		if !qbitReadyForImport(t.Progress,t.State) || len(t.Hash)<12 {continue}
		id:=qbitTaskID(t.Hash)
		qbitTransfer.mu.Lock(); previous:=qbitTransfer.seen[id]; existing:=previous.Status; qbitTransfer.mu.Unlock()
		// scan-wait is only valid while every expected destination file still exists.
		// If a previous attempt left no file (or a partial set), retry the transfer
		// instead of waiting forever for Radarr to index something that is not there.
		if existing=="scan-wait" || existing=="destination-error" {
			allPresent:=len(previous.ExpectedFiles)>0
			for path:=range previous.ExpectedFiles {
				// Files were SHA-256 verified before entering scan-wait. While
				// Radarr/Sonarr indexes them, only check that they still exist;
				// re-hashing multi-GB media files every poll caused needless CPU
				// and disk I/O. destination-error has no complete verified set,
				// so it naturally falls through to retry when ExpectedFiles is empty.
				_, statErr := os.Stat(path)
				if statErr != nil { allPresent=false; break }
			}
			if !allPresent {
				qbitTransfer.mu.Lock()
				current:=qbitTransfer.seen[id]
				current.Status="retry"
				current.Error="Brak kompletnego pliku w katalogu Radarr — ponawiam tworzenie katalogu i transfer"
				current.ImportedPath=""
				current.ExpectedFiles=nil
				current.UpdatedAt=time.Now().UTC()
				qbitTransfer.seen[id]=current
				saveQbitTransferStateLocked()
				qbitTransfer.mu.Unlock()
				existing="retry"
			}
		}
		if existing=="starting" || existing=="running" || existing=="verified" || existing=="command-running" || existing=="refresh-running" || existing=="scan-wait" || existing=="destination-error" || existing=="movie-path-error" || existing=="imported" || existing=="cleanup-running" || existing=="cleanup-error" || existing=="cleaned" || existing=="scanned" || existing=="scan-completed-no-import" || existing=="import-error" || existing=="error" || existing=="verify-error" {continue}
		updateQbitHealth(func(h *qbitPipelineHealth) { h.Stage="Odczyt plików ukończonego torrentu" })
		files,err:=qbitTorrentFiles(*qbit,sid,t.Hash); if err!=nil { setQbitTransfer(id,"retry","",0,err.Error()); continue }; if len(files)==0||len(files)>100 { setQbitTransfer(id,"retry","",0,"Nieprawidłowa liczba plików torrentu"); continue }
		relative:=make([]string,0,len(files)); var pathErr error
		for _,f:=range files {
			if f.Priority==0 || f.Progress<1 {continue}
			rel,e:=qbitSourceRelative(root,t.ContentPath,f.Name)
			if e!=nil {pathErr=fmt.Errorf("%s: %w",f.Name,e);break}
			relative=append(relative,rel)
		}
		if pathErr!=nil { setQbitTransfer(id,"retry","",0,"Nie można wyznaczyć ścieżki źródłowej: "+pathErr.Error()); continue }
		if len(relative)==0 { setQbitTransfer(id,"retry","",0,"qBittorrent nie zwrócił żadnego ukończonego pliku o priorytecie większym od zera"); continue }
		updateQbitHealth(func(h *qbitPipelineHealth) { h.Stage="Przekazywanie plików do Node Agenta" })
		setQbitTransfer(id,"starting","",0,"")
		qbitTransfer.mu.Lock(); rec:=qbitTransfer.seen[id]; rec.DownloadID=t.Hash; qbitTransfer.seen[id]=rec; saveQbitTransferStateLocked(); qbitTransfer.mu.Unlock()
		downloadID:=strings.TrimSpace(t.Hash)
		serviceID,mediaID,mediaTitle,mediaPath,seasonNumber,matchErr:=findArrTargetForDownload(radarr,sonarr,downloadID)
		if matchErr!=nil { setQbitTransfer(id,"movie-match-error","",0,matchErr.Error()); continue }
		if !filepath.IsAbs(mediaPath) || filepath.Base(filepath.Clean(mediaPath))=="." { setQbitTransfer(id,"movie-path-error","",0,serviceID+" zwrócił nieprawidłową ścieżkę docelową"); continue }
		destination:=filepath.Base(filepath.Clean(mediaPath))
		qbitTransfer.mu.Lock(); rec=qbitTransfer.seen[id]; rec.DownloadID=t.Hash; rec.ServiceID=serviceID; rec.MovieID=mediaID; rec.MovieTitle=mediaTitle; rec.MoviePath=filepath.Clean(mediaPath); rec.SeasonNumber=seasonNumber; qbitTransfer.seen[id]=rec; saveQbitTransferStateLocked(); qbitTransfer.mu.Unlock()
		uploadToken:=make([]byte,32); if _,e:=rand.Read(uploadToken); e!=nil { setQbitTransfer(id,"retry","",0,e.Error()); continue }
		tokenValue:=hex.EncodeToString(uploadToken)
		qbitTransfer.mu.Lock(); rec=qbitTransfer.seen[id]; rec.UploadToken=tokenValue; qbitTransfer.seen[id]=rec; saveQbitTransferStateLocked(); qbitTransfer.mu.Unlock()
		startBody,startCode,startErr:=agentRequest(agent,http.MethodPost,"/api/v1/transfers",map[string]any{"id":id,"files":relative,"destination":destination,"upload_url":qbitUploadURL(agent),"upload_token":tokenValue})
		if startErr!=nil { updateQbitHealth(func(h *qbitPipelineHealth){h.AgentStatus="Błąd połączenia"}); setQbitTransfer(id,"retry","",0,startErr.Error()); continue }
		updateQbitHealth(func(h *qbitPipelineHealth){h.AgentStatus="Połączono"})
		if startCode!=http.StatusAccepted {
			message:=fmt.Sprintf("Node Agent HTTP %d",startCode)
			var responseBody map[string]any
			if json.Unmarshal(startBody,&responseBody)==nil {
				if detail,ok:=responseBody["error"].(string); ok && strings.TrimSpace(detail)!="" { message=detail }
			}
			setQbitTransfer(id,"retry","",0,message)
			updateQbitHealth(func(h *qbitPipelineHealth){h.Stage="Node Agent odrzucił transfer";h.LastError=message})
			continue
		}
		_ = startBody
		setQbitTransfer(id,"running","",0,"")
		qbitTransfer.mu.Lock(); rec=qbitTransfer.seen[id]; rec.Files=append([]string(nil),relative...); qbitTransfer.seen[id]=rec; saveQbitTransferStateLocked(); qbitTransfer.mu.Unlock()
	}
	updateQbitHealth(func(h *qbitPipelineHealth) { h.Stage="Monitorowanie transferów i importu"; h.LastSuccessAt=time.Now().UTC() })
	// Poll Radarr RefreshMovie / Sonarr RescanSeries commands and verify indexed files.
	qbitTransfer.mu.Lock()
	pending:=make(map[string]qbitTransferRecord)
	for id,record:=range qbitTransfer.seen { if record.Status=="refresh-running" && record.CommandID>0 { pending[id]=record } }
	qbitTransfer.mu.Unlock()
	for id,record:=range pending {
		svc:=radarr; if record.ServiceID=="sonarr" {svc=sonarr}; if svc==nil {continue}
		data,code,e:=arrHTTPGet(svc.URL,fmt.Sprintf("/api/v3/command/%d",record.CommandID),svc.APIKey)
		if e!=nil || code!=200 {continue}
		var cmd struct {Status string; ErrorMessage string}
		if json.Unmarshal(data,&cmd)!=nil {continue}
		switch strings.ToLower(cmd.Status) {
		case "failed": setQbitTransfer(id,"refresh-error",record.StagingPath,record.CommandID,cmd.ErrorMessage)
		case "completed":
			if arrTransferFilesIndexed(svc,record) {setQbitTransfer(id,"imported","",record.CommandID,"")} else {setQbitTransfer(id,"scan-wait","",record.CommandID,"Pliki są na dysku, "+strings.ToUpper(record.ServiceID)+" jeszcze ich nie zaindeksował")}
		}
	}
	// Recheck scan-wait records without issuing another scan command.
	qbitTransfer.mu.Lock()
	scanPending:=make(map[string]qbitTransferRecord)
	for id,record:=range qbitTransfer.seen {if record.Status=="scan-wait" {scanPending[id]=record}}
	qbitTransfer.mu.Unlock()
	for id,record:=range scanPending {
		svc:=radarr; if record.ServiceID=="sonarr" {svc=sonarr}; if svc==nil {continue}
		if arrTransferFilesIndexed(svc,record) {setQbitTransfer(id,"imported","",record.CommandID,"")}
	}
	// Poll Node Agent and verify each uploaded file at the exact host path shared with Radarr.
	qbitTransfer.mu.Lock(); ids:=make([]string,0)
	for id,state:=range qbitTransfer.seen { if state.Status=="running" { ids=append(ids,id) } }
	qbitTransfer.mu.Unlock()
	for _,id:=range ids {
		data,code,e:=agentRequest(agent,http.MethodGet,"/api/v1/transfers/"+id,nil)
		if e!=nil || code!=200 { continue }
		var env nodeTransferEnvelope; if json.Unmarshal(data,&env)!=nil { continue }
		if env.Job.Status=="error" { setQbitTransfer(id,"error","",0,env.Job.Error); continue }
		if env.Job.Status=="interrupted" { setQbitTransfer(id,"interrupted","",0,env.Job.Error); continue }
		qbitTransfer.mu.Lock(); rec:=qbitTransfer.seen[id]; if rec.ServiceID=="" {rec.ServiceID="radarr"}; rec.ProgressPercent=env.Job.ProgressPercent; rec.TransferredBytes=env.Job.TransferredBytes; rec.TotalBytes=env.Job.TotalBytes; rec.SpeedBytesPerSec=env.Job.SpeedBytesPerSec; rec.UpdatedAt=time.Now().UTC(); qbitTransfer.seen[id]=rec; saveQbitTransferStateLocked(); qbitTransfer.mu.Unlock()
		if env.Job.Status!="done" || len(env.Job.SHA256)==0 { continue }
		// Agent wysyła pliki bezpośrednio do folderu filmu w bibliotece Radarr.
		// Brak lokalnego stagingu i wtórnego kopiowania na serwerze Nimbus.
		if rec.MovieID<=0 || rec.MoviePath=="" || (rec.ServiceID!="radarr" && rec.ServiceID!="sonarr") {
			setQbitTransfer(id,"movie-match-error","",0,"Brak zapamiętanego celu Radarr/Sonarr dla transferu")
			continue
		}
		if len(rec.Files)==0 {
			setQbitTransfer(id,"destination-error","",0,"Brak listy plików transferu")
			continue
		}
		rec.ExpectedFiles=make(map[string]string,len(env.Job.SHA256))
		for sourceName,wantHash:=range env.Job.SHA256 {
			base:=filepath.Base(filepath.FromSlash(sourceName))
			target:=filepath.Join(rec.MoviePath,base)
			gotHash,hashErr:=hashLocalFile(target)
			if hashErr!=nil {
				setQbitTransfer(id,"destination-error","",0,fmt.Sprintf("Upload zakończony, ale plik nie istnieje na hoście w katalogu Radarr: %s (%v)",target,hashErr))
				continue
			}
			if !strings.EqualFold(gotHash,wantHash) {
				setQbitTransfer(id,"destination-error","",0,fmt.Sprintf("SHA-256 pliku docelowego nie zgadza się: %s",target))
				continue
			}
			rec.ExpectedFiles[target]=wantHash
		}
		if len(rec.ExpectedFiles)!=len(env.Job.SHA256) { continue }
		first:=""; for path:=range rec.ExpectedFiles { if first=="" { first=path } }
		rec.ImportedPath=first
		qbitTransfer.mu.Lock(); current:=qbitTransfer.seen[id]; current.ImportedPath=rec.ImportedPath; current.ExpectedFiles=rec.ExpectedFiles; current.UpdatedAt=time.Now().UTC(); qbitTransfer.seen[id]=current; saveQbitTransferStateLocked(); qbitTransfer.mu.Unlock()
		svc:=radarr; command:=map[string]any{"name":"RefreshMovie","movieId":rec.MovieID}
		if rec.ServiceID=="sonarr" {svc=sonarr; command=map[string]any{"name":"RescanSeries","seriesId":rec.MovieID}}
		if svc==nil {setQbitTransfer(id,"refresh-error","",0,"Brak skonfigurowanej usługi "+rec.ServiceID);continue}
		updateQbitHealth(func(h *qbitPipelineHealth){h.Stage="Weryfikacja plików na dysku i odświeżanie "+strings.ToUpper(rec.ServiceID)+": "+rec.MovieTitle})
		body,_:=json.Marshal(command)
		req,e:=http.NewRequest(http.MethodPost,strings.TrimRight(svc.URL,"/")+"/api/v3/command",bytes.NewReader(body))
		if e!=nil {setQbitTransfer(id,"refresh-error","",0,e.Error());continue}
		req.Header.Set("Content-Type","application/json"); req.Header.Set("X-Api-Key",svc.APIKey)
		resp,e:=(&http.Client{Timeout:15*time.Second}).Do(req)
		if e!=nil { setQbitTransfer(id,"refresh-error","",0,e.Error()); continue }
		if resp.StatusCode==200 || resp.StatusCode==201 {
			var result struct { ID int64 `json:"id"` }; _=json.NewDecoder(resp.Body).Decode(&result); resp.Body.Close()
			if result.ID>0 {
				qbitTransfer.mu.Lock(); current:=qbitTransfer.seen[id]; current.Status="refresh-running"; current.CommandID=result.ID;  current.UpdatedAt=time.Now().UTC(); qbitTransfer.seen[id]=current; saveQbitTransferStateLocked(); qbitTransfer.mu.Unlock()
			} else { setQbitTransfer(id,"refresh-error","",0,strings.ToUpper(rec.ServiceID)+" nie zwrócił ID skanowania") }
		} else { resp.Body.Close(); setQbitTransfer(id,"refresh-error","",0,fmt.Sprintf("%s scan HTTP %d",strings.ToUpper(rec.ServiceID),resp.StatusCode)) }
	}

}

func findArrTargetForDownload(radarr,sonarr *ArrService,downloadID string) (string,int64,string,string,int,error) {
 if radarr!=nil {id,title,path,err:=findRadarrMovieForDownload(radarr.URL,radarr.APIKey,downloadID);if err==nil{return "radarr",id,title,path,0,nil}}
 if sonarr!=nil {id,title,path,season,err:=findSonarrSeriesForDownload(sonarr.URL,sonarr.APIKey,downloadID);if err==nil{return "sonarr",id,title,path,season,nil}}
 return "",0,"","",0,fmt.Errorf("plik jest gotowy w qBittorrent, ale Radarr/Sonarr nie udostępnił jeszcze powiązania z filmem lub odcinkiem; Nimbus ponowi sprawdzenie przy następnym cyklu")
}
func findSonarrSeriesForDownload(baseURL,apiKey,downloadID string) (int64,string,string,int,error) {
	// Sonarr's queue is the authoritative place for downloads that have not yet
	// produced a history event. History-only lookup misses precisely this case.
	var seriesID int64
	season:=-1
	queueData,queueCode,queueErr:=arrHTTPGet(baseURL,"/api/v3/queue?page=1&pageSize=1000&includeUnknownSeriesItems=true",apiKey)
	if queueErr==nil && queueCode==http.StatusOK {
		var queue struct {
			Records []struct {
				DownloadID string `json:"downloadId"`
				SeriesID int64 `json:"seriesId"`
				EpisodeID int64 `json:"episodeId"`
				EpisodeIDs []int64 `json:"episodeIds"`
				Episode struct {ID int64 `json:"id"`; SeriesID int64 `json:"seriesId"`; SeasonNumber int `json:"seasonNumber"`} `json:"episode"`
			} `json:"records"`
		}
		if json.Unmarshal(queueData,&queue)==nil {
			for _,item:=range queue.Records {
				if !strings.EqualFold(strings.TrimSpace(item.DownloadID),strings.TrimSpace(downloadID)) {continue}
				if item.SeriesID<=0 {item.SeriesID=item.Episode.SeriesID}
				if item.SeriesID<=0 {continue}
				if item.Episode.SeasonNumber>=0 && item.Episode.SeriesID==item.SeriesID && item.Episode.SeriesID>0 {
					if seriesID==0 {seriesID=item.SeriesID;season=item.Episode.SeasonNumber} else if seriesID!=item.SeriesID || season!=item.Episode.SeasonNumber {return 0,"","",0,fmt.Errorf("torrent Sonarr zawiera odcinki z różnych seriali lub sezonów")}
				}
				ids:=append([]int64{},item.EpisodeIDs...)
				if item.EpisodeID>0 {ids=append(ids,item.EpisodeID)}
				if item.Episode.ID>0 {ids=append(ids,item.Episode.ID)}
				for _,episodeID:=range ids {
					epData,epCode,epErr:=arrHTTPGet(baseURL,fmt.Sprintf("/api/v3/episode/%d",episodeID),apiKey)
					if epErr!=nil || epCode!=http.StatusOK {continue}
					var ep struct {SeriesID int64 `json:"seriesId"`; SeasonNumber int `json:"seasonNumber"`}
					if json.Unmarshal(epData,&ep)!=nil || ep.SeriesID!=item.SeriesID {continue}
					if seriesID==0 {seriesID=ep.SeriesID;season=ep.SeasonNumber;continue}
					if seriesID!=ep.SeriesID || season!=ep.SeasonNumber {return 0,"","",0,fmt.Errorf("torrent Sonarr zawiera odcinki z różnych seriali lub sezonów")}
				}
				// Keep the queue's series association even if the API omitted episode IDs;
				// season can be recovered from a matching history record below.
				if seriesID==0 {seriesID=item.SeriesID}
			}
		}
	}
	// Fallback to history: completed/imported items may already have left the queue.
	if seriesID==0 || season<0 {
		data,code,err:=arrHTTPGet(baseURL,"/api/v3/history?page=1&pageSize=1000&sortKey=date&sortDirection=descending",apiKey)
		if err==nil && code==http.StatusOK {
			var history struct {Records []struct {DownloadID string `json:"downloadId"`; EpisodeID int64 `json:"episodeId"`} `json:"records"`}
			if json.Unmarshal(data,&history)==nil {
				for _,entry:=range history.Records {
					if !strings.EqualFold(strings.TrimSpace(entry.DownloadID),strings.TrimSpace(downloadID)) || entry.EpisodeID<=0 {continue}
					epData,epCode,epErr:=arrHTTPGet(baseURL,fmt.Sprintf("/api/v3/episode/%d",entry.EpisodeID),apiKey)
					if epErr!=nil || epCode!=http.StatusOK {continue}
					var ep struct {SeriesID int64 `json:"seriesId"`; SeasonNumber int `json:"seasonNumber"`}
					if json.Unmarshal(epData,&ep)!=nil || ep.SeriesID<=0 {continue}
					if seriesID==0 {seriesID=ep.SeriesID;season=ep.SeasonNumber;continue}
					if seriesID!=ep.SeriesID || (season>=0 && season!=ep.SeasonNumber) {return 0,"","",0,fmt.Errorf("torrent Sonarr zawiera odcinki z różnych seriali lub sezonów")}
					season=ep.SeasonNumber
				}
			}
		}
	}
	if seriesID<=0 {return 0,"","",0,fmt.Errorf("Sonarr nie znalazł torrenta o hash %s w kolejce ani historii",downloadID)}
	if season<0 {return 0,"","",0,fmt.Errorf("Sonarr przypisał torrent do serialu, ale nie zwrócił numeru sezonu dla pobrania %s",downloadID)}
	data,code,err:=arrHTTPGet(baseURL,fmt.Sprintf("/api/v3/series/%d",seriesID),apiKey)
	if err!=nil {return 0,"","",0,err}
	if code!=http.StatusOK {return 0,"","",0,fmt.Errorf("Sonarr series HTTP %d",code)}
	var series struct {ID int64 `json:"id"`; Title string `json:"title"`; Path string `json:"path"`}
	if err=json.Unmarshal(data,&series);err!=nil {return 0,"","",0,err}
	if series.ID<=0 || !filepath.IsAbs(series.Path) {return 0,"","",0,fmt.Errorf("Sonarr nie zwrócił prawidłowej ścieżki serialu")}
	// Preserve Sonarr's actual season-folder naming when any episode already exists.
	filesData,filesCode,filesErr:=arrHTTPGet(baseURL,fmt.Sprintf("/api/v3/episodefile?seriesId=%d",seriesID),apiKey)
	if filesErr==nil && filesCode==http.StatusOK {
		var existing []struct {Path string `json:"path"`; SeasonNumber int `json:"seasonNumber"`}
		if json.Unmarshal(filesData,&existing)==nil {
			for _,f:=range existing {if f.SeasonNumber==season && filepath.IsAbs(f.Path) {return series.ID,series.Title,filepath.Dir(f.Path),season,nil}}
		}
	}
	return series.ID,series.Title,filepath.Join(series.Path,fmt.Sprintf("Season %02d",season)),season,nil
}

func arrTransferFilesIndexed(svc *ArrService,record qbitTransferRecord) bool {
 if svc==nil||len(record.ExpectedFiles)==0{return false}
 endpoint:=fmt.Sprintf("/api/v3/moviefile?movieId=%d",record.MovieID);if record.ServiceID=="sonarr"{endpoint=fmt.Sprintf("/api/v3/episodefile?seriesId=%d",record.MovieID)}
 data,code,err:=arrHTTPGet(svc.URL,endpoint,svc.APIKey);if err!=nil||code!=http.StatusOK{return false}
 var files []struct{Path string};if json.Unmarshal(data,&files)!=nil{return false}
 indexed:=map[string]bool{};for _,f:=range files{indexed[filepath.Clean(f.Path)]=true}
 for path:=range record.ExpectedFiles{if !indexed[filepath.Clean(path)]{return false}};return true
}

func findRadarrMovieForDownload(baseURL,apiKey,downloadID string) (int64,string,string,error) {
	data,code,err:=arrHTTPGet(baseURL,"/api/v3/history?page=1&pageSize=1000&sortKey=date&sortDirection=descending",apiKey)
	if err!=nil { return 0,"","",err }; if code!=200 { return 0,"","",fmt.Errorf("Radarr history HTTP %d",code) }
	var history struct { Records []struct { DownloadID string `json:"downloadId"`; MovieID int64 `json:"movieId"` } `json:"records"` }
	if err=json.Unmarshal(data,&history); err!=nil { return 0,"","",err }
	var movieID int64
	for _,entry:=range history.Records { if strings.EqualFold(strings.TrimSpace(entry.DownloadID),strings.TrimSpace(downloadID)) && entry.MovieID>0 { movieID=entry.MovieID; break } }
	if movieID==0 { return 0,"","",fmt.Errorf("Brak powiązania torrenta z filmem w historii Radarr; plik nie zostanie zapisany do przypadkowego katalogu") }
	data,code,err=arrHTTPGet(baseURL,fmt.Sprintf("/api/v3/movie/%d",movieID),apiKey)
	if err!=nil { return 0,"","",err }; if code!=200 { return 0,"","",fmt.Errorf("Radarr movie HTTP %d",code) }
	var movie struct { ID int64 `json:"id"`; Title string `json:"title"`; Path string `json:"path"` }
	if err=json.Unmarshal(data,&movie); err!=nil { return 0,"","",err }
	if movie.ID==0 || movie.Path=="" { return 0,"","",fmt.Errorf("Radarr nie zwrócił ścieżki katalogu filmu") }
	return movie.ID,movie.Title,movie.Path,nil
}

func copyVerifiedFile(src,dst,wantSHA string) error {
	if !filepath.IsAbs(dst) { return fmt.Errorf("ścieżka docelowa nie jest bezwzględna") }
	if err:=os.MkdirAll(filepath.Dir(dst),0755); err!=nil { return fmt.Errorf("nie można utworzyć katalogu filmu: %w",err) }
	if got,err:=hashLocalFile(dst); err==nil {
		if strings.EqualFold(got,wantSHA) { return nil }
		return fmt.Errorf("plik docelowy istnieje i ma inny SHA-256: %s",dst)
	} else if !os.IsNotExist(err) { return err }
	in,err:=os.Open(src); if err!=nil { return err }; defer in.Close()
	tmp,err:=os.CreateTemp(filepath.Dir(dst),".nimbus-*.part"); if err!=nil { return err }
	tmpName:=tmp.Name(); defer os.Remove(tmpName)
	h:=sha256.New()
	if _,err=io.Copy(io.MultiWriter(tmp,h),in); err!=nil { tmp.Close(); return err }
	if err=tmp.Sync(); err!=nil { tmp.Close(); return err }
	if err=tmp.Close(); err!=nil { return err }
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)),wantSHA) { return fmt.Errorf("SHA-256 po kopiowaniu nie zgadza się: %s",dst) }
	return os.Rename(tmpName,dst)
}

func findRadarrImportedPath(records []struct {
	EventType string `json:"eventType"`
	Data map[string]string `json:"data"`
}, stagingPath string) (string,bool) {
	root:=filepath.Clean(stagingPath)
	for _,record:=range records {
		if !strings.EqualFold(record.EventType,"downloadFolderImported") && !strings.EqualFold(record.EventType,"movieFileImported") {continue}
		dropped:=strings.TrimSpace(record.Data["droppedPath"])
		imported:=strings.TrimSpace(record.Data["importedPath"])
		if dropped=="" || imported=="" {continue}
		dropped=filepath.Clean(dropped)
		rel,err:=filepath.Rel(root,dropped)
		if err==nil && (rel=="." || (rel!=".." && !strings.HasPrefix(rel,".."+string(filepath.Separator)))) {return imported,true}
	}
	return "",false
}

// handleQbitTransfers exposes persisted pipeline state and allows manual retry.
func handleQbitTransfers(w http.ResponseWriter, r *http.Request) {
 switch r.Method {
 case http.MethodGet:
  qbitTransfer.mu.Lock(); records:=make(map[string]qbitTransferRecord,len(qbitTransfer.seen)); for id,record:=range qbitTransfer.seen { records[id]=record }; qbitTransfer.mu.Unlock()
  jsonOK(w,map[string]any{"transfers":records,"pipeline":qbitHealthSnapshot()})
 case http.MethodPost:
  var input map[string]string
  if err:=json.NewDecoder(http.MaxBytesReader(w,r.Body,16<<10)).Decode(&input); err!=nil || strings.TrimSpace(input["id"])=="" { jsonErr(w,"nieprawidłowe ID transferu",http.StatusBadRequest); return }
  id:=input["id"]; qbitTransfer.mu.Lock(); record,ok:=qbitTransfer.seen[id]
  if !ok { qbitTransfer.mu.Unlock(); jsonErr(w,"nie znaleziono transferu",http.StatusNotFound); return }
  if input["action"]=="delete" {
   switch record.Status {
   case "cleaned","cleanup-error","scanned","scan-completed-no-import","import-error","movie-match-error","movie-path-error","destination-error","refresh-error","scan-wait","error","verify-error","retry","interrupted":
    delete(qbitTransfer.seen,id); saveQbitTransferStateLocked(); qbitTransfer.mu.Unlock()
    jsonOK(w,map[string]any{"ok":true,"id":id,"deleted":true}); return
   case "starting","running","verified","command-running","cleanup-running":
    qbitTransfer.mu.Unlock(); jsonErr(w,"nie można usunąć transferu w trakcie operacji",http.StatusConflict); return
   default:
    qbitTransfer.mu.Unlock(); jsonErr(w,"z historii można usuwać wyłącznie transfery zakończone",http.StatusConflict); return
   }
  }
  switch record.Status { case "imported","cleanup-running","cleanup-error","cleaned": qbitTransfer.mu.Unlock(); jsonErr(w,"plik został już zaimportowany przez Radarr; czyszczenie torrenta jest obsługiwane automatycznie",http.StatusConflict); return; case "starting","running","verified","command-running": qbitTransfer.mu.Unlock(); jsonErr(w,"transfer jest już w toku",http.StatusConflict); return }
  if len(record.Files)==0 {
   record.Status="retry"; record.Error="Brak zapamiętanej listy plików — Nimbus ponownie wykryje torrent podczas następnego cyklu"; record.CommandID=0; record.ImportedPath=""; record.UpdatedAt=time.Now().UTC(); qbitTransfer.seen[id]=record; saveQbitTransferStateLocked(); qbitTransfer.mu.Unlock()
   jsonOK(w,map[string]any{"ok":true,"id":id,"status":"retry","message":record.Error}); return
  }
  record.Status="starting"; record.Error=""; record.CommandID=0; record.ImportedPath=""; record.UpdatedAt=time.Now().UTC(); qbitTransfer.seen[id]=record; saveQbitTransferStateLocked(); qbitTransfer.mu.Unlock()
  agent:=loadRsyncAgentConfig()
  if !agent.Enabled || agent.Token=="" || agent.Fingerprint=="" {
   setQbitTransfer(id,"retry","",0,"Node Agent nie jest skonfigurowany")
   jsonErr(w,"Node Agent nie jest skonfigurowany",http.StatusServiceUnavailable); return
  }
  if record.MovieID<=0 || record.MoviePath=="" {
   cfg:=loadArrConfig(); var radarr,sonarr *ArrService
   for i:=range cfg.Services {s:=&cfg.Services[i];if !s.Enabled{continue};if s.ID=="radarr"&&s.APIKey!=""{radarr=s};if s.ID=="sonarr"&&s.APIKey!=""{sonarr=s}}
   serviceID,mediaID,mediaTitle,mediaPath,seasonNumber,e:=findArrTargetForDownload(radarr,sonarr,record.DownloadID)
   if e!=nil {setQbitTransfer(id,"retry","",0,e.Error());jsonErr(w,e.Error(),http.StatusConflict);return}
   record.ServiceID=serviceID;record.MovieID=mediaID;record.MovieTitle=mediaTitle;record.MoviePath=mediaPath;record.SeasonNumber=seasonNumber
  }
  if record.ServiceID=="" {record.ServiceID="radarr"}
  tokenBytes:=make([]byte,32); if _,e:=rand.Read(tokenBytes); e!=nil { jsonErr(w,e.Error(),http.StatusInternalServerError); return }
  record.UploadToken=hex.EncodeToString(tokenBytes)
  qbitTransfer.mu.Lock(); qbitTransfer.seen[id]=record; saveQbitTransferStateLocked(); qbitTransfer.mu.Unlock()
  body,status,err:=agentRequest(agent,http.MethodPost,"/api/v1/transfers",map[string]any{"id":id,"files":record.Files,"destination":filepath.Base(filepath.Clean(record.MoviePath)),"upload_url":qbitUploadURL(agent),"upload_token":record.UploadToken})
  if err!=nil {
   setQbitTransfer(id,"retry",record.StagingPath,0,err.Error())
   jsonErr(w,"Nie udało się połączyć z Node Agent: "+err.Error(),http.StatusBadGateway); return
  }
  if status!=http.StatusAccepted && status!=http.StatusConflict {
   message:=fmt.Sprintf("Node Agent HTTP %d",status)
   var responseBody map[string]any
   if json.Unmarshal(body,&responseBody)==nil { if detail,ok:=responseBody["error"].(string); ok && detail!="" {message=detail} }
   setQbitTransfer(id,"retry",record.StagingPath,0,message)
   jsonErr(w,message,http.StatusBadGateway); return
  }
  setQbitTransfer(id,"running",record.StagingPath,0,"")
  jsonOK(w,map[string]any{"ok":true,"id":id,"status":"running"})
 default: jsonErr(w,"method not allowed",http.StatusMethodNotAllowed)
 }
}


func finalizeUploadedMovieFile(tmp *os.File) error {
	if err:=tmp.Chmod(0644); err!=nil { _=tmp.Close(); return fmt.Errorf("cannot set Radarr-readable file permissions: %w",err) }
	if err:=tmp.Sync(); err!=nil { _=tmp.Close(); return err }
	return tmp.Close()
}

func handleQbitTransferUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut { jsonErr(w,"method not allowed",http.StatusMethodNotAllowed); return }
	rest:=strings.TrimPrefix(r.URL.Path,"/api/downloads/qbit-transfers/upload/")
	parts:=strings.Split(rest,"/")
	if len(parts)!=2 { jsonErr(w,"invalid upload path",http.StatusBadRequest); return }
	id,err:=url.PathUnescape(parts[0]); if err!=nil { jsonErr(w,"invalid transfer id",http.StatusBadRequest); return }
	name,err:=url.PathUnescape(parts[1]); if err!=nil || name=="" || filepath.Base(name)!=name || name=="." || name==".." || strings.ContainsAny(name,"/\\\\") { jsonErr(w,"invalid filename",http.StatusBadRequest); return }
	qbitTransfer.mu.Lock(); record,ok:=qbitTransfer.seen[id]; qbitTransfer.mu.Unlock()
	provided:=r.Header.Get("X-Nimbus-Transfer-Token")
	if !ok || record.UploadToken=="" || len(provided)!=len(record.UploadToken) || subtle.ConstantTimeCompare([]byte(provided),[]byte(record.UploadToken))!=1 { jsonErr(w,"invalid transfer token",http.StatusUnauthorized); return }
	if record.MovieID<=0 || !filepath.IsAbs(record.MoviePath) { jsonErr(w,"invalid movie destination",http.StatusConflict); return }
	if r.ContentLength<0 || r.ContentLength>100<<30 { jsonErr(w,"invalid upload size",http.StatusBadRequest); return }
	if err=os.MkdirAll(record.MoviePath,0755); err!=nil { jsonErr(w,"cannot create movie directory on Nimbus host: "+record.MoviePath+": "+err.Error(),http.StatusInternalServerError); return }
	dst:=filepath.Join(record.MoviePath,name)
	tmp,err:=os.CreateTemp(record.MoviePath,".nimbus-upload-*.part"); if err!=nil { jsonErr(w,"cannot create temporary file",http.StatusInternalServerError); return }
	tmpName:=tmp.Name(); defer os.Remove(tmpName)
	h:=sha256.New(); written,copyErr:=io.Copy(io.MultiWriter(tmp,h),io.LimitReader(r.Body,100<<30))
	if copyErr==nil { copyErr=finalizeUploadedMovieFile(tmp) } else { _=tmp.Close() }
	if copyErr!=nil || written!=r.ContentLength { jsonErr(w,"upload failed or size mismatch",http.StatusBadRequest); return }
	if existingHash,e:=hashLocalFile(dst); e==nil {
		if !strings.EqualFold(existingHash,hex.EncodeToString(h.Sum(nil))) { jsonErr(w,"destination file already exists with different content",http.StatusConflict); return }
		w.WriteHeader(http.StatusOK); return
	} else if !os.IsNotExist(e) { jsonErr(w,"cannot inspect destination file",http.StatusInternalServerError); return }
	if err=os.Rename(tmpName,dst); err!=nil { jsonErr(w,"cannot commit uploaded file",http.StatusInternalServerError); return }
	w.WriteHeader(http.StatusCreated)
}
