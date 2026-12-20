package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/rand"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// „Zamrugaj diodą” — pomaga znaleźć dysk w obudowie.
// Gdy kontroler/obudowa ma diodę lokalizacji (ssacli, ledctl, sg_ses…), panel ją zapala
// i sam gasi po zadanym czasie. Gdy nie ma (zwykła płyta, SATA bez backplane'u), mruga
// diodą aktywności: przez sekundę czyta dysk w losowych miejscach, przez sekundę czeka.
// Tylko odczyt — dane nie są zmieniane.

type locateJob struct {
	Device  string    `json:"device"`
	Method  string    `json:"method"` // led | activity
	Slot    int       `json:"slot,omitempty"`
	Started time.Time `json:"started"`
	Until   time.Time `json:"until"`
	Note    string    `json:"note,omitempty"`
	cancel  context.CancelFunc
	done    chan struct{}
}

var (
	locateMu   sync.Mutex
	locateJobs = map[string]*locateJob{}

	locateDevRe = regexp.MustCompile(`^/dev/(sd[a-z]{1,3}|vd[a-z]{1,3}|hd[a-z]{1,3}|nvme\d+n\d+)$`)
	locateMax   = 6

	locateNow       = time.Now
	locateDevExists = func(dev string) bool {
		fi, err := os.Stat(dev)
		return err == nil && fi.Mode()&os.ModeDevice != 0
	}
	locateFindSlot = func(dev string) (BaySlot, EnclosureInfo, bool) {
		enc := detectEnclosure()
		for _, s := range scanBays() {
			if s.Occupied && s.Device == dev {
				return s, enc, true
			}
		}
		return BaySlot{}, enc, false
	}
	locateLED = func(slot BaySlot, action string, enc EnclosureInfo) LEDResult {
		return applyLED(slot, action, "", enc)
	}
	locateBurst  = readBurst
	locatePeriod = time.Second
)

// readBurst czyta dysk w losowych miejscach przez czas d (O_DIRECT nie jest potrzebne:
// losowe przesunięcia na dużym dysku praktycznie nie trafiają w pamięć podręczną).
func readBurst(ctx context.Context, dev string, d time.Duration) error {
	f, err := os.Open(dev)
	if err != nil {
		return err
	}
	defer f.Close()
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil || size <= 0 {
		return errors.New("nie można odczytać rozmiaru dysku")
	}
	buf := make([]byte, 1<<20)
	end := time.Now().Add(d)
	for time.Now().Before(end) && ctx.Err() == nil {
		off := int64(0)
		if size > int64(len(buf)) {
			off = rand.Int63n((size-int64(len(buf)))/4096) * 4096
		}
		if _, err := f.ReadAt(buf, off); err != nil && err != io.EOF {
			return err
		}
	}
	return nil
}

func locateStop(dev string) bool {
	locateMu.Lock()
	j := locateJobs[dev]
	locateMu.Unlock()
	if j == nil {
		return false
	}
	j.cancel()
	<-j.done
	return true
}

func locateList() []locateJob {
	locateMu.Lock()
	defer locateMu.Unlock()
	res := []locateJob{}
	for _, j := range locateJobs {
		res = append(res, locateJob{Device: j.Device, Method: j.Method, Slot: j.Slot, Started: j.Started, Until: j.Until, Note: j.Note})
	}
	sort.Slice(res, func(a, b int) bool { return res[a].Device < res[b].Device })
	return res
}

