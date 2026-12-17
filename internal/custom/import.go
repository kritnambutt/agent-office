package custom

// Importing a person's own agent setup (plan PR 31): the rules, skills, MCP servers and hooks they
// already gave Claude Code, Codex, Cursor and Gemini CLI on this machine, read from their home and
// laid out as one plugin, so every worker the office hires gets them, whichever CLI it runs. Nothing
// is written until the person has seen what was found and named the plugin; their own files are only
// read.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing/fstest"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/kritnambutt/hive-deck/internal/protocol"
	"github.com/kritnambutt/hive-deck/internal/providers"
)

// Setup is what an import found, ready to write as a plugin.
type Setup struct {
	Sources []protocol.CustomImportSource
	Rules   string
	Skills  map[string]Skill
	MCP     map[string]providers.MCPServer
	Hooks   map[string][]json.RawMessage
	// Skipped says what was found but left out, and why.
	Skipped []string
	home    string
}

// Empty says whether the import found nothing to bring in.
func (s Setup) Empty() bool {
	return s.Rules == "" && len(s.Skills) == 0 && len(s.MCP) == 0 && len(s.Hooks) == 0
}

// previewRules is how much of the rules a preview shows.
const previewRules = 4000

// ReadSetup reads the setup of each CLI in home, in this order: Claude Code, Codex, Cursor, Gemini
// CLI. A skill or MCP server of a name already taken is left out (the first one wins). getenv gives
// CODEX_HOME, when Codex keeps its setup somewhere else.
func ReadSetup(home string, getenv func(string) string) Setup {
	s := Setup{Skills: map[string]Skill{}, MCP: map[string]providers.MCPServer{}, Hooks: map[string][]json.RawMessage{}, home: home}
	codex := filepath.Join(home, ".codex")
	if getenv != nil && getenv("CODEX_HOME") != "" {
		codex = getenv("CODEX_HOME")
	}
	var rules []string
	seen := map[string]bool{}
	for _, cli := range []struct {
		name, rules, skills string
		mcp                 func(*Setup, *protocol.CustomImportSource)
	}{
		{"Claude Code", filepath.Join(home, ".claude", "CLAUDE.md"), filepath.Join(home, ".claude", "skills"), func(s *Setup, src *protocol.CustomImportSource) {
			s.mcpJSON(src, filepath.Join(home, ".claude.json"))
			s.claudeHooks(src, filepath.Join(home, ".claude", "settings.json"))
		}},
		{"Codex", filepath.Join(codex, "AGENTS.md"), filepath.Join(codex, "skills"), func(s *Setup, src *protocol.CustomImportSource) {
			s.codexMCP(src, filepath.Join(codex, "config.toml"))
		}},
		{"Cursor", "", "", func(s *Setup, src *protocol.CustomImportSource) {
			s.mcpJSON(src, filepath.Join(home, ".cursor", "mcp.json"))
		}},
		{"Gemini CLI", filepath.Join(home, ".gemini", "GEMINI.md"), "", func(s *Setup, src *protocol.CustomImportSource) {
			s.mcpJSON(src, filepath.Join(home, ".gemini", "settings.json"))
		}},
	} {
		src := protocol.CustomImportSource{Cli: cli.name, Files: []string{}, Skills: []string{}, Mcp: []protocol.CustomImportServer{}, Hooks: []protocol.CustomImportHook{}}
		if cli.rules != "" {
			if b, err := readSmall(os.DirFS(filepath.Dir(cli.rules)), filepath.Base(cli.rules)); err == nil {
				text := strings.TrimSpace(string(b))
				switch {
				case text == "":
				case seen[text]:
					s.Skipped = append(s.Skipped, tilde(home, cli.rules)+": the same rules as one read before it")
				default:
					seen[text] = true
					src.Files = append(src.Files, tilde(home, cli.rules))
					rules = append(rules, "## From "+cli.name+" ("+tilde(home, cli.rules)+")\n\n"+text)
				}
			}
		}
		if cli.skills != "" {
			found := map[string]Skill{}
			readSkills(os.DirFS(cli.skills), tilde(home, cli.skills), found, func(p string) { s.Skipped = append(s.Skipped, p) })
			for _, name := range sortedKeys(found) {
				if _, taken := s.Skills[name]; taken {
					s.Skipped = append(s.Skipped, "the skill "+name+" in "+tilde(home, cli.skills)+": one of that name was read before it")
					continue
				}
				s.Skills[name] = found[name]
				src.Skills = append(src.Skills, name)
			}
			if len(src.Skills) > 0 {
				src.Files = append(src.Files, tilde(home, cli.skills))
			}
		}
		cli.mcp(&s, &src)
		if len(src.Files) > 0 {
			s.Sources = append(s.Sources, src)
		}
	}
	s.Rules = strings.Join(rules, "\n\n")
	return s
}

