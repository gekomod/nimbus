package api

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// sameOriginRequest odrzuca zmieniające stan żądania wysłane z innej strony (CSRF).
// Ciasteczko SameSite=Lax nie chroni przed stronami z tej samej domeny nadrzędnej
// (np. aplikacje proxowane na subdomenach) ani przed formularzem text/plain.
// Klienci spoza przeglądarki nie wysyłają Origin ani Sec-Fetch-Site — przechodzą.
func sameOriginRequest(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "null" {
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" { return false }
		if strings.EqualFold(u.Host, r.Host) { return true }
		for _, h := range strings.Split(r.Header.Get("X-Forwarded-Host"), ",") {
			if h = strings.TrimSpace(h); h != "" && strings.EqualFold(u.Host, h) { return true }
		}
		return false
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
		return true
	}
	return false
}

// loginLimiter — po 5 nieudanych próbach z jednego adresu w ciągu 15 minut
// blokuje logowanie z tego adresu na 15 minut.
type loginLimiter struct {
	mu    sync.Mutex
	fails map[string][]time.Time
}

var logins = &loginLimiter{fails: map[string][]time.Time{}}

const (
	loginMaxFails = 5
	loginWindow   = 15 * time.Minute
)

func (l *loginLimiter) recent(ip string, now time.Time) []time.Time {
	kept := l.fails[ip][:0]
	for _, t := range l.fails[ip] {
		if now.Sub(t) < loginWindow { kept = append(kept, t) }
	}
	if len(kept) == 0 { delete(l.fails, ip) } else { l.fails[ip] = kept }
	return kept
}

func (l *loginLimiter) blocked(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.recent(ip, time.Now())) >= loginMaxFails
}

func (l *loginLimiter) fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.fails[ip] = append(l.recent(ip, now), now)
	if len(l.fails) > 10000 { // ochrona pamięci przy masowych próbach
		for k := range l.fails { l.recent(k, now) }
	}
}

func (l *loginLimiter) reset(ip string) {
	l.mu.Lock()
	delete(l.fails, ip)
	l.mu.Unlock()
}
