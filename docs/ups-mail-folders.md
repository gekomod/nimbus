# UPS, foldery i logowanie do poczty

UPS i poczta otrzymały nagłówki, karty urządzenia/usług oraz responsywny układ korzystający z jasnego i ciemnego motywu. UPS pokazuje brak odczytu zamiast modelu producenta, nominalnej mocy, czasu podtrzymania i historii testów wpisanych na stałe. Historia napięcia pochodzi z endpointu historii. Plan sekwencji wyłączenia pozostaje lokalnym szkicem, co jest jawnie opisane; ta zmiana nie dodaje silnika wykonującego takie plany.

Menedżer plików ma istniejące przyciski „Nowy folder” i „Usuń” po wyborze pliku/folderu. Tworzenie sprawdza nazwę i konflikt (409). API wymaga ścieżek bezwzględnych. Usunięcie folderu wymaga potwierdzenia obejmującego zawartość; całe żądanie jest walidowane przed wykonaniem, a odpowiedź zawiera osobny wynik dla każdej ścieżki.

## Poczta

- Dotychczas dodawanie kont tworzyło katalogi cur/new/tmp bezpośrednio pod kontem, a konfigurator oczekiwał Maildir. Pomijało też błędy zapisu i własność katalogów.
- Nowe konta korzystają z /var/mail/vhosts/domena/użytkownik/Maildir, identycznie jak konfiguracja userdb. Usuwanie kont nie usuwa wiadomości.
- Konfiguracja Dovecot 2.3/2.4 ma odrębne szablony. Usunięto nieprawidłową dyrektywę schematu hasła i częściowe komentowanie bloku systemowego.
- Każdy modyfikowany plik konfiguracji ma prywatną kopię .nimbus-backup-DATA. Błąd walidacji lub restartu przywraca edytowane pliki. Naprawa uprawnień Maildir jest osobną operacją i nie jest cofana z konfiguracją.
- Przy tworzeniu konta konfigurator uruchamia się, jeżeli brakuje aktualnego znacznika Nimbus. Istniejące konta: Poczta → Konta → Napraw konfigurację logowania → Test logowania.
- Hasła zapisywane atomowo, z zachowaniem pozostałych pól wpisu konta przy zmianie hasła. Logowanie testowe sprawdza również SELECT INBOX.
- Klient IMAP cytuje zawsze dane, odrzuca CR/LF/NUL, preferuje 993 i obsługuje STARTTLS na lokalnym 143. Zachowuje istniejące dopuszczenie samopodpisanego certyfikatu połączenia loopback.
- Konfigurator nie przenosi starych wiadomości z innych baz, nie ustawia publicznego DNS, certyfikatów ani dostarczania Postfix. Dotyczy lokalnych kont passwd-file zarządzanych przez Nimbus.

Szablony sprawdzono względem dokumentacji:
- https://doc.dovecot.org/2.3/configuration_manual/authentication/passwd_file/
- https://doc.dovecot.org/2.4.1/core/config/auth/databases/passwd_file.html
- https://doc.dovecot.org/2.4.1/core/config/auth/databases/static.html

Weryfikacja lokalna: build frontendu, testy JS, początkowy render wszystkich podstron. Dodano testy Go szablonów, cytowania IMAP i API folderów; brak kompilatora Go w środowisku uniemożliwia ich uruchomienie. Brak przeglądarki i dostępu do NUT/Dovecot na docelowym NAS.
