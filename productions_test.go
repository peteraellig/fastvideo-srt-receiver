package main

// General setup: productions from and to other folders.

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProductionFiles(t *testing.T) {
	dir, stick := t.TempDir(), t.TempDir()
	cfg := defaultConfig()
	cfg.MuxTileLatency = true // as loadConfig sets it
	e := newEngine(cfg, filepath.Join(dir, "config.json"))
	if name, listed, err := e.saveProductionAs(filepath.Join(strings.ToUpper(e.productionDir()), "Abend.json")); err != nil || !listed || name != "Abend" || e.cfg.Production != "Abend" {
		t.Fatal("save as in the own folder:", name, listed, err, e.cfg.Production)
	}
	if st := e.productionStateLocked(); st.Changed {
		t.Error("changed right after saving")
	}
	e.cfg.DefaultPort = 9123
	if name, listed, err := e.saveProductionAs(filepath.Join(stick, "Gala")); err != nil || listed || name != "Gala" || e.cfg.Production != "Abend" {
		t.Fatal("save as on a stick:", name, listed, err, e.cfg.Production)
	}
	if st := e.productionStateLocked(); len(st.List) != 1 || !st.Changed {
		t.Fatalf("a file on the stick changed the list: %+v", st)
	}
	never := func(string) bool { t.Error("asked without need"); return false }
	if name, err := e.importProduction(filepath.Join(stick, "Gala.json"), never); err != nil || name != "Gala" || e.cfg.Production != "Abend" {
		t.Fatal("import:", name, err)
	}
	if st := e.productionStateLocked(); len(st.List) != 2 {
		t.Fatalf("not in the list: %+v", st)
	}
	stored := filepath.Join(e.productionDir(), "Gala.json")
	os.WriteFile(stored, []byte("own"), 0o600)
	if name, err := e.importProduction(filepath.Join(stick, "Gala.json"), func(string) bool { return false }); err != nil || name != "" {
		t.Fatal("not replaced:", name, err)
	}
	if b, _ := os.ReadFile(stored); string(b) != "own" {
		t.Fatal("replaced without permission")
	}
	if _, err := e.importProduction(filepath.Join(stick, "Gala.json"), func(string) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if p, err := readProduction(stored); err != nil || p.DefaultPort != 9123 {
		t.Fatal("replaced:", p.DefaultPort, err)
	}
	other := filepath.Join(stick, "other.json")
	for _, content := range []string{`{}`, `{"receivers":[],"tiles":[]}`, `[1]`, `no json`} {
		os.WriteFile(other, []byte(content), 0o600)
		if _, err := e.importProduction(other, never); err == nil {
			t.Errorf("imported: %s", content)
		}
	}
	if _, err := e.importProduction(stored, never); err == nil {
		t.Error("imported a file of the list onto itself")
	}

	mux := http.NewServeMux()
	productionDialogs(mux, e, func(save bool, title, start string) (string, error) {
		if save && start != "Abend.json" {
			t.Error("save as starts at", start)
		}
		return "", nil
	}, never)
	for _, p := range []string{"/api/import-production", "/api/save-production-as"} {
		r := httptest.NewRequest("POST", p, strings.NewReader("{}"))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		if mux.ServeHTTP(w, r); w.Code != 200 || !strings.Contains(w.Body.String(), `"path":""`) {
			t.Error("cancelled:", p, w.Code, w.Body)
		}
	}
}