// Preview is what a person sees before the import writes anything. MCP servers show what they run,
// never their env values, which often hold keys.
func (s Setup) Preview(name string) protocol.CustomImportPreview {
	rules := s.Rules
	if len(rules) > previewRules {
		rules = strings.ToValidUTF8(rules[:previewRules], "") + "…"
	}
	return protocol.CustomImportPreview{Name: name, Sources: append([]protocol.CustomImportSource{}, s.Sources...), Rules: rules, Skipped: append([]string{}, s.Skipped...)}
}

// SuggestName is a free plugin name in top: "imported", then "imported-2" and on.
func SuggestName(top string) string {
	for i := 1; ; i++ {
		name := "imported"
		if i > 1 {
			name = fmt.Sprintf("imported-%d", i)
		}
		if _, err := os.Stat(filepath.Join(top, "plugins", name)); errors.Is(err, os.ErrNotExist) {
			return name
		}
	}
}

// Write lays the setup out as top/plugins/<name>/, which mustn't be there yet. The plugin is on.
func (s Setup) Write(top, name string, now time.Time) error {
	if !skillName.MatchString(name) {
		return errors.New("Name the plugin in lower case letters, digits and dashes")
	}
	if s.Empty() {
		return errors.New("Nothing to import: no rules, skills, MCP servers or hooks were found")
	}
	dir := filepath.Join(top, "plugins", name)
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("A plugin named %s is already there: pick another name", name)
	}
	// Written beside it first, then moved in, so a half-written plugin is never loaded.
	tmp := dir + ".importing"
	_ = os.RemoveAll(tmp)
	if err := s.writeTo(tmp, name, now); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	if err := os.Rename(tmp, dir); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	return nil
}

func (s Setup) writeTo(dir, name string, now time.Time) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	clis := make([]string, len(s.Sources))
	for i, src := range s.Sources {
		clis[i] = src.Cli
	}
	manifest := map[string]string{"name": name, "description": "Imported from " + strings.Join(clis, ", ") + " on " + now.Format("2 Jan 2006"), "version": "1"}
	put := func(file string, v any) error {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetIndent("", "  ")
		if err := enc.Encode(v); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, file), b.Bytes(), 0o600)
	}
	if err := put("plugin.json", manifest); err != nil {
		return err
	}
	if s.Rules != "" {
		if err := os.WriteFile(filepath.Join(dir, "rules.md"), []byte(s.Rules+"\n"), 0o600); err != nil {
			return err
		}
	}
	if len(s.MCP) > 0 {
		if err := put("mcp.json", map[string]any{"mcpServers": s.MCP}); err != nil {
			return err
		}
	}
	if len(s.Hooks) > 0 {
		if err := put("hooks.json", map[string]any{"hooks": s.Hooks}); err != nil {
			return err
		}
	}
	for _, skill := range s.Skills {
		if err := writeSkill(filepath.Join(dir, "skills", skill.Name), skill); err != nil {
			return err
		}
	}
	return nil
}

// serverName makes an MCP server's name one the office takes: lower case, dashes for the rest.
var notName = regexp.MustCompile(`[^a-z0-9-]+`)

