package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const aptSourcesDir = "/etc/apt/sources.list.d"

type aptRepoFile struct {
	File    string `json:"file"`
	Content string `json:"content"`
	Enabled bool   `json:"enabled"`
	Format  string `json:"format"`
}

func aptRepoPath(name string) (string, error) {
	if name == "sources.list" {
		return "/etc/apt/sources.list", nil
	}
	if name == "" || filepath.Base(name) != name || strings.ContainsAny(name, "/\\\\") || strings.HasPrefix(name, ".") {
		return "", fmt.Errorf("nieprawidłowa nazwa pliku repozytorium")
	}
	base := strings.TrimSuffix(name, ".disabled")
	if !strings.HasSuffix(base, ".list") && !strings.HasSuffix(base, ".sources") {
		return "", fmt.Errorf("dozwolone są pliki .list i .sources")
	}
	return filepath.Join(aptSourcesDir, name), nil
}

func (s *Server) handleAptRepositories(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		files := []aptRepoFile{}
		paths := []string{"/etc/apt/sources.list"}
		entries, _ := os.ReadDir(aptSourcesDir)
		for _, e := range entries {
			if e.IsDir() { continue }
			n := e.Name()
			base := strings.TrimSuffix(n, ".disabled")
			if strings.HasSuffix(base, ".list") || strings.HasSuffix(base, ".sources") { paths = append(paths, filepath.Join(aptSourcesDir, n)) }
		}
		sort.Strings(paths)
		for _, p := range paths {
			b, err := os.ReadFile(p); if err != nil { continue }
			n := filepath.Base(p)
			format := "list"; if strings.HasSuffix(strings.TrimSuffix(n, ".disabled"), ".sources") { format = "deb822" }
			files = append(files, aptRepoFile{File:n, Content:string(b), Enabled:!strings.HasSuffix(n, ".disabled"), Format:format})
		}
		jsonOK(w, map[string]any{"repositories":files})
	case http.MethodPost:
		var req struct {
			File string `json:"file"`
			Content string `json:"content"`
			Enabled *bool `json:"enabled"`
			Delete bool `json:"delete"`
		}
		if err:=json.NewDecoder(http.MaxBytesReader(w,r.Body,1<<20)).Decode(&req); err!=nil { jsonErr(w,"nieprawidłowe dane",400); return }
		if req.File == "sources.list" && (req.Delete || req.Enabled != nil) { jsonErr(w,"Głównego sources.list nie można wyłączać ani usuwać",400); return }
		if strings.TrimSpace(req.File)=="" || filepath.Base(req.File)!=req.File || strings.ContainsAny(req.File,"/\\\\") || strings.HasPrefix(req.File,".") { jsonErr(w,"nieprawidłowa nazwa pliku",400); return }
		base := strings.TrimSuffix(req.File,".disabled")
		if !strings.HasSuffix(base,".list") && !strings.HasSuffix(base,".sources") { jsonErr(w,"plik musi mieć rozszerzenie .list lub .sources",400); return }
		if req.Delete {
			p,err:=aptRepoPath(req.File); if err!=nil {jsonErr(w,err.Error(),400);return}
			if err=os.Remove(p); err!=nil {jsonErr(w,err.Error(),500);return}
			jsonOK(w,map[string]any{"ok":true}); return
		}
		if req.Enabled != nil {
			p,err:=aptRepoPath(req.File); if err!=nil {jsonErr(w,err.Error(),400);return}
			target:=p
			if *req.Enabled { target=strings.TrimSuffix(p,".disabled") } else if !strings.HasSuffix(p,".disabled") { target=p+".disabled" }
			if target!=p { if _,err=os.Stat(target); err==nil {jsonErr(w,"plik docelowy już istnieje",409);return}; if err=os.Rename(p,target); err!=nil {jsonErr(w,err.Error(),500);return} }
			jsonOK(w,map[string]any{"ok":true,"file":filepath.Base(target)}); return
		}
		if strings.TrimSpace(req.Content)=="" { jsonErr(w,"treść repozytorium nie może być pusta",400); return }
		if strings.ContainsAny(req.Content,"\x00") { jsonErr(w,"niedozwolony znak w treści",400); return }
		if strings.HasSuffix(req.File,".disabled") { jsonErr(w,"najpierw włącz repozytorium przed edycją",400); return }
		if strings.HasSuffix(req.File,".list") {
			for _,line:=range strings.Split(req.Content,"\n") { t:=strings.TrimSpace(line); if t!="" && !strings.HasPrefix(t,"#") && !strings.HasPrefix(t,"deb ") && !strings.HasPrefix(t,"deb-src ") { jsonErr(w,"nieprawidłowy wpis .list: oczekiwano linii deb lub deb-src",400); return } }
		} else if !strings.Contains(req.Content,"Types:") || !strings.Contains(req.Content,"URIs:") || !strings.Contains(req.Content,"Suites:") {
			jsonErr(w,"plik Deb822 musi zawierać pola Types, URIs i Suites",400); return
		}
		if err:=os.MkdirAll(aptSourcesDir,0755); err!=nil {jsonErr(w,err.Error(),500);return}
		p:=filepath.Join(aptSourcesDir,req.File); if req.File == "sources.list" { p="/etc/apt/sources.list" }
		if _,err:=os.Stat(p); err==nil {
			backup:=p+".nimbus-backup-"+time.Now().Format("20060102-150405")
			if err=os.Rename(p,backup); err!=nil {jsonErr(w,"nie udało się wykonać kopii: "+err.Error(),500);return}
		}
		tmp,err:=os.CreateTemp(aptSourcesDir,".nimbus-apt-*.tmp"); if err!=nil {jsonErr(w,err.Error(),500);return}
		if _,err=tmp.WriteString(req.Content); err!=nil {tmp.Close();os.Remove(tmp.Name());jsonErr(w,err.Error(),500);return}
		if err=tmp.Sync(); err!=nil {tmp.Close();os.Remove(tmp.Name());jsonErr(w,err.Error(),500);return}
		if err=tmp.Close(); err!=nil {os.Remove(tmp.Name());jsonErr(w,err.Error(),500);return}
		if err=os.Chmod(tmp.Name(),0644); err==nil {err=os.Rename(tmp.Name(),p)}
		if err!=nil {os.Remove(tmp.Name());jsonErr(w,err.Error(),500);return}
		jsonOK(w,map[string]any{"ok":true,"file":req.File})
	default:
		jsonErr(w,"method not allowed",http.StatusMethodNotAllowed)
	}
}
