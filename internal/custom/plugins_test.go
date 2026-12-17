package custom

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Plugins come before their folder, each on until turned off; their hooks reach Claude Code's plugin.
func TestPlugins(t *testing.T) {
	machine, floor := t.TempDir(), t.TempDir()
	write(t, filepath.Join(machine, "plugins", "night-shift", "plugin.json"), `{"name":"night-shift","description":"Dark office, careful rules","version":"1.0.0","theme":{"wall":"#203040","floor":"#101820"}}`)
	write(t, filepath.Join(machine, "plugins", "night-shift", "rules.md"), "Never push on Friday.")
	write(t, filepath.Join(machine, "plugins", "night-shift", "skills", "release", "SKILL.md"), skill("release", "Cut a release"))
	write(t, filepath.Join(machine, "plugins", "night-shift", "hooks.json"), `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo plugin"}]}]}}`)
	write(t, filepath.Join(machine, "rules.md"), "Answer in Thai.")
	write(t, filepath.Join(machine, "hooks.json"), `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo machine"}]}],"bad event":[],"Stop":[{"hooks":[]}]}}`)
	write(t, filepath.Join(floor, "plugins", "bright", "plugin.json"), `{"theme":{"accent":"#ffcc00","floor":"#eeeeee"}}`)
	write(t, filepath.Join(floor, "plugins", "broken", "plugin.json"), `{"name":"other"}`)
	write(t, filepath.Join(floor, "plugins", "colourless", "plugin.json"), `{"theme":{"wall":"red"}}`)
	write(t, filepath.Join(floor, "plugins", "empty", "README"), "no manifest")

	set := Load(machine, floor)
	if set.Rules != "Never push on Friday.\n\nAnswer in Thai." || !strings.Contains(names(set), "release=Cut a release") {
		t.Fatalf("rules %q skills %s", set.Rules, names(set))
	}
	if b, _ := json.Marshal(set.Hooks); string(b) != `{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo plugin"}]},{"matcher":"Bash","hooks":[{"type":"command","command":"echo machine"}]}]}` {
		t.Fatalf("hooks: %s", b)
	}
	c, err := set.Build(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(c.PluginDir, "hooks", "hooks.json")); err != nil || !strings.Contains(string(b), "echo machine") {
		t.Fatalf("plugin hooks: %s %v", b, err)
	}

	ps := Plugins(floor)
	got := map[string]string{}
	for _, p := range ps {
		got[p.Name] = p.Problem
	}
	if len(ps) != 4 || got["bright"] != "" || !strings.Contains(got["broken"], "names it other") || !strings.Contains(got["colourless"], "isn't a colour") || got["empty"] != "no plugin.json" {
		t.Fatalf("plugins: %+v", ps)
	}
	if mp := Plugins(machine); len(mp) != 1 || strings.Join(mp[0].Has, ",") != "rules,skills,hooks,theme" || !mp[0].Enabled || mp[0].Version != "1.0.0" {
		t.Fatalf("machine plugins: %+v", mp)
	}
	if th := ThemeOf(machine, floor); th == nil || *th != (Theme{Wall: "#203040", Floor: "#eeeeee", Accent: "#ffcc00"}) {
		t.Fatalf("theme: %+v", th)
	}

	// Turned off, it adds nothing, and its colours go.
	if err := SetPlugin(machine, "night-shift", false); err != nil {
		t.Fatal(err)
	}
	if set := Load(machine); set.Rules != "Answer in Thai." || strings.Contains(names(set), "release") || len(set.Hooks["PreToolUse"]) != 1 {
		t.Fatalf("off: %q %s %v", set.Rules, names(set), set.Hooks)
	}
	if th := ThemeOf(machine); th != nil {
		t.Fatalf("theme off: %+v", th)
	}
	if err := SetPlugin(machine, "night-shift", true); err != nil || !Plugins(machine)[0].Enabled {
		t.Fatalf("on again: %v", err)
	}
	if SetPlugin(machine, "nope", true) == nil || SetPlugin(machine, "../x", true) == nil {
		t.Fatal("turned on a plugin that isn't there")
	}
}
