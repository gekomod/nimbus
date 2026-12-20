package api

import "testing"

func TestParseTimedatectlNTP(t *testing.T) {
	m := parseTimedatectlNTP("NTP=yes\nNTPSynchronized=no\n")
	if m["NTP"] != "yes" || m["NTPSynchronized"] != "no" { t.Fatalf("zły parse: %v", m) }
	if len(parseTimedatectlNTP("")) != 0 { t.Fatal("pusty wynik powinien dać pustą mapę") }
}
