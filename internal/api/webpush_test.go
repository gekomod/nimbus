package api

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakePhone: klucze, które w prawdziwym telefonie trzyma przeglądarka.
type fakePhone struct {
	priv *ecdh.PrivateKey
	auth []byte
}

func newFakePhone(t *testing.T) *fakePhone {
	p, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a := make([]byte, 16)
	rand.Read(a)
	return &fakePhone{p, a}
}

func (f *fakePhone) keys() (string, string) {
	return b64u.EncodeToString(f.priv.PublicKey().Bytes()), b64u.EncodeToString(f.auth)
}

// decrypt: odszyfrowanie po stronie przeglądarki wg RFC 8291.
func (f *fakePhone) decrypt(t *testing.T, body []byte) []byte {
	t.Helper()
	salt, rs, idlen := body[:16], binary.BigEndian.Uint32(body[16:20]), int(body[20])
	if rs != 4096 || idlen != 65 {
		t.Fatalf("nagłówek: rs=%d idlen=%d", rs, idlen)
	}
	asPubB := body[21 : 21+idlen]
	asPub, err := ecdh.P256().NewPublicKey(asPubB)
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := f.priv.ECDH(asPub)
	prkKey := hmacSHA256(f.auth, shared)
	info := append(append([]byte("WebPush: info\x00"), f.priv.PublicKey().Bytes()...), asPubB...)
	ikm := hmacSHA256(prkKey, append(info, 1))
	prk := hmacSHA256(salt, ikm)
	cek := hmacSHA256(prk, []byte("Content-Encoding: aes128gcm\x00\x01"))[:16]
	nonce := hmacSHA256(prk, []byte("Content-Encoding: nonce\x00\x01"))[:12]
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	pt, err := gcm.Open(nil, nonce, body[21+idlen:], nil)
	if err != nil {
		t.Fatalf("odszyfrowanie: %v", err)
	}
	if pt[len(pt)-1] != 2 {
		t.Fatalf("brak znacznika ostatniego rekordu")
	}
	return pt[:len(pt)-1]
}

func pushSetup(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	oldKey, oldSubs, oldClient, oldHost := pushKeyFile, pushSubsFile, pushClient, pushHostOK
	pushKeyFile, pushSubsFile = filepath.Join(dir, "webpush.json"), filepath.Join(dir, "subs.json")
	t.Cleanup(func() { pushKeyFile, pushSubsFile, pushClient, pushHostOK = oldKey, oldSubs, oldClient, oldHost })
}

func TestPushEncryptionRoundTrip(t *testing.T) {
	ph := newFakePhone(t)
	p256, auth := ph.keys()
	msg := []byte(`{"title":"Kopia zapasowa nieudana: Dokumenty","body":"zażółć gęślą jaźń"}`)
	body, err := pushEncrypt(msg, p256, auth)
	if err != nil {
		t.Fatal(err)
	}
	if got := ph.decrypt(t, body); string(got) != string(msg) {
		t.Fatalf("treść: %s", got)
	}
	if _, err := pushEncrypt(msg, p256, "krótki"); err == nil {
		t.Fatal("zły sekret przeszedł")
	}
	if _, err := pushEncrypt(msg, "AAAA", auth); err == nil {
		t.Fatal("zły klucz przeszedł")
	}
}

