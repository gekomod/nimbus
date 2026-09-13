# Nimbus Desktop

Nowy pulpit korzysta z istniejącego rejestru 36 ekranów i API Nimbusa.

- Skróty: Pliki, Magazyn, KVM, Pobieranie. Dolny pasek zawiera także otwarte aplikacje.
- Menu aplikacji: ikona siatki lub Ctrl/Cmd+K; wyszukiwanie, Escape i obsługa klawiatury.
- Czerwony przycisk zamyka aplikację; żółty minimalizuje, zielony maksymalizuje/przywraca okno. Pasek tytułu umożliwia przeciąganie i maksymalizowanie dwuklikiem. Na telefonie pozycja jest stała.
- Przełączanie aplikacji i minimalizacja zachowują ich stan. Zamknięcie usuwa lokalny stan widoku; długie operacje obsługuje istniejące API danej aplikacji.
- Bezpośrednie linki #files, #disks itd. oraz historia przeglądarki otwierają właściwy ekran.
- Przycisk księżyca/słońca przełącza motyw zapisywany w localStorage.
- Dane serwera pozostają rzeczywiste; tło jest wyłącznie dekoracyjne.

## Weryfikacja

`make js`, `node --test tests/*.test.cjs`, `node tests/desktop-screens-smoke.cjs`.

Test ekranów sprawdza początkowy render wszystkich 36 aplikacji przy pustych danych, bez uruchamiania efektów/API. Nie zastępuje testów integracyjnych na NAS ani wizualnego sprawdzenia w przeglądarce.

Tło: web/static/desktop-mountains.webp, wygenerowane wbudowanym imagegen. Prompt: pojedyncza fotorealistyczna tapeta 16:9, ośnieżone alpejskie góry i spokojne błękitne jezioro, chłodne dzienne światło, bez interfejsu, tekstu i ikon. Ikony oraz cały interfejs są renderowane w kodzie.
