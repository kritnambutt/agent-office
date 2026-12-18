package deps

// The catalog is the marketplace's list: topic presets, and the agent skills and MCP servers they
// (or the person, one at a time) install. It's data, catalog.json, so a newer list can come from
// somewhere other than the app later; the tools underneath (Blender, Node, uv) are needs in code,
// since installing them is code.

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

//go:embed catalog.json
var builtinCatalog []byte

// Catalog is catalog.json.
type Catalog struct {
	Version int             `json:"version"`
	Presets []Preset        `json:"presets"`
	Skills  []CatalogSkill  `json:"skills"`
	Servers []CatalogServer `json:"servers"`
}

// Preset is a topic's bundle: needs, each ticked or not to start with.
type Preset struct {
	ID    string       `json:"id"`
	Title string       `json:"title"`
	Why   string       `json:"why"`
	Items []PresetItem `json:"items"`
}

// PresetItem is one need in a preset; Off ones start unticked.
type PresetItem struct {
	Need string `json:"need"`
	Off  bool   `json:"off,omitempty"`
}

// CatalogSkill is agent skills taken from a folder or more of a GitHub repository.
type CatalogSkill struct {
	ID     string   `json:"id"`
	Title  string   `json:"title"`
	Why    string   `json:"why"`
	Size   string   `json:"size,omitempty"`
	Plugin string   `json:"plugin"`
	Repo   string   `json:"repo"`
	Paths  []string `json:"paths"`
	After  []string `json:"after,omitempty"`
}

// CatalogServer is an MCP server that runs on this computer.
type CatalogServer struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Title string `json:"title"`
	Why   string `json:"why"`
	// Size says what it takes or costs, such as "uses paid credits", beside its name.
	Size    string            `json:"size,omitempty"`
	Plugin  string            `json:"plugin"`
	After   []string          `json:"after,omitempty"`
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	URL     string            `json:"url,omitempty"`
}

var (
	catalogID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	ghRepo    = regexp.MustCompile(`^https://github\.com/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	repoPath  = regexp.MustCompile(`^[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)*$`)
)

// ParseCatalog reads a catalog and checks it: names that can be folders, skills only from GitHub,
// no path that climbs out.
func ParseCatalog(b []byte) (Catalog, error) {
	var c Catalog
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("catalog: %w", err)
	}
	seen := map[string]bool{}
	id := func(kind, s string) error {
		if !catalogID.MatchString(s) {
			return fmt.Errorf("catalog: %s %q isn't a name like video-editing", kind, s)
		}
		if seen[kind+s] {
			return fmt.Errorf("catalog: two %ss are called %s", kind, s)
		}
		seen[kind+s] = true
		return nil
	}
	for _, p := range c.Presets {
		if err := id("preset", p.ID); err != nil {
			return c, err
		}
	}
	for _, s := range c.Skills {
		if err := id("need", s.ID); err != nil {
			return c, err
		}
		if !catalogID.MatchString(s.Plugin) {
			return c, fmt.Errorf("catalog: %s's plugin %q isn't a name", s.ID, s.Plugin)
		}
		if !ghRepo.MatchString(s.Repo) {
			return c, fmt.Errorf("catalog: %s's repo has to be https://github.com/<owner>/<repo>", s.ID)
		}
		if len(s.Paths) == 0 {
			return c, fmt.Errorf("catalog: %s takes no skills", s.ID)
		}
		for _, p := range s.Paths {
			if !repoPath.MatchString(p) || slices.Contains(strings.Split(p, "/"), "..") || !catalogID.MatchString(lastPart(p)) {
				return c, fmt.Errorf("catalog: %s's path %q isn't a skill folder", s.ID, p)
			}
		}
	}
	for _, s := range c.Servers {
		if err := id("need", s.ID); err != nil {
			return c, err
		}
		if !catalogID.MatchString(s.Plugin) || !catalogID.MatchString(s.Name) {
			return c, fmt.Errorf("catalog: %s needs a plugin and a name", s.ID)
		}
		if (s.Command == "") == (s.URL == "") {
			return c, fmt.Errorf("catalog: %s needs a command or a url, not both", s.ID)
		}
		if s.URL != "" && !strings.HasPrefix(s.URL, "https://") {
			return c, fmt.Errorf("catalog: %s's url has to be https", s.ID)
		}
	}
	return c, nil
}

func lastPart(p string) string { return p[strings.LastIndex(p, "/")+1:] }

// builtin is the catalog that comes with the app.
func builtin() Catalog {
	c, err := ParseCatalog(builtinCatalog)
	if err != nil {
		panic(err) // a test reads it, so this is a build mistake
	}
	return c
}

// needs are the catalog's skills and servers, as needs.
func (c Catalog) needs() []Need {
	var out []Need
	for _, s := range c.Skills {
		out = append(out, Need{
			ID: s.ID, Title: s.Title, Feature: "Skills", Why: s.Why, Size: s.Size, Kind: KindSkill, Pack: s.Plugin, After: s.After,
			Check: checkSkills(s.Plugin, s.Paths), Install: installSkills(s.Plugin, s.Repo, s.Paths), Remove: removeSkills(s.Plugin, s.Paths),
		})
	}
	for _, s := range c.Servers {
		out = append(out, Need{
			ID: s.ID, Title: s.Title, Feature: "MCP servers", Why: s.Why, Size: s.Size, Kind: KindMCP, Pack: s.Plugin, After: s.After,
			Check: checkServer(s.Plugin, s.Name), Install: installServer(s.Plugin, s.Name, s.spec), Remove: removeServer(s.Plugin, s.Name),
		})
	}
	return out
}

// spec is the server as mcp.json takes it. A bare command is found by its full path now, since a
// worker may not have ~/.local/bin or Homebrew on its PATH.
func (s CatalogServer) spec(e *Env) (map[string]any, error) {
	if s.URL != "" {
		return map[string]any{"type": "http", "url": s.URL}, nil
	}
	cmd := s.Command
	if !strings.Contains(cmd, "/") {
		if cmd = e.Look(s.Command); cmd == "" {
			return nil, fmt.Errorf("%s isn't installed, and the server runs with it", s.Command)
		}
	}
	out := map[string]any{"command": cmd}
	if len(s.Args) > 0 {
		out["args"] = s.Args
	}
	if len(s.Env) > 0 {
		out["env"] = s.Env
	}
	return out, nil
}