// Wektor testowy z RFC 8291, dodatek A — zgodność z przeglądarkami, nie tylko z samym sobą.
func TestPushEncryptionRFC8291Vector(t *testing.T) {
	d := func(s string) []byte {
		b, err := b64u.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	asPriv, err := ecdh.P256().NewPrivateKey(d("yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	uaPub, err := ecdh.P256().NewPublicKey(d("BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"))
	if err != nil {
		t.Fatal(err)
	}
	body, err := pushEncryptWith([]byte("When I grow up, I want to be a watermelon"), uaPub, d("BTBZMqHH6r4Tts7J_aSIgg"), asPriv, d("DGv6ra1nlYgDCS1FRnbzlw"))
	if err != nil {
		t.Fatal(err)
	}
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if got := b64u.EncodeToString(body); got != want {
		t.Fatalf("niezgodne z RFC 8291:\n got %s\nwant %s", got, want)
	}
}

func TestPushVAPIDSignature(t *testing.T) {
	pushSetup(t)
	k, err := pushLoadKeys()
	if err != nil {
		t.Fatal(err)
	}
	// drugi odczyt — te same klucze z pliku
	k2, _ := pushLoadKeys()
	if k2.Public != k.Public || k2.priv.D.Cmp(k.priv.D) != 0 {
		t.Fatal("klucze zmieniły się po odczycie")
	}
	h, err := pushVAPID(k, "https://fcm.googleapis.com/fcm/send/abc")
	if err != nil {
		t.Fatal(err)
	}
	tPart, kPart, ok := strings.Cut(strings.TrimPrefix(h, "vapid t="), ", k=")
	if !ok || kPart != k.Public {
		t.Fatalf("nagłówek: %s", h)
	}
	parts := strings.Split(tPart, ".")
	claims, _ := b64u.DecodeString(parts[1])
	var c map[string]any
	json.Unmarshal(claims, &c)
	if c["aud"] != "https://fcm.googleapis.com" || c["sub"] == "" {
		t.Fatalf("claims: %s", claims)
	}
	sig, _ := b64u.DecodeString(parts[2])
	pubB, _ := b64u.DecodeString(k.Public)
	x, y := elliptic.Unmarshal(elliptic.P256(), pubB)
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(&ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("podpis JWT nieprawidłowy")
	}
}

func TestPushSubscribeSendAndCleanup(t *testing.T) {
	pushSetup(t)
	ph := newFakePhone(t)
	var mu sync.Mutex
	var got []pushMessage
	status := 201
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") || r.Header.Get("Content-Encoding") != "aes128gcm" {
			w.WriteHeader(400)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var m pushMessage
		json.Unmarshal(ph.decrypt(t, b), &m)
		mu.Lock()
		got = append(got, m)
		st := status
		mu.Unlock()
		w.WriteHeader(st)
	}))
	defer srv.Close()
	pushClient = srv.Client()
	pushHostOK = func(h string) bool { return h == "127.0.0.1" }
	s := &Server{}
	call := func(path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("User-Agent", "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 Chrome/131.0 Mobile Safari/537.36")
		s.handlePush(rec, req)
		return rec
	}
	p256, auth := ph.keys()
	sub := func(endpoint, level string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(map[string]any{"endpoint": endpoint, "keys": map[string]string{"p256dh": p256, "auth": auth}, "level": level})
		return call("/api/push/subscribe", string(b))
	}
	if rec := sub("https://evil.example.com/x", "all"); rec.Code != 400 {
		t.Fatalf("obca usługa: %d", rec.Code)
	}
	if rec := sub(strings.Replace(srv.URL, "https", "http", 1)+"/x", "all"); rec.Code != 400 {
		t.Fatalf("http: %d", rec.Code)
	}
	rec := sub(srv.URL+"/push/1", "important")
	if rec.Code != 200 {
		t.Fatalf("subskrypcja: %s", rec.Body)
	}
	// ponowne włączenie z tego samego telefonu — bez duplikatu
	sub(srv.URL+"/push/1", "important")
	subs := readPushSubs()
	if len(subs) != 1 || subs[0].Name != "Android · Chrome" || subs[0].Level != "important" {
		t.Fatalf("urządzenia: %+v", subs)
	}
	id := subs[0].ID
	// próbne — dochodzi zaszyfrowane, z tytułem
	if rec := call("/api/push/"+id+"/test", ""); rec.Code != 200 || len(got) != 1 || !strings.Contains(got[0].Title, "próbne") {
		t.Fatalf("test: %d %s %+v", rec.Code, rec.Body, got)
	}
	// „tylko ważne”: info pominięte, crit wysłane
	if n := pushBroadcast(pushMessage{Title: "Info", Sev: "info"}, ""); n != 0 {
		t.Fatalf("info wysłane: %d", n)
	}
	if n := pushBroadcast(pushMessage{Title: "Awaria", Sev: "crit"}, ""); n != 1 || got[len(got)-1].Title != "Awaria" {
		t.Fatalf("crit: %d", n)
	}
	if readPushSubs()[0].LastOK.IsZero() {
		t.Fatal("brak czasu ostatniej wysyłki")
	}
	// GET nie zdradza kluczy ani adresu
	rec = httptest.NewRecorder()
	s.handlePush(rec, httptest.NewRequest("GET", "/api/push", nil))
	if strings.Contains(rec.Body.String(), auth) || strings.Contains(rec.Body.String(), "/push/1") || !strings.Contains(rec.Body.String(), "public_key") {
		t.Fatalf("GET: %s", rec.Body)
	}
	// telefon wypisany (410) — urządzenie znika z listy
	mu.Lock()
	status = 410
	mu.Unlock()
	pushBroadcast(pushMessage{Title: "Awaria 2", Sev: "crit"}, "")
	if len(readPushSubs()) != 0 {
		t.Fatalf("wypisane urządzenie zostało: %+v", readPushSubs())
	}
}
