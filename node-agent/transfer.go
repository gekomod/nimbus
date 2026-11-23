package main

import (
	"encoding/json"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"strconv"
	"sync"
	"time"
)

const transferMaxFiles = 100
const transferMaxBody = 1 << 20

var (
	progressLine = regexp.MustCompile(\`^\s*([0-9,]+)\s+([0-9]+)%\s+([0-9]+(?:\.[0-9]+)?)([KMG]?B)/s\`)
	transferRoot = envOr("NIMBUS_TRANSFER_SOURCE_ROOT", envOr("NIMBUS_RSYNC_SOURCE_ROOT", "/root/Downloads"))
 	transferMu sync.RWMutex
	transferJobs = map[string]*transferJob{}
	jobIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{8,80}$`)
)

type transferRequest struct {
	ID string `json:"id"`
	Files []string `json:"files"`
	Destination string `json:"destination"`
	UploadURL string `json:"upload_url"`
	UploadToken string `json:"upload_token"`
}

type transferJob struct {
	ID string `json:"id"`
	Status string `json:"status"`
	Files []string `json:"files"`
	Destination string `json:"destination"`
	UploadURL string `json:"upload_url,omitempty"`
	UploadToken string `json:"upload_token,omitempty"`
	StartedAt time.Time `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Error string `json:"error,omitempty"`
	Output string `json:"output,omitempty"`
	SourceDeleted bool `json:"source_deleted,omitempty"`
	SHA256 map[string]string `json:"sha256,omitempty"`
	ProgressPercent float64 `json:"progress_percent"`
	TransferredBytes int64 `json:"transferred_bytes"`
	TotalBytes int64 `json:"total_bytes"`
	SpeedBytesPerSec int64 `json:"speed_bytes_per_sec"`
	CleanupStarted bool `json:"cleanup_started,omitempty"`
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" { return v }
	return fallback
}

func validateTransferFiles(root string, files []string) ([]string, error) {
	if len(files) == 0 || len(files) > transferMaxFiles {
		return nil, fmt.Errorf("files must contain 1..%d entries", transferMaxFiles)
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil { return nil, err }
	rootReal, err := filepath.EvalSymlinks(rootAbs)
	if err != nil { return nil, fmt.Errorf("source root unavailable: %w", err) }
	out := make([]string, 0, len(files))
	seen := map[string]bool{}
	for _, name := range files {
		if name == "" || filepath.IsAbs(name) || strings.Contains(name, "\\") {
			return nil, errors.New("invalid relative file path")
		}
		for _, component := range strings.Split(filepath.ToSlash(name), "/") {
			if component == ".." || component == "." || component == "" {
				return nil, errors.New("path traversal or non-canonical path rejected")
			}
		}
		clean := filepath.Clean(name)
		if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return nil, errors.New("path traversal rejected")
		}
		full := filepath.Join(rootReal, clean)
		rel, err := filepath.Rel(rootReal, full)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, errors.New("path escapes source root")
		}
		// Reject symlinks in every path component, not only the final file.
		cur := rootReal
		for _, part := range strings.Split(clean, string(filepath.Separator)) {
			cur = filepath.Join(cur, part)
			st, err := os.Lstat(cur)
			if err != nil { return nil, fmt.Errorf("source file unavailable: %s", clean) }
			if st.Mode()&os.ModeSymlink != 0 { return nil, fmt.Errorf("symlink source rejected: %s", clean) }
		}
		st, err := os.Stat(full)
		if err != nil || !st.Mode().IsRegular() {
			return nil, fmt.Errorf("only regular files are allowed: %s", clean)
		}
		if !seen[clean] { out = append(out, clean); seen[clean] = true }
	}
	return out, nil
}

func handleTransferStart(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, transferMaxBody)
	var req transferRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, response{"error":"invalid request body"})
		return
	}
	if !jobIDPattern.MatchString(req.ID) {
		writeJSON(w, http.StatusBadRequest, response{"error":"invalid transfer id"})
		return
	}
	if req.Destination == "" || filepath.IsAbs(req.Destination) || strings.Contains(req.Destination, "\\") || req.UploadURL == "" || req.UploadToken == "" {
		writeJSON(w, http.StatusBadRequest, response{"error":"invalid destination"})
		return
	}
	for _, part := range strings.Split(filepath.ToSlash(req.Destination), "/") {
		if part == "" || part == "." || part == ".." {
			writeJSON(w, http.StatusBadRequest, response{"error":"destination traversal rejected"})
			return
		}
	}
	files, err := validateTransferFiles(transferRoot, req.Files)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, response{"error":err.Error()})
		return
	}
	transferMu.Lock()
	if existing := transferJobs[req.ID]; existing != nil {
		if existing.Status != "running" || existing.UploadToken != req.UploadToken || existing.UploadURL != req.UploadURL || existing.Destination != req.Destination {
			existing.Status = "running"
			existing.Files = append([]string(nil), files...)
			existing.Destination = req.Destination
			existing.UploadURL = req.UploadURL
			existing.UploadToken = req.UploadToken
			existing.Error = ""
			existing.FinishedAt = nil
			existing.ProgressPercent = 0
			existing.TransferredBytes = 0
			existing.SpeedBytesPerSec = 0
			existing.TotalBytes = 0
			existing.Output = ""
			existing.SHA256 = nil
			existing.StartedAt = time.Now().UTC()
			if err := persistTransferJobsLocked(); err != nil {
				transferMu.Unlock()
				writeJSON(w, http.StatusInternalServerError, response{"error":"cannot persist transfer state"})
				return
			}
			transferMu.Unlock()
			go runDirectUpload(existing)
			writeJSON(w, http.StatusAccepted, response{"job":existing})
			return
		}
		snapshot := *existing
		transferMu.Unlock()
		writeJSON(w, http.StatusConflict, snapshot)
		return
	}
	active := 0
	for _, job := range transferJobs { if job.Status == "running" { active++ } }
	if active >= 2 {
		transferMu.Unlock()
		writeJSON(w, http.StatusTooManyRequests, response{"error":"transfer concurrency limit reached"})
		return
	}
	job := &transferJob{ID:req.ID, Status:"running", Files:files, Destination:req.Destination, UploadURL:req.UploadURL, UploadToken:req.UploadToken, StartedAt:time.Now().UTC()}
	transferJobs[req.ID] = job
	if err := persistTransferJobsLocked(); err != nil {
		delete(transferJobs, req.ID)
		transferMu.Unlock()
		writeJSON(w, http.StatusInternalServerError, response{"error":"cannot persist transfer state"})
		return
	}
	transferMu.Unlock()
	go runDirectUpload(job)
	writeJSON(w, http.StatusAccepted, response{"job":job})
}

func runDirectUpload(job *transferJob) {
	root, err := filepath.EvalSymlinks(transferRoot)
	if err != nil { finishTransfer(job, "", err); return }
	files, err := validateTransferFiles(root, job.Files)
	if err != nil { finishTransfer(job, "", err); return }
	var total int64
	for _, name := range files { st,e:=os.Stat(filepath.Join(root,name)); if e!=nil { finishTransfer(job,"",e); return }; total+=st.Size() }
	transferMu.Lock(); job.TotalBytes=total; _=persistTransferJobsLocked(); transferMu.Unlock()
	hashes:=make(map[string]string,len(files)); var sent int64
	client:=&http.Client{Timeout:0}
	for _,name:=range files {
		src:=filepath.Join(root,name)
		target:=strings.TrimRight(job.UploadURL,"/")+"/"+url.PathEscape(job.ID)+"/"+url.PathEscape(filepath.Base(name))
		if err:=uploadTransferFile(client,job,src,target,sent,total); err!=nil { finishTransfer(job,"",err); return }
		st,e:=os.Stat(src); if e!=nil { finishTransfer(job,"",e); return }
		hash,e:=hashTransferFile(src); if e!=nil { finishTransfer(job,"",e); return }; hashes[name]=hash
		sent+=st.Size(); transferMu.Lock(); job.TransferredBytes=sent; if total>0 {job.ProgressPercent=float64(sent)*100/float64(total)}; _=persistTransferJobsLocked(); transferMu.Unlock()
	}
	transferMu.Lock(); job.SHA256=hashes; job.ProgressPercent=100; job.TransferredBytes=total; _=persistTransferJobsLocked(); transferMu.Unlock()
	finishTransfer(job,"direct HTTP upload",nil)
}

// uploadTransferFile retries transient network/proxy failures. Each retry reopens the
// source file; the Nimbus receiver treats an identical already-committed file as HTTP 200,
// so a lost response cannot create a duplicate or corrupt the destination.
type uploadProgressReader struct {
	source io.Reader
	job *transferJob
	baseBytes int64
	totalBytes int64
	currentBytes int64
	lastBytes int64
	lastAt time.Time
}

func (p *uploadProgressReader) Read(buf []byte) (int, error) {
	n, err := p.source.Read(buf)
	if n > 0 {
		p.currentBytes += int64(n)
		now := time.Now()
		transferMu.Lock()
		p.job.TransferredBytes = p.baseBytes + p.currentBytes
		if p.totalBytes > 0 { p.job.ProgressPercent = float64(p.job.TransferredBytes) * 100 / float64(p.totalBytes) }
		if elapsed := now.Sub(p.lastAt); elapsed >= time.Second {
			p.job.SpeedBytesPerSec = int64(float64(p.currentBytes-p.lastBytes) / elapsed.Seconds())
			p.lastAt = now
			p.lastBytes = p.currentBytes
		}
		_ = persistTransferJobsThrottledLocked()
		transferMu.Unlock()
	}
	return n, err
}

// uploadTransferFile retries transient network/proxy failures. Each retry reopens the
// source file; the Nimbus receiver treats an identical already-committed file as HTTP 200,
// so a lost response cannot create a duplicate or corrupt the destination.
func uploadTransferFile(client *http.Client, job *transferJob, sourcePath, target string, baseBytes, totalBytes int64) error {
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		f, err := os.Open(sourcePath)
		if err != nil { return err }
		st, err := f.Stat()
		if err != nil { f.Close(); return err }
		transferMu.Lock()
		job.TransferredBytes = baseBytes
		if totalBytes > 0 { job.ProgressPercent = float64(baseBytes) * 100 / float64(totalBytes) }
		job.SpeedBytesPerSec = 0
		_ = persistTransferJobsThrottledLocked()
		transferMu.Unlock()
		progress := &uploadProgressReader{source:f, job:job, baseBytes:baseBytes, totalBytes:totalBytes, lastAt:time.Now()}
		req, err := http.NewRequest(http.MethodPut, target, progress)
		if err != nil { f.Close(); return err }
		req.ContentLength = st.Size()
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("X-Nimbus-Transfer-Token", job.UploadToken)
		resp, err := client.Do(req)
		if err != nil {
			f.Close()
			lastErr = fmt.Errorf("Nimbus upload request failed for %s: %w", filepath.Base(sourcePath), err)
		} else {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
			status := resp.StatusCode
			resp.Body.Close()
			f.Close()
			if status == http.StatusCreated || status == http.StatusOK { return nil }
			detail := strings.TrimSpace(string(body))
			if detail != "" {
				lastErr = fmt.Errorf("Nimbus upload HTTP %d for %s: %s", status, filepath.Base(sourcePath), detail)
			} else {
				lastErr = fmt.Errorf("Nimbus upload HTTP %d for %s", status, filepath.Base(sourcePath))
			}
			if status != http.StatusTooManyRequests && status != http.StatusBadGateway &&
				status != http.StatusServiceUnavailable && status != http.StatusGatewayTimeout {
				return lastErr
			}
		}
		if attempt < 4 { time.Sleep(time.Duration(1<<attempt) * time.Second) }
	}
	return lastErr
}

// Keep the legacy rsync progress parser helpers for compatibility with existing tests.
func splitRsyncProgress(data []byte, atEOF bool) (int, []byte, error) {
	for i, b := range data {
		if b == '\r' || b == '\n' {
			if i == 0 { return 1, nil, nil }
			return i + 1, data[:i], nil
		}
	}
	if atEOF && len(data) > 0 { return len(data), data, nil }
	return 0, nil, nil
}

func updateTransferProgress(job *transferJob, line string) {
	match := progressLine.FindStringSubmatch(strings.TrimSpace(line))
	if len(match) != 5 { return }
	bytesText := strings.ReplaceAll(match[1], ",", "")
	transferred, err := strconv.ParseInt(bytesText, 10, 64); if err != nil { return }
	percent, err := strconv.ParseFloat(match[2], 64); if err != nil { return }
	speed, err := strconv.ParseFloat(match[3], 64); if err != nil { return }
	multiplier := float64(1)
	switch match[4] { case "KB": multiplier = 1<<10; case "MB": multiplier = 1<<20; case "GB": multiplier = 1<<30 }
	transferMu.Lock()
	job.TransferredBytes = transferred
	job.ProgressPercent = percent
	job.SpeedBytesPerSec = int64(speed * multiplier)
	_ = persistTransferJobsThrottledLocked()
	transferMu.Unlock()
}

func hashTransferFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil { return "", err }
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil { return "", err }
	return hex.EncodeToString(h.Sum(nil)), nil
}

func finishTransfer(job *transferJob, output string, err error) {
	transferMu.Lock()
	defer transferMu.Unlock()
	job.Output = strings.TrimSpace(output)
	now := time.Now().UTC()
	job.FinishedAt = &now
	if err != nil { job.Status = "error"; job.Error = err.Error() } else { job.Status = "done" }
	_ = persistTransferJobsLocked()
}


func handleTransferCleanup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	transferMu.Lock()
	job := transferJobs[id]
	if job == nil {
		transferMu.Unlock()
		writeJSON(w, http.StatusNotFound, response{"error":"transfer not found"})
		return
	}
	if job.Status != "done" {
		status := job.Status
		transferMu.Unlock()
		writeJSON(w, http.StatusConflict, response{"error":"source cleanup requires a completed transfer", "status":status})
		return
	}
	if job.SourceDeleted {
		snapshot := *job
		transferMu.Unlock()
		writeJSON(w, http.StatusOK, response{"job":snapshot})
		return
	}
	// Prevent duplicate cleanup requests while the source files are being removed.
	allowMissing := job.CleanupStarted
	job.Status = "cleaning"
	job.CleanupStarted = true
	_ = persistTransferJobsLocked()
	files := append([]string(nil), job.Files...)
	transferMu.Unlock()

	if err := removeTransferredSourcesRetry(transferRoot, files, allowMissing); err != nil {
		transferMu.Lock()
		job.Status = "done"
		job.Error = "source cleanup failed: " + err.Error()
		_ = persistTransferJobsLocked()
		snapshot := *job
		transferMu.Unlock()
		writeJSON(w, http.StatusConflict, response{"error":job.Error, "job":snapshot})
		return
	}

	transferMu.Lock()
	job.SourceDeleted = true
	job.Status = "done"
	job.Error = ""
	_ = persistTransferJobsLocked()
	snapshot := *job
	transferMu.Unlock()
	writeJSON(w, http.StatusOK, response{"job":snapshot})
}

func removeTransferredSources(root string, files []string) error {
	return removeTransferredSourcesRetry(root, files, false)
}

// Missing files are accepted only on a retry after cleanup has already begun.
func removeTransferredSourcesRetry(root string, files []string, allowMissing bool) error {
	if len(files) == 0 || len(files) > transferMaxFiles { return fmt.Errorf("invalid cleanup file count") }
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil { return err }
	valid := make([]string, 0, len(files))
	seen := map[string]bool{}
	for _, name := range files {
		if name == "" || filepath.IsAbs(name) || strings.Contains(name, "\\\\") { return errors.New("invalid relative file path") }
		for _, part := range strings.Split(filepath.ToSlash(name), "/") {
			if part == "" || part == "." || part == ".." { return errors.New("path traversal or non-canonical path rejected") }
		}
		clean := filepath.Clean(name)
		if seen[clean] { continue }; seen[clean] = true
		cur := rootReal
		parts := strings.Split(clean, string(filepath.Separator))
		missing := false
		for i, part := range parts {
			cur = filepath.Join(cur, part)
			st, statErr := os.Lstat(cur)
			if os.IsNotExist(statErr) && allowMissing && i == len(parts)-1 { missing = true; break }
			if statErr != nil { return fmt.Errorf("source path unavailable: %s", clean) }
			if st.Mode()&os.ModeSymlink != 0 { return fmt.Errorf("symlink source rejected: %s", clean) }
			if i < len(parts)-1 && !st.IsDir() { return fmt.Errorf("invalid source path component: %s", clean) }
			if i == len(parts)-1 && !st.Mode().IsRegular() { return fmt.Errorf("only regular files can be removed: %s", clean) }
		}
		if !missing { valid = append(valid, clean) }
	}
	// Validate every remaining file before deleting any of them.
	for _, name := range valid {
		if err := os.Remove(filepath.Join(rootReal, name)); err != nil {
			return fmt.Errorf("cannot remove source %s: %w", name, err)
		}
	}
	return nil
}

func handleTransferStatus(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	transferMu.RLock()
	job := transferJobs[id]
	if job == nil { transferMu.RUnlock(); writeJSON(w, http.StatusNotFound, response{"error":"transfer not found"}); return }
	snapshot := *job
	transferMu.RUnlock()
	writeJSON(w, http.StatusOK, response{"job":snapshot})
}
