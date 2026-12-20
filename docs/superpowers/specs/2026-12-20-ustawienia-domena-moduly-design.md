# Ustawienia: domena panelu + SSL, pełna lista modułów, koniec z mockami

Data: 2026-12-20

## Po co
Ekran Ustawienia w większości udaje: przełączniki niczego nie zapisują, dane są wpisane na sztywno.
Brakuje przełączników części modułów, a panel nie ma własnej domeny ani certyfikatu SSL —
wchodzi się na `http://IP:port`. Cel: wejść na panel przez `https://nas.domena.pl` z ważnym
certyfikatem, a w Ustawieniach widzieć tylko rzeczy, które naprawdę działają.

## Cele
1. Zakładka **Domena i SSL** w Ustawieniach — domena panelu, certyfikat, przekierowanie HTTPS.
2. Zakładka **Moduły** pokazuje wszystkie moduły z menu i nie rozjeżdża się przy dodawaniu ekranów.
3. Każdy element Ustawień jest podpięty do backendu albo usunięty / zamieniony na odnośnik.

## Nie-cele
- Domena główna nie jest bazą dla subdomen usług — od tego jest Reverse Proxy (decyzja użytkownika).
- Brak nowego systemu kopii zapasowych, zarządzania energią, wielojęzyczności.
- Brak DNS-01 / wildcardów — tylko HTTP-01, jak w proxy.

## Anty-cele
- Druga kopia logiki certyfikatów obok reverse proxy.
- Panel widoczny jako trasa na liście proxy (możliwy do usunięcia / rozjechania).
- Jakikolwiek przełącznik, który wygląda na działający, a nic nie robi.
- Odcięcie się od panelu: wpisanie domeny nie może zablokować dostępu przez IP:port.

## Podejścia
- **A. Osobne ustawienie „domena panelu” korzystające z istniejącego ACME/certyfikatów (WYBRANE).**
  Panel już dziś jest serwowany na :443 dla każdego hosta bez trasy proxy (`ProxyHandler` → `s.mux`).
  Wystarczy dopuścić domenę panelu w `acmeHostPolicy`, w `GetCertificate` obsłużyć tryb „własny plik”
  przez `loadCustomProxyCertificate`, a w `proxyHTTPHandler` dodać przekierowanie na HTTPS.
- B. Panel jako zablokowana trasa proxy — odrzucone: panel proxowany sam przez siebie (dodatkowy skok dla
  terminala/WebSocketów/uploadów) i wyjątki w kodzie proxy.
- C. Ręczna trasa proxy na 127.0.0.1 — odrzucone: to samo + nic w Ustawieniach.

## Projekt

### 1. Domena i SSL (backend)
- Plik `/etc/nas-panel/panel-domain.json` (zapis atomowy jak `proxy-routes.json`):
  `{ domain, acme_email, tls_mode: "acme"|"custom"|"none", cert_file, key_file, force_https }`.
- `GET/POST /api/settings/panel-domain`:
  - walidacja domeny tym samym `domainPattern` co proxy; odrzucenie, jeśli domena jest już trasą proxy;
  - `custom`: pliki tylko z `certificateRoots`/`privateKeyRoots` (jak proxy), certyfikat musi pasować do domeny;
  - `GET` zwraca też stan: wynik DNS (czy rekord A/AAAA wskazuje na adresy tego serwera — informacyjnie,
    nie blokuje zapisu), stan ACME z `acmeStates` (issued/error/pending + data wygaśnięcia),
    a dla `custom` datę wygaśnięcia z pliku.
- `POST /api/settings/panel-domain/issue` — wymusza wystawienie (jak `requestACMECertificate` dla proxy).
- `acmeHostPolicy` dopuszcza domenę panelu, gdy `tls_mode=acme`.
- E-mail ACME: z pliku, `NIMBUS_ACME_EMAIL` jako wartość zapasowa. Ponieważ `autocert.Manager` czyta
  `Email` przy starcie, zmiana e-maila działa od następnego restartu usługi — UI to mówi wprost.
- `force_https`: przekierowanie 308 w `proxyHTTPHandler` tylko dla Host == domena panelu i tylko gdy
  certyfikat jest gotowy (issued / custom wczytany). Dostęp przez IP:port zawsze zostaje.
- Przy starcie: jeśli `tls_mode=acme`, domena panelu dołącza do `startExistingACMECertificates`.

### 2. Domena i SSL (UI) — nowa zakładka w Ustawieniach
Pola: domena, e-mail Let's Encrypt, tryb certyfikatu (Let's Encrypt / własny plik z listy
`/api/proxy/certificates` / brak), przełącznik „Przekieruj HTTP → HTTPS”.
Panel stanu: DNS ✓/✗ z adresami, certyfikat (wydawca, ważny do, błąd ACME dosłownie), przycisk
„Wystaw teraz”, link „Otwórz https://domena”. Błędy pokazywane prawdziwe, bez fałszywego „ok”.

### 3. Moduły
- Lista modułów budowana z nawigacji (`data.jsx`) — każdy ekran z menu poza Pulpitem i Ustawieniami
  dostaje przełącznik. Opisy/ikony z `MODULES_DEFAULT` zostają jako metadane, brakujące (vpn, remote,
  optional_apps) uzupełnione; domyślnie włączony, jeśli brak wpisu.
- Grupa „Sieć” / „Bezpieczeństwo” itd. brana z menu; kolor grupy dla „Bezpieczeństwo” dodany.
- Zapis zgłasza błąd zamiast cichego `.catch(()=>{})`.

### 4. Mocki — co z czym
| Miejsce | Decyzja |
|---|---|
| Ogólne: nazwa hosta, strefa czasowa | bez zmian (działa) |
| Ogólne: Język interfejsu | usunąć (jest tylko polski) |
| Ogólne: NTP | zamienić na stan z `timedatectl` (synchronizacja tak/nie, usługa NTP) — tylko odczyt |
| Ogólne: karta „Bezpieczeństwo” (5 przełączników) | usunąć; odnośniki do ekranów Zabezpieczenia, SSH, Użytkownicy |
| Kopie zapasowe (tabela na sztywno) | usunąć zakładkę (brak backendu) |
| Powiadomienia (kanały na sztywno) | prawdziwa lista z `/api/notifications/channels` (nazwa, typ, włączony) + przycisk „Zarządzaj” → ekran Powiadomienia |
| Zasilanie: karta UPS | prawdziwy skrót z `/api/ups/status` albo „UPS nie skonfigurowany”, link → ekran UPS; restart/wyłącz zostają |
| Zasilanie: „Zarządzanie energią” | usunąć (brak backendu) |
| Docker, Uruchamianie, 2FA, Aktualizacje | bez zmian |

## Decyzje użytkownika
- Domena służy tylko panelowi; subdomeny usług zostają w Reverse Proxy.
- Podejście A.

## Zostawione budowniczemu
Układ wizualny w istniejącym stylu ekranu, nazwy funkcji, testy (Go: walidacja, host policy,
przekierowanie; node: render zakładek i listy modułów).
