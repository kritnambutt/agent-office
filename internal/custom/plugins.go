package custom

// A plugin is a folder under a customization folder's plugins/: a plugin.json naming it, and any of
// rules.md, rules/, skills/, mcp.json and hooks.json, as the folder itself takes them, plus a theme
// for the office. Each is on until it's turned off, which plugins.json beside it keeps.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// Theme is how a plugin colours the office: CSS colours, each optional.
type Theme struct {
	Wall   string `json:"wall,omitempty"`
	Floor  string `json:"floor,omitempty"`
	Accent string `json:"accent,omitempty"`
}

// Plugin is one plugin.json, with whether it's on.
type Plugin struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Version     string `json:"version,omitempty"`
	Theme       *Theme `json:"theme,omitempty"`
	Enabled     bool   `json:"enabled"`
	// Has is what's in it: rules, skills, mcp, hooks, theme.
	Has []string `json:"has"`
	// Problem is why it can't be used, when it can't.
	Problem string `json:"problem,omitempty"`
}

var colour = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Plugins reads every plugin in a customization folder, in name order.
func Plugins(top string) []Plugin {
	entries, _ := os.ReadDir(filepath.Join(top, "plugins"))
	off := pluginsOff(top)
	var out []Plugin
	for _, e := range entries {
		if !e.IsDir() || !skillName.MatchString(e.Name()) {
			continue
		}
		p := readPlugin(filepath.Join(top, "plugins", e.Name()))
		p.Enabled = p.Problem == "" && !off[e.Name()]
		out = append(out, p)
	}
	return out
}

func readPlugin(dir string) Plugin {
	p := Plugin{Name: filepath.Base(dir), Has: []string{}}
	b, err := readSmall(os.DirFS(dir), "plugin.json")
	if err != nil {
		p.Problem = "no plugin.json"
		return p
	}
	var manifest Plugin
	if err := json.Unmarshal(b, &manifest); err != nil {
		p.Problem = "plugin.json: " + err.Error()
		return p
	}
	if manifest.Name != "" && manifest.Name != p.Name {
		p.Problem = "plugin.json names it " + manifest.Name + ", but its folder is " + p.Name
		return p
	}
	p.Description, p.Version = strings.TrimSpace(manifest.Description), strings.TrimSpace(manifest.Version)
	if t := manifest.Theme; t != nil {
		for _, c := range []string{t.Wall, t.Floor, t.Accent} {
			if c != "" && !colour.MatchString(c) {
				p.Problem = "theme: " + c + " isn't a colour like #3a5f7d"
				return p
			}
		}
		p.Theme = t
	}
	for _, part := range []struct{ name, file string }{{"rules", "rules.md"}, {"rules", "rules"}, {"skills", "skills"}, {"mcp", "mcp.json"}, {"hooks", "hooks.json"}} {
		if _, err := os.Stat(filepath.Join(dir, part.file)); err == nil && !slices.Contains(p.Has, part.name) {
			p.Has = append(p.Has, part.name)
		}
	}
	if p.Theme != nil {
		p.Has = append(p.Has, "theme")
	}
	return p
}

func pluginsOff(top string) map[string]bool {
	off := map[string]bool{}
	b, err := readSmall(os.DirFS(top), "plugins.json")
	if err != nil {
		return off
	}
	var on map[string]bool
	if json.Unmarshal(b, &on) == nil {
		for name, enabled := range on {
			if !enabled {
				off[name] = true
			}
		}
	}
	return off
}

// enabledPlugins are the folders of a customization folder's plugins that are on, in name order.
func enabledPlugins(top string) []string {
	var out []string
	for _, p := range Plugins(top) {
		if p.Enabled {
			out = append(out, filepath.Join(top, "plugins", p.Name))
		}
	}
	return out
}

// SetPlugin turns a plugin on or off.
func SetPlugin(top, name string, on bool) error {
	if !skillName.MatchString(name) {
		return errors.New("no such plugin")
	}
	if _, err := os.Stat(filepath.Join(top, "plugins", name, "plugin.json")); err != nil {
		return errors.New("no such plugin")
	}
	off := pluginsOff(top)
	delete(off, name)
	if !on {
		off[name] = true
	}
	state := map[string]bool{}
	for n := range off {
		state[n] = false
	}
	b, _ := json.MarshalIndent(state, "", "  ")
	if err := os.MkdirAll(top, 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(top, ".plugins.json.tmp")
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(top, "plugins.json"))
}

// ThemeOf is the office's colours from the plugins that are on: each colour from the last one that
// sets it, the floor's after the machine's.
func ThemeOf(tops ...string) *Theme {
	var t Theme
	for _, top := range tops {
		if top == "" {
			continue
		}
		for _, p := range Plugins(top) {
			if !p.Enabled || p.Theme == nil {
				continue
			}
			if p.Theme.Wall != "" {
				t.Wall = p.Theme.Wall
			}
			if p.Theme.Floor != "" {
				t.Floor = p.Theme.Floor
			}
			if p.Theme.Accent != "" {
				t.Accent = p.Theme.Accent
			}
		}
	}
	if t == (Theme{}) {
		return nil
	}
	return &t
}

// PluginInfos are a folder's plugins as Settings shows them.
func PluginInfos(top string) []protocol.CustomPluginInfo {
	out := []protocol.CustomPluginInfo{}
	for _, p := range Plugins(top) {
		info := protocol.CustomPluginInfo{Name: p.Name, Enabled: p.Enabled, Has: p.Has, Description: opt(p.Description), Version: opt(p.Version), Problem: opt(p.Problem)}
		if p.Theme != nil {
			info.Theme = p.Theme.colours()
		}
		out = append(out, info)
	}
	return out
}

// Colours is ThemeOf as the floor's info carries it: nil when no plugin that's on colours the office.
func Colours(tops ...string) *protocol.FloorColours {
	if t := ThemeOf(tops...); t != nil {
		return t.colours()
	}
	return nil
}

func (t *Theme) colours() *protocol.FloorColours {
	return &protocol.FloorColours{Wall: opt(t.Wall), Floor: opt(t.Floor), Accent: opt(t.Accent)}
}

func opt(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