func serverName(name string) string {
	n := strings.Trim(notName.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(n) > 64 {
		n = n[:64]
	}
	return n
}

// addServer adds one MCP server found in file, or says why it's left out.
func (s *Setup) addServer(src *protocol.CustomImportSource, file, name string, srv providers.MCPServer) {
	n := serverName(name)
	switch {
	case !skillName.MatchString(n) || n == providers.MCPName || n == providers.CodeMCPName || n == providers.BoardMCPName || n == providers.HandsMCPName || n == providers.WebMCPName:
		s.Skipped = append(s.Skipped, "the MCP server "+name+" in "+file+": the office has one of that name")
		return
	case (srv.Command == "") == (srv.URL == ""):
		s.Skipped = append(s.Skipped, "the MCP server "+name+" in "+file+": it needs either a command or a url")
		return
	}
	if _, taken := s.MCP[n]; taken {
		s.Skipped = append(s.Skipped, "the MCP server "+name+" in "+file+": one of that name was read before it")
		return
	}
	s.MCP[n] = srv
	run := srv.URL
	if srv.Command != "" {
		run = strings.Join(append([]string{srv.Command}, srv.Args...), " ")
	}
	env := sortedKeys(srv.Env)
	if env == nil {
		env = []string{}
	}
	src.Mcp = append(src.Mcp, protocol.CustomImportServer{Name: n, Run: run, Env: env})
	if !slices.Contains(src.Files, file) {
		src.Files = append(src.Files, file)
	}
}

// mcpJSON reads {"mcpServers": {…}} as Claude Code (~/.claude.json), Cursor and Gemini CLI keep
// it. Gemini's "httpUrl" is a url too.
func (s *Setup) mcpJSON(src *protocol.CustomImportSource, path string) {
	// ~/.claude.json grows past 1 MB with Claude Code's history, so these get more room.
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 32<<20 {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var file struct {
		MCPServers map[string]struct {
			providers.MCPServer
			HTTPURL string `json:"httpUrl"`
		} `json:"mcpServers"`
	}
	where := s.tildeOf(path)
	if err := json.Unmarshal(b, &file); err != nil {
		s.Skipped = append(s.Skipped, where+": not JSON the import can read")
		return
	}
	for _, name := range sortedKeys(file.MCPServers) {
		srv := file.MCPServers[name]
		if srv.URL == "" && srv.HTTPURL != "" {
			srv.URL, srv.Type = srv.HTTPURL, "http"
		}
		s.addServer(src, where, name, srv.MCPServer)
	}
}

// codexMCP reads Codex's [mcp_servers.<name>] tables.
func (s *Setup) codexMCP(src *protocol.CustomImportSource, path string) {
	b, err := readSmall(os.DirFS(filepath.Dir(path)), filepath.Base(path))
	if err != nil {
		return
	}
	var file struct {
		MCPServers map[string]struct {
			Command string            `toml:"command"`
			Args    []string          `toml:"args"`
			Env     map[string]string `toml:"env"`
			URL     string            `toml:"url"`
		} `toml:"mcp_servers"`
	}
	where := s.tildeOf(path)
	if _, err := toml.Decode(string(b), &file); err != nil {
		s.Skipped = append(s.Skipped, where+": not TOML the import can read")
		return
	}
	for _, name := range sortedKeys(file.MCPServers) {
		c := file.MCPServers[name]
		s.addServer(src, where, name, providers.MCPServer{Command: c.Command, Args: c.Args, Env: c.Env, URL: c.URL})
	}
}

// claudeHooks reads the hooks in Claude Code's settings.json.
func (s *Setup) claudeHooks(src *protocol.CustomImportSource, path string) {
	dir := filepath.Dir(path)
	found := map[string][]json.RawMessage{}
	b, err := readSmall(os.DirFS(dir), filepath.Base(path))
	if err != nil {
		return
	}
	where := s.tildeOf(path)
	var file struct {
		Hooks map[string][]json.RawMessage `json:"hooks"`
	}
	if json.Unmarshal(b, &file) != nil {
		s.Skipped = append(s.Skipped, where+": not JSON the import can read")
		return
	}
	// The same checks as a plugin's hooks.json, through a copy of it.
	raw, _ := json.Marshal(map[string]any{"hooks": file.Hooks})
	readHooks(fstest.MapFS{"hooks.json": {Data: raw}}, where, found, func(p string) { s.Skipped = append(s.Skipped, p) })
	for _, event := range sortedKeys(found) {
		for _, g := range found[event] {
			var group struct {
				Hooks []struct {
					Command string `json:"command"`
				} `json:"hooks"`
			}
			_ = json.Unmarshal(g, &group)
			for _, h := range group.Hooks {
				src.Hooks = append(src.Hooks, protocol.CustomImportHook{Event: event, Command: h.Command})
			}
		}
		s.Hooks[event] = append(s.Hooks[event], found[event]...)
	}
	if len(found) > 0 && !slices.Contains(src.Files, where) {
		src.Files = append(src.Files, where)
	}
}

// tilde shortens a path in home to ~/….
func tilde(home, path string) string {
	if rel, err := filepath.Rel(home, path); err == nil && !strings.HasPrefix(rel, "..") {
		return "~/" + filepath.ToSlash(rel)
	}
	return path
}

func (s *Setup) tildeOf(path string) string { return tilde(s.home, path) }

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
