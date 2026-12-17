package web

import "testing"

func TestBabUntuk(t *testing.T) {
	punya := func(role, key string) bool {
		for _, b := range babUntuk(role) {
			if b.Key == key {
				return true
			}
		}
		return false
	}
	if len(babUntuk("ADMIN")) != len(babPanduanSemua) {
		t.Fatal("admin harus melihat semua bab")
	}
	for _, c := range []struct {
		role, key string
		lihat     bool
	}{
		{"RADIOGRAFER", "a", true}, {"RADIOGRAFER", "b", true}, {"RADIOGRAFER", "c", false}, {"RADIOGRAFER", "f", false},
		{"DOKTER", "c", true}, {"DOKTER", "b", false}, {"DOKTER", "d", true}, {"DOKTER", "j", false},
	} {
		if punya(c.role, c.key) != c.lihat {
			t.Errorf("%s bab %s: lihat=%v", c.role, c.key, !c.lihat)
		}
	}
}
