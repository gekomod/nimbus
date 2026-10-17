# HPE iLO 4 — odczyt i ręczne sterowanie wentylatorami

Nimbus na stronie **Temperatury → Wentylatory** odczytuje czujniki BMC przez lokalne `ipmitool`. Ręczne sterowanie iLO4 jest opcjonalne i domyślnie wyłączone.

## Wymagania

- iLO 4 z odblokowanym firmware, które udostępnia polecenie `fan` przez SSH. Fabryczne firmware może nie obsługiwać ręcznego sterowania.
- SSH z uwierzytelnianiem kluczem albo hasłem. Dla hasła wymagany jest pakiet `sshpass` (`apt install sshpass`).
- Klucz hosta iLO zapisany w `known_hosts` i zweryfikowany z poziomu iLO. Nimbus używa `StrictHostKeyChecking=yes`; nie wyłącza weryfikacji hosta.
- Uprawnienia konta iLO do wykonywania poleceń wentylatorów.

## Konfiguracja usługi

Dodaj do override'u systemd usługi Nimbus (nazwę jednostki sprawdź przez `systemctl list-units '*nimbus*'`):

```ini
[Service]
Environment=NIMBUS_ILO4_FAN_CONTROL=1
Environment=NIMBUS_ILO4_HOST=ADRES_IPLO4
Environment=NIMBUS_ILO4_USER=root
```

Możesz też skonfigurować host, użytkownika i hasło w panelu Nimbus: **Temperatury → Wentylatory → Połączenie HPE iLO 4**. Hasło jest zapisywane lokalnie w `/var/lib/nimbus/ilo4_ssh.json` z uprawnieniami `0600`, nigdy w repozytorium. Dla logowania hasłem zainstaluj `apt install sshpass`. Puste pole hasła przy zapisie zachowuje już zapisane hasło.

Przed pierwszym połączeniem skonfiguruj wpis hosta w `known_hosts` użytkownika uruchamiającego usługę. Odcisk klucza porównaj z odciskiem pokazanym przez iLO; nie ufaj bez sprawdzenia samemu wynikowi `ssh-keyscan`. W panelu użyj **Zapisz i testuj SSH**.

Następnie wykonaj `systemctl daemon-reload` i zrestartuj usługę Nimbus.

## Zachowanie i bezpieczeństwo

- Sterowanie jest aktywne tylko po ustawieniu `NIMBUS_ILO4_FAN_CONTROL=1`, hosta i użytkownika.
- Nimbus wysyła polecenie `fan p N max PWM` — zgodne z iLO4 Unlock. Wartość `PWM` to surowa skala 0–255, nie procenty; interfejs ogranicza ją do 51–255 (około 20–100%), aby nie ustawić skrajnie niskiego limitu. `max` ustawia limit maksymalnej prędkości; `lock` blokuje wentylator na stałej wartości i nie jest używane przez suwak.
- Nie ma przycisku zatrzymania wentylatora dla iLO4. Dolny limit 20% jest zabezpieczeniem, a nie gwarancją prawidłowej temperatury dla każdego serwera.
- Gdy iLO nie obsługuje polecenia lub odrzuci je, API zwraca błąd zamiast raportować sukces.
- Tryb automatycznej krzywej Nimbus przez hwmon nie jest tym samym co automatyka iLO; dla HPE bez lokalnego PWM Nimbus nie udaje, że krzywa AUTO działa.
- Przetestuj ręczne sterowanie pod obciążeniem i monitoruj temperatury. Jeśli firmware iLO nie obsługuje polecenia `fan`, pozostaw sterowanie wyłączone i korzystaj z automatyki sprzętowej.
