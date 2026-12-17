package office

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kritnambutt/agent-office/internal/custom"
)

// A plugin's theme paints the floors, and turning it off in Settings takes its colours away.
func TestPluginTheme(t *testing.T) {
	o, srv := building(t)
	dir := filepath.Join(custom.Dir(o.cfg.DataDir), "plugins", "night-shift")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(`{"name":"night-shift","description":"Dark office","theme":{"wall":"#203040"}}`), 0o600)

	ada := enter(t, srv, "name=ada&floor=alpha")
	ada.next("welcome")
	ada.send(`{"t":"custom.get"}`)
	state := ada.next("custom")["state"].(map[string]any)
	plugins := state["machine"].(map[string]any)["plugins"].([]any)
	if len(plugins) != 1 || plugins[0].(map[string]any)["enabled"] != true {
		t.Fatalf("plugins: %v", plugins)
	}
	if floors := ada.next("floors")["floors"].([]any); toJSON(floors[0].(map[string]any)["colours"]) != `{"wall":"#203040"}` {
		t.Fatalf("colours: %v", floors)
	}

	ada.send(`{"t":"custom.plugin","scope":"machine","name":"night-shift","on":false}`)
	if state := ada.next("custom")["state"].(map[string]any); state["machine"].(map[string]any)["plugins"].([]any)[0].(map[string]any)["enabled"] != false {
		t.Fatalf("still on: %v", state)
	}
	if floors := ada.next("floors")["floors"].([]any); floors[0].(map[string]any)["colours"] != nil {
		t.Fatalf("colours stayed: %v", floors)
	}
	if b, _ := os.ReadFile(filepath.Join(custom.Dir(o.cfg.DataDir), "plugins.json")); !strings.Contains(string(b), `"night-shift": false`) {
		t.Fatalf("plugins.json: %s", b)
	}
}

// Import shows the machine's agent setup first, and writes it as a plugin only on confirm.
func TestImportSetup(t *testing.T) {
	home, _ := filepath.Abs(filepath.Join("..", "custom", "testdata", "import-home"))
	was := setupHome
	setupHome = func() (string, error) { return home, nil }
	t.Cleanup(func() { setupHome = was })
	o, srv := building(t)

	ada := enter(t, srv, "name=ada&floor=alpha")
	ada.next("welcome")
	ada.send(`{"t":"custom.import.preview","scope":"machine"}`)
	preview := ada.next("custom.import.preview")["preview"].(map[string]any)
	if preview["name"] != "imported" || len(preview["sources"].([]any)) != 4 || strings.Contains(toJSON(preview), "secret-value") {
		t.Fatalf("preview: %s", toJSON(preview))
	}
	if _, err := os.Stat(filepath.Join(custom.Dir(o.cfg.DataDir), "plugins")); !os.IsNotExist(err) {
		t.Fatal("the preview wrote something")
	}

	ada.send(`{"t":"custom.import","scope":"machine","name":"mine"}`)
	plugins := ada.next("custom")["state"].(map[string]any)["machine"].(map[string]any)["plugins"].([]any)
	if len(plugins) != 1 || plugins[0].(map[string]any)["name"] != "mine" || plugins[0].(map[string]any)["enabled"] != true {
		t.Fatalf("plugins: %v", plugins)
	}
}
