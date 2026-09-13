# Centrum mediów

Widok Media ma listę serwerów, wybór aplikacji i panel szczegółów po prawej. Kolory korzystają z jasnego/ciemnego motywu Nimbusa.

- Rzeczywisty status, wersja, adres, port, lokalna usługa i autostart.
- Uruchomienie, zatrzymanie, restart, włączenie i wyłączenie autostartu wykrytej lokalnej usługi systemd; wynik i błędy pozostają widoczne.
- Katalog Jellyfin, Plex, Emby i Navidrome. Instalacja sprawdza pakiet przez istniejący menedżer APT i strumieniuje log. Wymaga dostępności pakietu w repozytoriach hosta; nie dodaje samodzielnie repozytoriów producentów.
- Dodawanie istniejącego połączenia, edycja i usuwanie konfiguracji bez odinstalowania aplikacji.
- Pobieranie bibliotek i sesji Jellyfin/Emby/Plex przez proxy NAS. Folderami bibliotek zarządza panel samej aplikacji, otwierany przyciskiem „Zarządzaj folderami”. Brak zintegrowanego edytora ścieżek bibliotek oraz odczytu sesji Navidrome.
- Kontenery i serwery zdalne można otworzyć, ale nie są sterowane systemctl; kontenerami zarządza moduł Docker.

Konfiguracja zapisuje się atomowo w /etc/nimbus/media.json, z prywatnymi uprawnieniami. Przy pierwszym odczycie zachowano zgodność z istniejącym /etc/nas-panel/media.json. Polling nie zapisuje konfiguracji i nie mutuje danych pod blokadą odczytu. Błędy zapisu i poleceń są przekazywane do interfejsu.

Weryfikacja: make js; node --test tests/*.test.cjs; node tests/desktop-screens-smoke.cjs. Testy jednostkowe nie sprawdzają systemd, APT ani zewnętrznych API. W środowisku wykonania brak kompilatora Go i przeglądarki.
