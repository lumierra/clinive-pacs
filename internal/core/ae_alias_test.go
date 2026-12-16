package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCekAEAlias(t *testing.T) {
	c := testCore()
	c.Cfg.AETitle = "BRIDGE"
	c.Cfg.DataDir = t.TempDir()
	if err := os.MkdirAll(filepath.Join(c.Cfg.DataDir, "worklist", "LAIN"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, salah := range []string{"", "ADA SPASI", "../X", "BRIDGE", "TERLALU_PANJANG_SEKALI", "LAIN", "PACS"} {
		if err := c.CekAEAlias(salah, []string{"PACS"}); err == nil {
			t.Errorf("%q harus ditolak", salah)
		}
	}
	if err := c.CekAEAlias("PACS_LAMA-1", []string{"PACS"}); err != nil {
		t.Errorf("harus diterima: %v", err)
	}
}
