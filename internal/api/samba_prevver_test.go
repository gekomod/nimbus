package api

import (
	"strings"
	"testing"
)

func TestSetSectionPreviousVersions(t *testing.T) {
	conf := strings.Split(`[global]
   workgroup = WORKGROUP

[zdjecia]
   path = /tank/zdjecia
   read only = no
   vfs objects = catia fruit streams_xattr

[dokumenty]
   path = /tank/dokumenty`, "\n")

	on, err := setSectionPreviousVersions(conf, "zdjecia", true)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(on, "\n")
	for _, want := range []string{
		"   vfs objects = shadow_copy2 catia fruit streams_xattr",
		"   shadow:snapdir = .zfs/snapshot",
		"   shadow:format = ly-%Y-%m-%d_%H-%M",
		"   shadow:localtime = yes",
		"   read only = no",
		"\n\n[dokumenty]\n   path = /tank/dokumenty",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("brak %q w:\n%s", want, got)
		}
	}
	if strings.Count(got, "shadow:snapdir") != 1 {
		t.Errorf("shadow tylko w jednej sekcji:\n%s", got)
	}

	// ponowne włączenie nie dubluje
	again, _ := setSectionPreviousVersions(on, "zdjecia", true)
	if strings.Join(again, "\n") != got {
		t.Errorf("drugie włączenie zmieniło plik:\n%s", strings.Join(again, "\n"))
	}

	off, _ := setSectionPreviousVersions(on, "zdjecia", false)
	if strings.Join(off, "\n") != strings.Join(conf, "\n") {
		t.Errorf("wyłączenie nie przywróciło oryginału:\n%s", strings.Join(off, "\n"))
	}

	// udział bez vfs objects: po wyłączeniu linia vfs znika całkiem
	on2, _ := setSectionPreviousVersions(conf, "dokumenty", true)
	off2, _ := setSectionPreviousVersions(on2, "dokumenty", false)
	if strings.Contains(strings.Join(off2, "\n"), "vfs objects = \n") || strings.Join(off2, "\n") != strings.Join(conf, "\n") {
		t.Errorf("zostały śmieci:\n%s", strings.Join(off2, "\n"))
	}
	if _, err := setSectionPreviousVersions(conf, "brak", true); err == nil {
		t.Error("brak błędu dla nieistniejącego udziału")
	}
}

// Nazwy migawek panelu muszą pasować do formatu shadow_copy2: pierwsze "ly-" tuż przed datą.
func TestShadowCopyMatchesAutoSnapshotNames(t *testing.T) {
	for _, kind := range []string{"hourly", "daily", "weekly", "monthly"} {
		name := "nimbus-auto-" + kind + "-2026-12-20_15-42"
		i := strings.Index(name, "ly-")
		if name[i:] != "ly-2026-12-20_15-42" {
			t.Errorf("%s: ogranicznik trafia w %q", kind, name[i:])
		}
	}
}
