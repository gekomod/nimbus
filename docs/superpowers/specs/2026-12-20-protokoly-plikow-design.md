# Usługi plików — brakujące protokoły

**Cel:** w Magazyn → Usługi plików każdy kafelek ma działać naprawdę. AFP i rsync były atrapami, a WebDAV miał tylko makietę.

**Zakres (zatwierdzony):**
1. **Time Machine przez SMB** zamiast AFP. Udziały Samby z `vfs_fruit` (`fruit:time machine`). Ścieżka to `<baza>/%U`, więc każdy użytkownik ma własny folder 0700 i własny limit. Do wykrywania przez Maca potrzebny jest avahi-daemon (dodany do komponentu samba w instalatorze).
2. **Serwer rsync.** Moduły trzymane w `/etc/nas-panel/rsyncd.json`, z których powstaje `/etc/rsyncd.conf`. Ręcznie pisana konfiguracja jest najpierw kopiowana do `.nimbus-bak`. Hasła są tylko w `/etc/rsyncd.secrets` (0600) i API ich nie zwraca. Pliki zapisują się jako właściciel katalogu modułu.
3. **WebDAV wbudowany w Nimbusa** (`golang.org/x/net/webdav`), bez Apache:
   - działa na osobnym porcie (domyślnie 8443);
   - loguje kontami systemowymi przez PAM; udany login jest pamiętany 5 minut, a po 10 nieudanych próbach adres IP jest blokowany na 10 minut;
   - każdy udział ma listę użytkowników i tryb tylko do odczytu;
   - dowiązania symboliczne nie mogą prowadzić poza udział;
   - nowe pliki dostają właściciela zalogowanego użytkownika;
   - HTTPS używa certyfikatu domeny panelu i bez niego nie da się go włączyć.
4. **iSCSI** — osobno, później.

**Odrzucone:**
- AFP/netatalk: Apple go wycofało, a pakiet bywa niedostępny w Debianie.
- Apache mod_dav: osobna usługa i konfiguracja do utrzymania.
- TFTP i S3: rzadko potrzebne w NAS.
