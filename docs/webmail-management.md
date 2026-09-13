# Webmail: wiadomości i ustawienia

- Zaznaczanie widocznych wiadomości (lista pokazuje do 50 najnowszych), zbiorcze przenoszenie oraz usuwanie.
- Poza Koszem usuwanie wykonuje UID MOVE do folderu oznaczonego jako Trash albo tworzy Trash, jeśli go brakuje.
- W Koszu trwałe usuwanie wykonuje UID STORE i UID EXPUNGE wyłącznie dla zaznaczonego UID. Nie używa globalnego EXPUNGE.
- API sprawdza UIDVALIDITY i istnienie wiadomości; zmiana folderu na serwerze wymaga odświeżenia zaznaczenia. Błędy pojedynczych wiadomości pozostają widoczne, a niepotwierdzone operacje nie znikają z listy.
- Wymagane rozszerzenia: MOVE dla przenoszenia, UIDPLUS dla trwałego usuwania. Brak obsługi jest raportowany przed mutacją wiadomości.
- Foldery pochodzą z LIST, z obsługą nazw w modified UTF-7 i oznaczeń specjalnych IMAP.
- Ustawienia pozwalają tworzyć foldery, zmieniać ich nazwy i usuwać foldery, które przy sprawdzeniu są puste. Foldery systemowe i foldery zawierające podfoldery są chronione.
- Zmiana własnego hasła wymaga obecnego hasła i konta w /etc/dovecot/users. API nie przyjmuje adresu innego konta w treści żądania. Po sukcesie aktualizowane są dane bieżącej sesji w pamięci.
- Login przekazuje hasło z formularza bez odczytywania przypadkowego inputa w DOM.
- Nie dodaje się wymyślonego UID do listy po wysłaniu wiadomości.

Kontrakty IMAP:
https://www.rfc-editor.org/rfc/rfc6851.html
https://www.rfc-editor.org/rfc/rfc4315.html

Walidacja: build frontendu, testy JS częściowych błędów, anulowania, braku UIDVALIDITY i zmiany hasła. Dodano testy Go kodowania folderów, parsowania LIST/UIDVALIDITY i odrzucenia odpowiedzi NO zawierającej słowo OK. Testy Go i integracja z Dovecot wymagają środowiska z Go i serwerem IMAP; lokalnie pozostają nieuruchomione.
