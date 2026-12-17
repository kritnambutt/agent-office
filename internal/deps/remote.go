package deps

// The marketplace's catalog comes with the app, and a newer one comes from the hive-deck-catalog
// repository, so presets, skills and MCP servers can be added without a new release of the app.
// The office fetches it in the background when the Marketplace is open (at most once an hour),
// checks it like the built-in one, keeps it in <office data>/catalog.json for the next start, and
// uses it straight away. A catalog older than the app's own is ignored. Tools that take code to
// install (Blender, Node, uv…) are still needs in the app: a preset that names one this app doesn't
// have leaves it out.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// DefaultCatalogURL is the catalog repository's catalog.json, on its main branch.
const DefaultCatalogURL = "https://raw.githubusercontent.com/kritnambutt/hive-deck-catalog/main/catalog.json"

// CatalogEnv overrides where the catalog comes from: another URL, or "off" for the built-in one only.
const CatalogEnv = "AGENT_OFFICE_CATALOG"

const (
	refreshEvery = time.Hour
	catalogMax   = 1 << 20
)

// UseCatalog makes c the marketplace's catalog, with the needs its skills and servers are.
func (m *Manager) UseCatalog(c Catalog) {
	needs := append(append(All(), presetNeeds()...), c.needs()...)
	m.cat.Lock()
	m.Needs, m.Catalog = needs, &c
	m.cat.Unlock()
}

func (m *Manager) catalogFile() string {
	if m.Env == nil || m.Env.DataDir == "" {
		return ""
	}
	return filepath.Join(m.Env.DataDir, "catalog.json")
}

// cached is the catalog fetched last time, when it's whole and no older than the built-in one.
func (m *Manager) cached() Catalog {
	in := builtin()
	if f := m.catalogFile(); f != "" {
		if b, err := os.ReadFile(f); err == nil {
			if c, err := ParseCatalog(b); err == nil && c.Version >= in.Version {
				return c
			}
		}
	}
	return in
}

// CatalogSource is where the office takes its catalog from: $AGENT_OFFICE_CATALOG, else the repository.
func CatalogSource(getenv func(string) string) string {
	if u := getenv(CatalogEnv); u != "" {
		return u
	}
	return DefaultCatalogURL
}

func (m *Manager) catalogURL() string {
	if m.CatalogURL == "" {
		return "off"
	}
	return m.CatalogURL
}

// refreshSoon fetches the catalog in the background when it hasn't been tried for an hour.
func (m *Manager) refreshSoon() {
	if m.catalogURL() == "off" {
		return
	}
	m.cat.Lock()
	due := time.Since(m.fetched) > refreshEvery
	if due {
		m.fetched = time.Now()
	}
	m.cat.Unlock()
	if due {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_ = m.RefreshCatalog(ctx)
		}()
	}
}

// RefreshCatalog fetches the catalog now and uses it when it's whole and newer than or the same as
// the one in use; a catalog that can't be had leaves the one in use as it is.
func (m *Manager) RefreshCatalog(ctx context.Context) error {
	url := m.catalogURL()
	if url == "off" {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("catalog: %s answered %s", url, res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, catalogMax+1))
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	if len(b) > catalogMax {
		return fmt.Errorf("catalog: %s is over a megabyte", url)
	}
	c, err := ParseCatalog(b)
	if err != nil {
		return err
	}
	m.cat.RLock()
	now := m.Catalog
	m.cat.RUnlock()
	if now != nil && c.Version < now.Version {
		return fmt.Errorf("catalog: version %d is older than the %d in use", c.Version, now.Version)
	}
	if f := m.catalogFile(); f != "" {
		_ = os.MkdirAll(filepath.Dir(f), 0o755)
		tmp := f + ".tmp"
		if os.WriteFile(tmp, b, 0o644) == nil {
			_ = os.Rename(tmp, f)
		}
	}
	m.UseCatalog(c)
	return nil
}
