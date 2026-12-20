package api

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// Powiadomienia push na telefon (aplikacja PWA). Standard Web Push: klucze VAPID (RFC 8292)
// i szyfrowanie treści aes128gcm (RFC 8291) — tylko biblioteka standardowa Go. Telefon
// zapisuje się w panelu; każde zdarzenie z historii powiadomień idzie na zapisane urządzenia
// (wszystkie albo tylko ostrzeżenia i awarie).

type pushSub struct {
	ID       string    `json:"id"`
	Endpoint string    `json:"endpoint"`
	P256dh   string    `json:"p256dh"`
	Auth     string    `json:"auth"`
	Name     string    `json:"name"`
	User     string    `json:"user"`
	Level    string    `json:"level"` // all | important
	Created  time.Time `json:"created"`
	LastOK   time.Time `json:"last_ok,omitempty"`
	LastErr  string    `json:"last_err,omitempty"`
}

type pushMessage struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Sev   string `json:"sev"`
	URL   string `json:"url"`
	Tag   string `json:"tag,omitempty"`
}

var (
	pushKeyFile  = "/etc/nas-panel/webpush.json"
	pushSubsFile = "/var/lib/nimbus/push-subs.json"
	pushMu       sync.Mutex
	pushClient   = &http.Client{Timeout: 15 * time.Second}
	pushNow      = time.Now
	// tylko znane usługi push przeglądarek — adres podaje przeglądarka, nie wysyłamy w dowolne miejsce
	pushHostOK = func(host string) bool {
		host = strings.ToLower(host)
		for _, h := range []string{"fcm.googleapis.com", "android.googleapis.com", "updates.push.services.mozilla.com", "push.services.mozilla.com", "web.push.apple.com", "push.apple.com", "notify.windows.com", "wns2-par02p.notify.windows.com"} {
			if host == h || strings.HasSuffix(host, "."+h) {
				return true
			}
		}
		return false
	}
)

var b64u = base64.RawURLEncoding

// ── Klucze VAPID ─────────────────────────────────────────────────────────────

type pushKeys struct {
	Private string `json:"private"` // D, base64url
	Public  string `json:"public"`  // punkt nieskompresowany (65 B), base64url
	priv    *ecdsa.PrivateKey
}

