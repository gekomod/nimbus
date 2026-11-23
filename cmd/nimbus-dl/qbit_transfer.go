package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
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
	StagingPath string `json:"staging_path,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
	Error string `json:"error,omitempty"`
	ImportedPath string `json:"imported_path,omitempty"`
	Files []string `json:"files,omitempty"`
	ProgressPercent float64 `json:"progress_percent,omitempty"`
	TransferredBytes int64 `json:"transferred_bytes,omitempty"`
	TotalBytes int64 `json:"total_bytes,omitempty"`
	SpeedBytesPerSec int64 `json:"speed_bytes_per_sec,omitempty"`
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
	TorrentCount int `json:"torrent_count"`
	CompletedCount int `json:"completed_count"`
	EligibleCount int `json:"eligible_count"`
}
var qbitHealth = struct { sync.RWMutex; value qbitPipelineHealth }{
	value: qbitPipelineHealth{Stage:"Oczekiwanie na pierwszy cykl", QbitStatus:"Nieznany", AgentStatus:"Nieznany", RadarrStatus:"Nieznany"},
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
func qbitTransferPoller() {
	ticker:=time.NewTicker(30*time.Second); defer ticker.Stop()
	loadQbitTransferState(); runQbitTransferPass()
	for range ticker.C { runQbitTransferPass() }
}
func runQbitTransferPass() {
	updateQbitHealth(func(h *qbitPipelineHealth) { h.LastPollAt=time.Now().UTC(); h.Stage="Sprawdzanie konfiguracji"; h.LastError=""; h.TorrentCount=0; h.EligibleCount=0 })
	agent:=loadRsyncAgentConfig(); if !agent.Enabled || agent.Token=="" || agent.Fingerprint=="" {
		qbitPipelineFailure("Node Agent nie jest skonfigurowany", fmt.Errorf("włącz Node Agent i uzupełnij token oraz fingerprint certyfikatu")); return
	}
	updateQbitHealth(func(h *qbitPipelineHealth) { h.AgentStatus="Skonfigurowany"; h.Stage="Łączenie z usługami" })
	cfg:=loadArrConfig(); var qbit,radarr *ArrService
	for i:=range cfg.Services { s:=&cfg.Services[i]; if !s.Enabled {continue}; if s.ID=="qbit"{qbit=s}; if s.ID=="radarr"{radarr=s} }
	if qbit==nil { qbitPipelineFailure("Brak integracji qBittorrent", fmt.Errorf("włącz integrację qBittorrent w ustawieniach")); return }
	if radarr==nil || radarr.APIKey=="" { qbitPipelineFailure("Brak integracji Radarr", fmt.Errorf("włącz integrację Radarr i uzupełnij API key")); return }
	updateQbitHealth(func(h *qbitPipelineHealth) { h.RadarrStatus="Skonfigurowany"; h.Stage="Łączenie z qBittorrent" })
	sid,err:=qbitGetSID(*qbit); if err!=nil { updateQbitHealth(func(h *qbitPipelineHealth){h.QbitStatus="Błąd połączenia"}); qbitPipelineFailure("Nie można zalogować się do qBittorrent",err); return }
	updateQbitHealth(func(h *qbitPipelineHealth) { h.QbitStatus="Połączono"; h.Stage="Pobieranie listy torrentów" })
	body,code,err:=qbitGet(qbit.URL,"/api/v2/torrents/info",sid); if err!=nil { qbitPipelineFailure("Błąd odczytu qBittorrent",err); return }; if code!=200 { qbitPipelineFailure("qBittorrent zwrócił błąd",fmt.Errorf("HTTP %d",code)); return }
	var torrents []struct{ Hash string `json:"hash"`; Name string `json:"name"`; ContentPath string `json:"content_path"`; SavePath string `json:"save_path"`; State string `json:"state"`; Progress float64 `json:"progress"` }
	if err=json.Unmarshal(body,&torrents); err!=nil { qbitPipelineFailure("Nieprawidłowa odpowiedź qBittorrent",err); return }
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
		qbitTransfer.mu.Lock(); existing:=qbitTransfer.seen[id].Status; qbitTransfer.mu.Unlock()
		if existing=="starting" || existing=="running" || existing=="verified" || existing=="command-running" || existing=="imported" || existing=="scanned" || existing=="scan-completed-no-import" || existing=="import-error" || existing=="error" || existing=="verify-error" {continue}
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
		startBody,startCode,startErr:=agentRequest(agent,http.MethodPost,"/api/v1/transfers",map[string]any{"id":id,"files":relative})
		if startErr!=nil { updateQbitHealth(func(h *qbitPipelineHealth){h.AgentStatus="Błąd połączenia"}); setQbitTransfer(id,"retry","",0,startErr.Error()); continue }
		updateQbitHealth(func(h *qbitPipelineHealth){h.AgentStatus="Połączono"})
		if startCode!=http.StatusAccepted && startCode!=http.StatusConflict {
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
		qbitTransfer.mu.Lock(); rec:=qbitTransfer.seen[id]; rec.Files=append([]string(nil),relative...); qbitTransfer.seen[id]=rec; saveQbitTransferStateLocked(); qbitTransfer.mu.Unlock()
	}
	updateQbitHealth(func(h *qbitPipelineHealth) { h.Stage="Monitorowanie transferów i importu"; h.LastSuccessAt=time.Now().UTC() })
	// Poll Radarr commands and confirm that a movie file was actually imported into the staging path.
	qbitTransfer.mu.Lock()
	pending:=make(map[string]qbitTransferRecord)
	for id,record:=range qbitTransfer.seen { if record.Status=="command-running" && record.CommandID>0 { pending[id]=record } }
	qbitTransfer.mu.Unlock()
	for id,record:=range pending {
		cmdData,cmdCode,cmdErr:=arrHTTPGet(radarr.URL,fmt.Sprintf("/api/v3/command/%d",record.CommandID),radarr.APIKey)
		if cmdErr!=nil { qbitPipelineFailure("Błąd odczytu statusu Radarr",cmdErr); continue }; if cmdCode!=200 { qbitPipelineFailure("Radarr zwrócił błąd statusu",fmt.Errorf("HTTP %d",cmdCode)); continue }
		updateQbitHealth(func(h *qbitPipelineHealth){h.RadarrStatus="Połączono"})
		var command struct { Status string `json:"status"`; Message string `json:"message"`; ErrorMessage string `json:"errorMessage"` }
		if json.Unmarshal(cmdData,&command)!=nil {continue}
		switch strings.ToLower(command.Status) {
		case "failed":
			setQbitTransfer(id,"import-error",record.StagingPath,record.CommandID,command.ErrorMessage)
			continue
		case "completed":
			historyData,historyCode,historyErr:=arrHTTPGet(radarr.URL,"/api/v3/history?page=1&pageSize=100&sortKey=date&sortDirection=descending",radarr.APIKey)
			if historyErr!=nil || historyCode!=200 {continue}
			var history struct { Records []struct { EventType string `json:"eventType"`; Data map[string]string `json:"data"` } `json:"records"` }
			if json.Unmarshal(historyData,&history)!=nil {continue}
			importedPath,ok:=findRadarrImportedPath(history.Records,record.StagingPath)
			if ok {
				qbitTransfer.mu.Lock(); current:=qbitTransfer.seen[id]; current.Status="imported"; current.ImportedPath=importedPath; current.Error=""; current.UpdatedAt=time.Now().UTC(); qbitTransfer.seen[id]=current; saveQbitTransferStateLocked(); qbitTransfer.mu.Unlock()
			} else {
				setQbitTransfer(id,"scan-completed-no-import",record.StagingPath,record.CommandID,"Radarr zakończył skan, ale historia Radarr nie potwierdziła importu z tego katalogu")
			}
		}
	}
	// Poll running jobs on later passes; status is queried by stable transfer ID.
	qbitTransfer.mu.Lock(); ids:=make([]string,0); for id,state:=range qbitTransfer.seen {if state.Status=="running" || state.Status=="verified"{ids=append(ids,id)}}; qbitTransfer.mu.Unlock()
	for _,id:=range ids {
		b,status,e:=agentRequest(agent,http.MethodGet,"/api/v1/transfers/"+id,nil); if e!=nil { updateQbitHealth(func(h *qbitPipelineHealth){h.AgentStatus="Błąd połączenia"}); qbitPipelineFailure("Błąd odczytu postępu Node Agent",e); continue }; if status!=200 { qbitPipelineFailure("Node Agent zwrócił błąd",fmt.Errorf("HTTP %d",status)); continue }
		var env nodeTransferEnvelope; if json.Unmarshal(b,&env)!=nil{continue}
		if env.Job.Status=="error" {setQbitTransfer(id,"error","",0,env.Job.Error); qbitPipelineFailure("Node Agent zgłosił błąd transferu",fmt.Errorf("%s",env.Job.Error)); continue}
		if env.Job.Status=="interrupted" {setQbitTransfer(id,"interrupted","",0,env.Job.Error); qbitPipelineFailure("Transfer przerwany po restarcie Node Agent",fmt.Errorf("%s",env.Job.Error)); continue}
		qbitTransfer.mu.Lock(); current:=qbitTransfer.seen[id]; current.ProgressPercent=env.Job.ProgressPercent; current.TransferredBytes=env.Job.TransferredBytes; current.TotalBytes=env.Job.TotalBytes; current.SpeedBytesPerSec=env.Job.SpeedBytesPerSec; current.UpdatedAt=time.Now().UTC(); qbitTransfer.seen[id]=current; saveQbitTransferStateLocked(); qbitTransfer.mu.Unlock()
		if env.Job.Status!="done" || len(env.Job.SHA256)==0 {continue}
		qbitTransfer.mu.Lock(); prior:=qbitTransfer.seen[id].Status; qbitTransfer.mu.Unlock()
		if prior=="command-running" || prior=="imported" || prior=="scanned" {continue}
		verified:=true
		for rel,want:=range env.Job.SHA256 {
			stage:=filepath.Join(agent.StagingPath,id,filepath.FromSlash(rel))
			got,e:=hashLocalFile(stage); if e!=nil||got!=want {verified=false;break}
		}
		if !verified {setQbitTransfer(id,"verify-error","",0,"SHA-256 staging mismatch");continue}
		setQbitTransfer(id,"verified",filepath.Join(agent.StagingPath,id),0,"")
		updateQbitHealth(func(h *qbitPipelineHealth) { h.Stage="Weryfikacja SHA-256 zakończona — uruchamianie skanu Radarr" })
		// Trigger a Radarr scan only after every staged file passes SHA-256 verification.
		cmdBody,_:=json.Marshal(map[string]any{"name":"DownloadedMoviesScan","path":filepath.Join(agent.RadarrStagingPath,id)})
		req,e:=http.NewRequest(http.MethodPost,strings.TrimRight(radarr.URL,"/")+"/api/v3/command",bytes.NewReader(cmdBody)); if e!=nil{continue}
		req.Header.Set("Content-Type","application/json"); req.Header.Set("X-Api-Key",radarr.APIKey)
		resp,e:=(&http.Client{Timeout:10*time.Second}).Do(req); if e!=nil { qbitPipelineFailure("Nie udało się uruchomić skanu Radarr",e); continue }
		if resp.StatusCode==200||resp.StatusCode==201 {
			var command struct { ID int64 `json:"id"` }
			_ = json.NewDecoder(resp.Body).Decode(&command)
			resp.Body.Close()
			if command.ID>0 { setQbitTransfer(id,"command-running",filepath.Join(agent.StagingPath,id),command.ID,"") } else { setQbitTransfer(id,"verified",filepath.Join(agent.StagingPath,id),0,"Radarr nie zwrócił ID polecenia — ponowię skan") }
		} else { resp.Body.Close(); setQbitTransfer(id,"verified",filepath.Join(agent.StagingPath,id),0,fmt.Sprintf("Radarr HTTP %d",resp.StatusCode)); qbitPipelineFailure("Radarr odrzucił polecenie skanowania",fmt.Errorf("HTTP %d",resp.StatusCode)) }
	}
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
  switch record.Status { case "imported": qbitTransfer.mu.Unlock(); jsonErr(w,"plik został już zaimportowany przez Radarr",http.StatusConflict); return; case "starting","running","verified","command-running": qbitTransfer.mu.Unlock(); jsonErr(w,"transfer jest już w toku",http.StatusConflict); return }
  if len(record.Files)==0 {
   record.Status="retry"; record.Error="Brak zapamiętanej listy plików — Nimbus ponownie wykryje torrent podczas następnego cyklu"; record.CommandID=0; record.ImportedPath=""; record.UpdatedAt=time.Now().UTC(); qbitTransfer.seen[id]=record; saveQbitTransferStateLocked(); qbitTransfer.mu.Unlock()
   jsonOK(w,map[string]any{"ok":true,"id":id,"status":"retry","message":record.Error}); return
  }
  record.Status="starting"; record.Error=""; record.CommandID=0; record.ImportedPath=""; record.UpdatedAt=time.Now().UTC(); qbitTransfer.seen[id]=record; saveQbitTransferStateLocked(); qbitTransfer.mu.Unlock()
  agent:=loadRsyncAgentConfig()
  if !agent.Enabled || agent.Token=="" || agent.Fingerprint=="" {
   setQbitTransfer(id,"retry",record.StagingPath,0,"Node Agent nie jest skonfigurowany")
   jsonErr(w,"Node Agent nie jest skonfigurowany",http.StatusServiceUnavailable); return
  }
  body,status,err:=agentRequest(agent,http.MethodPost,"/api/v1/transfers",map[string]any{"id":id,"files":record.Files})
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
