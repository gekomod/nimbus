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

## Pasek i własne skróty

Dolny pasek ma układ inspirowany Windows 11: Start, wyśrodkowane ikony aplikacji, znaczniki otwartych okien, zegar lokalny przeglądarki i przycisk Pokaż pulpit po prawej. Kliknięcie aktywnej aplikacji minimalizuje okno; kolejne przywraca je.

Ikony pulpitu mają 40 px. W menu Start wybierz „+ Na pulpit” przy dowolnej aplikacji. „✓ Na pulpicie” albo krzyżyk przy skrócie usuwa wyłącznie skrót. Zestaw zapisuje się osobno dla użytkownika w tej przeglądarce; dopuszczalny jest pusty pulpit. Wyłączone moduły nie pokazują skrótów do czasu ponownego włączenia.

## Układ pulpitu

Skróty układają się poziomo w siatce o stałych komórkach 84 × 88 px (76 × 84 px na telefonie). Dłuższe nazwy zajmują najwyżej dwa wiersze. Maksymalizacja wypełnia całą szerokość i wysokość nad paskiem zadań, także po wcześniejszym przesunięciu okna.

Wszystkie kontrolki są na jednym dolnym pasku: nowe wektorowe logo Nimbus, Start, wyszukiwanie, aplikacje, motyw, powiadomienia i wylogowanie. Na mniejszych ekranach lista aplikacji przewija się poziomo.

Aktualizacja: ikony wypełniają pulpit pionowymi kolumnami, kolejne kolumny pojawiają się po prawej. Okno znajduje się ponad ikonami, a jego boczne krawędzie i dolne narożniki pozwalają zmieniać rozmiar. Można rozszerzać okno w lewo nad skróty. Maksymalizacja pomija ręczny rozmiar; przywrócenie odtwarza go.
