package deps

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestANewerCatalogComesFromTheRepositoryAndStays(t *testing.T) {
	in := builtin()
	newer := strings.Replace(string(builtinCatalog), `"skills": [`, `"skills": [
    {"id": "skills-extra", "title": "Extra skills", "why": "More.", "plugin": "extra", "repo": "https://github.com/someone/skills", "paths": ["skills/extra"]},`, 1)
	newer = strings.Replace(newer, `"version": 1`, `"version": 2`, 1)
	body := newer
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
	defer srv.Close()

	data := t.TempDir()
	m := New(&Env{DataDir: data})
	m.CatalogURL = srv.URL
	if err := m.RefreshCatalog(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.need("skills-extra"); !ok || m.Catalog.Version != 2 {
		t.Fatal("the newer catalog isn't in use")
	}
	if b, err := os.ReadFile(filepath.Join(data, "catalog.json")); err != nil || string(b) != newer {
		t.Fatal("the newer catalog wasn't kept")
	}
	if again := New(&Env{DataDir: data}); again.Catalog.Version != 2 {
		t.Error("the next start doesn't use the kept catalog")
	}

	// An older one, or one that doesn't check out, leaves the one in use.
	body = strings.Replace(string(builtinCatalog), `"version": 1`, `"version": 0`, 1)
	if err := m.RefreshCatalog(context.Background()); err == nil || m.Catalog.Version != 2 {
		t.Error("took an older catalog")
	}
	body = strings.Replace(newer, `"https://github.com/someone/skills"`, `"https://example.com/skills"`, 1)
	if err := m.RefreshCatalog(context.Background()); err == nil {
		t.Error("took a catalog with skills from outside GitHub")
	}
	if _, ok := m.need("skills-extra"); !ok {
		t.Error("a bad catalog replaced a good one")
	}

	// A kept catalog older than the app's own is left alone.
	if err := os.WriteFile(filepath.Join(data, "catalog.json"), []byte(strings.Replace(string(builtinCatalog), `"version": 1`, `"version": 0`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if New(&Env{DataDir: data}).Catalog.Version != in.Version {
		t.Error("an old kept catalog beat the app's own")
	}
}

func TestTheCatalogComesFromTheRepositoryUnlessSaidOtherwise(t *testing.T) {
	none := func(string) string { return "" }
	if CatalogSource(none) != DefaultCatalogURL {
		t.Error("no default")
	}
	if CatalogSource(func(string) string { return "off" }) != "off" {
		t.Error("can't turn it off")
	}
	if (&Manager{}).catalogURL() != "off" {
		t.Error("a Manager made in code fetches")
	}
}
