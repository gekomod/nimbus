# HPE iLO 4 — odczyt i ręczne sterowanie wentylatorami

Nimbus na stronie **Temperatury → Wentylatory** odczytuje czujniki BMC przez lokalne `ipmitool`. Ręczne sterowanie iLO4 jest opcjonalne i domyślnie wyłączone.

## Wymagania

- iLO 4 z odblokowanym firmware, które udostępnia polecenie `fan` przez SSH. Fabryczne firmware może nie obsługiwać ręcznego sterowania.
- SSH z uwierzytelnianiem kluczem z konta systemowego, na którym działa Nimbus.
- Klucz hosta iLO zapisany w `known_hosts` i zweryfikowany z poziomu iLO. Nimbus używa `StrictHostKeyChecking=yes`; nie wyłącza weryfikacji hosta.
- Uprawnienia konta iLO do wykonywania poleceń wentylatorów.

## Konfiguracja usługi

Dodaj do override'u systemd usługi Nimbus (nazwę jednostki sprawdź przez `systemctl list-units '*nimbus*'`):

```ini
[Service]
Environment=NIMBUS_ILO4_FAN_CONTROL=1
Environment=NIMBUS_ILO4_HOST=192.168.31.169
Environment=NIMBUS_ILO4_USER=root
```

Zastąp adres i nazwę użytkownika wartościami z własnej sieci. Nie zapisuj hasła w konfiguracji ani w repozytorium — obsługiwane jest uwierzytelnianie kluczem SSH.

Przed włączeniem sterowania skonfiguruj klucz SSH i wpis hosta w `known_hosts` **użytkownika uruchamiającego usługę**. Odcisk klucza porównaj z odciskiem pokazanym przez iLO; nie ufaj bez sprawdzenia samemu wynikowi `ssh-keyscan`.

Następnie wykonaj `systemctl daemon-reload` i zrestartuj usługę Nimbus.

## Zachowanie i bezpieczeństwo

- Sterowanie jest aktywne tylko po ustawieniu `NIMBUS_ILO4_FAN_CONTROL=1`, hosta i użytkownika.
- Nimbus wysyła wyłącznie polecenie o stałym kształcie `fan p N lock P`; numer wentylatora jest ograniczony do 1–32, a prędkość do 20–100%.
- Nie ma przycisku zatrzymania wentylatora dla iLO4. Dolny limit 20% jest zabezpieczeniem, a nie gwarancją prawidłowej temperatury dla każdego serwera.
- Gdy iLO nie obsługuje polecenia lub odrzuci je, API zwraca błąd zamiast raportować sukces.
- Tryb automatycznej krzywej Nimbus przez hwmon nie jest tym samym co automatyka iLO; dla HPE bez lokalnego PWM Nimbus nie udaje, że krzywa AUTO działa.
- Przetestuj ręczne sterowanie pod obciążeniem i monitoruj temperatury. Jeśli firmware iLO nie obsługuje polecenia `fan`, pozostaw sterowanie wyłączone i korzystaj z automatyki sprzętowej.