// pushLoadKeys: klucze serwera; tworzone przy pierwszym użyciu. Wołać pod pushMu.
func pushLoadKeys() (*pushKeys, error) {
	var k pushKeys
	if b, err := os.ReadFile(pushKeyFile); err == nil && json.Unmarshal(b, &k) == nil {
		if d, err := b64u.DecodeString(k.Private); err == nil && len(d) == 32 {
			priv := new(ecdsa.PrivateKey)
			priv.Curve = elliptic.P256()
			priv.D = new(big.Int).SetBytes(d)
			priv.PublicKey.X, priv.PublicKey.Y = priv.Curve.ScalarBaseMult(d)
			k.priv = priv
			return &k, nil
		}
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	d := make([]byte, 32)
	priv.D.FillBytes(d)
	pub, err := priv.PublicKey.ECDH()
	if err != nil {
		return nil, err
	}
	k = pushKeys{Private: b64u.EncodeToString(d), Public: b64u.EncodeToString(pub.Bytes()), priv: priv}
	if err := writeJSONFile(pushKeyFile, k, 0o600); err != nil {
		return nil, err
	}
	return &k, nil
}

// pushVAPID: nagłówek Authorization dla danej usługi push (JWT ES256, ważny 12 h).
func pushVAPID(k *pushKeys, endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	hdr := b64u.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": pushNow().Add(12 * time.Hour).Unix(), "sub": "https://github.com/gekomod/nimbus"})
	unsigned := hdr + "." + b64u.EncodeToString(claims)
	h := sha256.Sum256([]byte(unsigned))
	r, s, err := ecdsa.Sign(rand.Reader, k.priv, h[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + unsigned + "." + b64u.EncodeToString(sig) + ", k=" + k.Public, nil
}

// ── Szyfrowanie (RFC 8291, aes128gcm) ────────────────────────────────────────

func hmacSHA256(key, data []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(data)
	return m.Sum(nil)
}

func pushEncrypt(payload []byte, p256dh, authSecret string) ([]byte, error) {
	uaPubB, err := b64u.DecodeString(strings.TrimRight(p256dh, "="))
	if err != nil {
		return nil, errors.New("zły klucz urządzenia")
	}
	auth, err := b64u.DecodeString(strings.TrimRight(authSecret, "="))
	if err != nil || len(auth) != 16 {
		return nil, errors.New("zły sekret urządzenia")
	}
	uaPub, err := ecdh.P256().NewPublicKey(uaPubB)
	if err != nil {
		return nil, errors.New("zły klucz urządzenia")
	}
	asPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, err
	}
	return pushEncryptWith(payload, uaPub, auth, asPriv, salt)
}

// pushEncryptWith: właściwe szyfrowanie; klucz serwera i sól podane z zewnątrz (wektor testowy RFC).
func pushEncryptWith(payload []byte, uaPub *ecdh.PublicKey, auth []byte, asPriv *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	uaPubB := uaPub.Bytes()
	shared, err := asPriv.ECDH(uaPub)
	if err != nil {
		return nil, err
	}
	asPub := asPriv.PublicKey().Bytes()
	prkKey := hmacSHA256(auth, shared)
	keyInfo := append(append([]byte("WebPush: info\x00"), uaPubB...), asPub...)
	ikm := hmacSHA256(prkKey, append(keyInfo, 1))
	prk := hmacSHA256(salt, ikm)
	cek := hmacSHA256(prk, []byte("Content-Encoding: aes128gcm\x00\x01"))[:16]
	nonce := hmacSHA256(prk, []byte("Content-Encoding: nonce\x00\x01"))[:12]
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	ct := gcm.Seal(nil, nonce, append(append([]byte{}, payload...), 2), nil)
	var out bytes.Buffer
	out.Write(salt)
	binary.Write(&out, binary.BigEndian, uint32(4096))
	out.WriteByte(byte(len(asPub)))
	out.Write(asPub)
	out.Write(ct)
	return out.Bytes(), nil
}

// ── Subskrypcje ──────────────────────────────────────────────────────────────

func readPushSubs() []pushSub {
	var s []pushSub
	if b, err := os.ReadFile(pushSubsFile); err == nil {
		json.Unmarshal(b, &s)
	}
	if s == nil {
		s = []pushSub{}
	}
	return s
}

func writePushSubs(s []pushSub) error { return writeJSONFile(pushSubsFile, s, 0o600) }

// pushSend: jedno powiadomienie na jedno urządzenie. gone = usługa mówi, że subskrypcji już nie ma.
func pushSend(k *pushKeys, sub pushSub, m pushMessage) (gone bool, err error) {
	payload, _ := json.Marshal(m)
	body, err := pushEncrypt(payload, sub.P256dh, sub.Auth)
	if err != nil {
		return false, err
	}
	authz, err := pushVAPID(k, sub.Endpoint)
	if err != nil {
		return false, err
	}
	req, err := http.NewRequest(http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", authz)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", "86400")
	urg := "normal"
	if m.Sev == "crit" {
		urg = "high"
	}
	req.Header.Set("Urgency", urg)
	resp, err := pushClient.Do(req)
	if err != nil {
		return false, errors.New("brak połączenia z usługą powiadomień: " + monShortErr(err))
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
	switch {
	case resp.StatusCode == 404 || resp.StatusCode == 410:
		return true, errors.New("telefon wypisał się z powiadomień")
	case resp.StatusCode >= 300:
		return false, fmt.Errorf("usługa powiadomień odpowiedziała %d %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return false, nil
}

// pushBroadcast: na wszystkie urządzenia (z filtrem ważności). Wywoływane w tle.
func pushBroadcast(m pushMessage, only string) (sent int) {
	pushMu.Lock()
	subs := readPushSubs()
	if len(subs) == 0 {
		pushMu.Unlock()
		return 0
	}
	k, err := pushLoadKeys()
	pushMu.Unlock()
	if err != nil {
		return 0
	}
	type res struct {
		id   string
		gone bool
		err  error
	}
	var results []res
	for _, s := range subs {
		if only != "" && s.ID != only {
			continue
		}
		if only == "" && s.Level == "important" && m.Sev != "warn" && m.Sev != "crit" {
			continue
		}
		gone, err := pushSend(k, s, m)
		results = append(results, res{s.ID, gone, err})
		if err == nil {
			sent++
		}
	}
	pushMu.Lock()
	defer pushMu.Unlock()
	cur := readPushSubs()
	kept := cur[:0]
	for _, s := range cur {
		drop := false
		for _, r := range results {
			if r.id != s.ID {
				continue
			}
			if r.gone {
				drop = true
			} else if r.err != nil {
				s.LastErr = r.err.Error()
			} else {
				s.LastOK, s.LastErr = pushNow(), ""
			}
		}
		if !drop {
			kept = append(kept, s)
		}
	}
	writePushSubs(kept)
	return sent
}

// pushNotify: wpięte w historię powiadomień — każde zdarzenie idzie też na telefony.
var pushNotify = func(title, sev, msg string) {
	go pushBroadcast(pushMessage{Title: title, Body: msg, Sev: sev, URL: "/#notif"}, "")
}

// pushDeviceName: krótki opis z nagłówka User-Agent.
func pushDeviceName(ua string) string {
	os := "urządzenie"
	switch {
	case strings.Contains(ua, "iPhone"):
		os = "iPhone"
	case strings.Contains(ua, "iPad"):
		os = "iPad"
	case strings.Contains(ua, "Android"):
		os = "Android"
	case strings.Contains(ua, "Windows"):
		os = "Windows"
	case strings.Contains(ua, "Mac OS"):
		os = "Mac"
	case strings.Contains(ua, "Linux"):
		os = "Linux"
	}
	br := ""
	switch {
	case strings.Contains(ua, "EdgA/") || strings.Contains(ua, "Edg/"):
		br = "Edge"
	case strings.Contains(ua, "SamsungBrowser"):
		br = "Samsung Internet"
	case strings.Contains(ua, "Firefox/") || strings.Contains(ua, "FxiOS"):
		br = "Firefox"
	case strings.Contains(ua, "Chrome/") || strings.Contains(ua, "CriOS"):
		br = "Chrome"
	case strings.Contains(ua, "Safari/"):
		br = "Safari"
	}
	if br == "" {
		return os
	}
	return os + " · " + br
}

// ── HTTP ─────────────────────────────────────────────────────────────────────

// GET  /api/push                 klucz publiczny, urządzenia
// POST /api/push/subscribe       {endpoint, keys:{p256dh, auth}, level, name}
// POST /api/push/<id>/test       próbne powiadomienie
// POST /api/push/<id>/level      {level}
// POST /api/push/<id>/delete
// POST /api/push/unsubscribe     {endpoint} — z telefonu, który wyłącza powiadomienia
func (s *Server) handlePush(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/push"), "/")
	if rest == "" {
		if r.Method != http.MethodGet {
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		pushMu.Lock()
		k, err := pushLoadKeys()
		subs := readPushSubs()
		pushMu.Unlock()
		if err != nil {
			jsonErr(w, "nie udało się utworzyć kluczy powiadomień: "+err.Error(), http.StatusInternalServerError)
			return
		}
		type view struct {
			pushSub
			EndpointHash string `json:"endpoint_hash"`
		}
		out := []view{}
		for _, x := range subs {
			h := sha256.Sum256([]byte(x.Endpoint))
			v := view{pushSub: x, EndpointHash: hex.EncodeToString(h[:8])}
			v.Endpoint, v.P256dh, v.Auth = "", "", ""
			out = append(out, v)
		}
		jsonOK(w, map[string]any{"public_key": k.Public, "devices": out})
		return
	}
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
		Level string `json:"level"`
		Name  string `json:"name"`
	}
	json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req)
	if req.Level != "" && req.Level != "all" && req.Level != "important" {
		jsonErr(w, "nieprawidłowy poziom", http.StatusBadRequest)
		return
	}
	switch rest {
	case "subscribe":
		u, err := url.Parse(req.Endpoint)
		if err != nil || u.Scheme != "https" || !pushHostOK(u.Hostname()) {
			jsonErr(w, "nieznana usługa powiadomień tej przeglądarki", http.StatusBadRequest)
			return
		}
		if _, err := pushEncrypt([]byte("x"), req.Keys.P256dh, req.Keys.Auth); err != nil {
			jsonErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		name := strings.TrimSpace(req.Name)
		if name == "" || len([]rune(name)) > 60 {
			name = pushDeviceName(r.UserAgent())
		}
		if req.Level == "" {
			req.Level = "all"
		}
		pushMu.Lock()
		subs := readPushSubs()
		var sub *pushSub
		for i := range subs {
			if subs[i].Endpoint == req.Endpoint {
				sub = &subs[i]
			}
		}
		if sub == nil {
			if len(subs) >= 30 {
				pushMu.Unlock()
				jsonErr(w, "najwyżej 30 urządzeń — usuń nieużywane", http.StatusBadRequest)
				return
			}
			b := make([]byte, 6)
			rand.Read(b)
			subs = append(subs, pushSub{ID: hex.EncodeToString(b), Endpoint: req.Endpoint, Created: pushNow()})
			sub = &subs[len(subs)-1]
		}
		sub.P256dh, sub.Auth, sub.Level, sub.Name = req.Keys.P256dh, req.Keys.Auth, req.Level, name
		sub.User = s.currentUser(r)
		id := sub.ID
		err = writePushSubs(subs)
		pushMu.Unlock()
		if err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		jsonOK(w, map[string]string{"status": "ok", "id": id})
	case "unsubscribe":
		pushMu.Lock()
		subs := readPushSubs()
		kept := subs[:0]
		for _, x := range subs {
			if x.Endpoint != req.Endpoint {
				kept = append(kept, x)
			}
		}
		err := writePushSubs(kept)
		pushMu.Unlock()
		if err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		jsonOK(w, map[string]string{"status": "ok"})
	default:
		id, action, _ := strings.Cut(rest, "/")
		pushMu.Lock()
		subs := readPushSubs()
		idx := -1
		for i := range subs {
			if subs[i].ID == id {
				idx = i
			}
		}
		if idx < 0 {
			pushMu.Unlock()
			jsonErr(w, "nie ma takiego urządzenia", http.StatusNotFound)
			return
		}
		switch action {
		case "delete":
			subs = append(subs[:idx], subs[idx+1:]...)
			err := writePushSubs(subs)
			pushMu.Unlock()
			if err != nil {
				jsonErr(w, err.Error(), http.StatusInternalServerError)
				return
			}
			jsonOK(w, map[string]string{"status": "ok"})
		case "level":
			if req.Level == "" {
				pushMu.Unlock()
				jsonErr(w, "nieprawidłowy poziom", http.StatusBadRequest)
				return
			}
			subs[idx].Level = req.Level
			err := writePushSubs(subs)
			pushMu.Unlock()
			if err != nil {
				jsonErr(w, err.Error(), http.StatusInternalServerError)
				return
			}
			jsonOK(w, map[string]string{"status": "ok"})
		case "test":
			pushMu.Unlock()
			n := pushBroadcast(pushMessage{Title: "Nimbus: powiadomienie próbne", Body: "Działa! Tak będą wyglądać alarmy z serwera.", Sev: "info", URL: "/#notif", Tag: "test"}, id)
			pushMu.Lock()
			var last string
			for _, x := range readPushSubs() {
				if x.ID == id {
					last = x.LastErr
				}
			}
			pushMu.Unlock()
			if n == 0 {
				if last == "" {
					last = "telefon wypisał się z powiadomień — włącz je na nim ponownie"
				}
				jsonErr(w, last, http.StatusBadGateway)
				return
			}
			jsonOK(w, map[string]string{"status": "ok"})
		default:
			pushMu.Unlock()
			jsonErr(w, "not found", http.StatusNotFound)
		}
	}
}