// locateStart: mode auto (dioda lokalizacji, a gdy jej brak — aktywność), led, activity.
func locateStart(dev, mode string, dur time.Duration) (locateJob, error) {
	if !locateDevRe.MatchString(dev) {
		return locateJob{}, errors.New("nieprawidłowe urządzenie")
	}
	if !locateDevExists(dev) {
		return locateJob{}, errors.New("nie ma takiego dysku: " + dev)
	}
	locateStop(dev) // ponowne kliknięcie = nowy czas
	locateMu.Lock()
	n := len(locateJobs)
	locateMu.Unlock()
	if n >= locateMax {
		return locateJob{}, errors.New("mruga już kilka dysków — zatrzymaj któryś")
	}

	ctx, cancel := context.WithTimeout(context.Background(), dur)
	j := &locateJob{Device: dev, Started: locateNow(), Until: locateNow().Add(dur), cancel: cancel, done: make(chan struct{})}

	var ledErr string
	var slot BaySlot
	var enc EnclosureInfo
	if mode != "activity" {
		var ok bool
		if slot, enc, ok = locateFindSlot(dev); ok && enc.Tool != "" && enc.Tool != "mock" {
			if r := locateLED(slot, "locate-on", enc); r.OK {
				j.Method, j.Slot = "led", slot.Slot
			} else {
				ledErr = strings.TrimSpace(r.Error + " " + lastLines(r.Output, 1))
			}
		} else if mode == "led" {
			ledErr = "brak sterowania diodą lokalizacji dla tego dysku"
		}
	}
	if j.Method == "" {
		if mode == "led" {
			cancel()
			return locateJob{}, errors.New(ledErr)
		}
		// próbny odczyt: błąd (np. dysk odłączony) zgłoś od razu, a nie po cichu w tle
		tctx, tcancel := context.WithTimeout(ctx, 3*time.Second)
		err := locateBurst(tctx, dev, 200*time.Millisecond)
		tcancel()
		if err != nil {
			cancel()
			return locateJob{}, errors.New("nie można czytać dysku " + dev + ": " + err.Error())
		}
		j.Method = "activity"
		if ledErr != "" {
			j.Note = "dioda lokalizacji nie zadziałała (" + ledErr + ") — mruga dioda aktywności"
		}
	}
	// najpierw na listę, potem wątek — inaczej szybko kończące się zadanie zostawiłoby martwy wpis
	locateMu.Lock()
	locateJobs[dev] = j
	locateMu.Unlock()
	if j.Method == "led" {
		go func() {
			defer close(j.done)
			<-ctx.Done()
			locateLED(slot, "locate-off", enc)
			locateFinish(j)
		}()
	} else {
		go func() {
			defer close(j.done)
			for ctx.Err() == nil {
				bctx, bcancel := context.WithTimeout(ctx, locatePeriod+500*time.Millisecond)
				err := locateBurst(bctx, dev, locatePeriod)
				bcancel()
				if err != nil && ctx.Err() == nil {
					locateMu.Lock()
					j.Note = "odczyt dysku nie powiódł się: " + err.Error()
					locateMu.Unlock()
					break
				}
				select {
				case <-ctx.Done():
				case <-time.After(locatePeriod):
				}
			}
			locateFinish(j)
		}()
	}
	return locateJob{Device: j.Device, Method: j.Method, Slot: j.Slot, Started: j.Started, Until: j.Until, Note: j.Note}, nil
}

func locateFinish(j *locateJob) {
	j.cancel()
	locateMu.Lock()
	if locateJobs[j.Device] == j {
		delete(locateJobs, j.Device)
	}
	locateMu.Unlock()
}

// /api/bays/locate  GET lista · POST {device, seconds, mode} · POST /stop {device}
func (s *Server) handleBayLocate(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		jsonOK(w, map[string]any{"active": locateList()})
		return
	}
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Device  string `json:"device"`
		Seconds int    `json:"seconds"`
		Mode    string `json:"mode"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req) != nil || req.Device == "" {
		jsonErr(w, "wymagane pole: device", http.StatusBadRequest)
		return
	}
	if !strings.HasPrefix(req.Device, "/dev/") {
		req.Device = "/dev/" + req.Device
	}
	if strings.HasSuffix(r.URL.Path, "/stop") {
		jsonOK(w, map[string]any{"stopped": locateStop(req.Device), "active": locateList()})
		return
	}
	if req.Seconds <= 0 {
		req.Seconds = 120
	}
	if req.Seconds < 10 || req.Seconds > 1800 {
		jsonErr(w, "czas mrugania: od 10 s do 30 min", http.StatusBadRequest)
		return
	}
	switch req.Mode {
	case "", "auto":
		req.Mode = "auto"
	case "led", "activity":
	default:
		jsonErr(w, "mode: auto, led albo activity", http.StatusBadRequest)
		return
	}
	j, err := locateStart(req.Device, req.Mode, time.Duration(req.Seconds)*time.Second)
	if err != nil {
		jsonErr(w, err.Error(), http.StatusBadRequest)
		return
	}
	jsonOK(w, map[string]any{"job": j, "active": locateList()})
}
