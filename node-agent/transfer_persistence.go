package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const transferStateMaxBytes = 8 << 20

var transferStatePath = envOr("NIMBUS_TRANSFER_STATE_FILE", "/var/lib/nimbus-node/transfers.json")
var transferPersistMu = sync.Mutex{}
var transferLastPersist time.Time{}

// initTransferState restores completed jobs and marks work interrupted by a
// process restart. The rsync child process cannot be resumed automatically.
func init() {
	if err := loadTransferJobs(); err != nil && !errors.Is(err, os.ErrNotExist) {
		// A damaged state file must not prevent the inventory API from starting.
		// Keep the file for administrator inspection rather than overwriting it.
		return
	}
	transferMu.Lock()
	changed := false
	for _, job := range transferJobs {
		if job.Status == "running" || job.Status == "cleaning" {
			job.Status = "interrupted"
			job.Error = "Node Agent restarted while this transfer was active; retry the transfer"
			now := time.Now().UTC()
			job.FinishedAt = &now
			changed = true
		}
	}
	if changed {
		_ = persistTransferJobsLocked()
	}
	transferMu.Unlock()
}

func loadTransferJobs() error {
	info, err := os.Stat(transferStatePath)
	if err != nil {
		return err
	}
	if info.Size() > transferStateMaxBytes {
		return errors.New("transfer state file exceeds size limit")
	}
	data, err := os.ReadFile(transferStatePath)
	if err != nil {
		return err
	}
	var jobs map[string]*transferJob
	if err := json.Unmarshal(data, &jobs); err != nil {
		return err
	}
	if jobs == nil {
		jobs = make(map[string]*transferJob)
	}
	for id, job := range jobs {
		if job == nil || !jobIDPattern.MatchString(id) || job.ID != id {
			delete(jobs, id)
		}
	}
	transferMu.Lock()
	transferJobs = jobs
	transferMu.Unlock()
	return nil
}

// persistTransferJobsLocked must be called with transferMu held for writing.
func persistTransferJobsLocked() error {
	transferPersistMu.Lock()
	defer transferPersistMu.Unlock()

	snapshot := make(map[string]*transferJob, len(transferJobs))
	for id, job := range transferJobs {
		if job == nil {
			continue
		}
		copyJob := *job
		copyJob.Files = append([]string(nil), job.Files...)
		if job.FinishedAt != nil {
			finished := *job.FinishedAt
			copyJob.FinishedAt = &finished
		}
		if job.SHA256 != nil {
			copyJob.SHA256 = make(map[string]string, len(job.SHA256))
			for name, hash := range job.SHA256 {
				copyJob.SHA256[name] = hash
			}
		}
		snapshot[id] = &copyJob
	}
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(transferStatePath), 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(transferStatePath), ".transfers-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, transferStatePath); err != nil {
		return err
	}
	transferLastPersist = time.Now()
	return nil
}

// Progress updates are frequent; limit disk writes to one every five seconds.
func persistTransferJobsThrottledLocked() error {
	if time.Since(transferLastPersist) < 5*time.Second {
		return nil
	}
	return persistTransferJobsLocked()
}
