// Package custom is how a person shapes the office's workers without touching the project: rules,
// skills and MCP servers, for the whole machine (<office data>/custom) and for one floor (<floor
// data>/custom), on top of the office's own skills (skills/, built in). Each worker gets them as its
// CLI takes them when it's hired (see providers.Custom): nothing is written into the person's
// files. A folder of customization holds:
//
//   - rules.md, and rules/*.md: instructions every worker gets, in file name order;
//   - skills/<name>/SKILL.md (with whatever files it uses): a skill, its frontmatter naming it and
//     saying when to use it;
//   - mcp.json: {"mcpServers": {<name>: {command, args, env} or {url}}}, as Claude Code writes it;
//   - hooks.json: {"hooks": {<event>: [...]}}, as Claude Code writes it (Claude Code runs them);
//   - plugins/<name>/: a plugin, any of the above with a plugin.json, on until turned off (plugins.go).
//
// The floor's come after the machine's: its rules follow, and its skill or server of the same name
// wins. The office's own skills come first and yield to either.
package custom

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/kritnambutt/hive-deck/internal/providers"
)

// Builtin are the office's own skills.
//
//go:embed skills
var Builtin embed.FS

// Dir is where a data dir keeps its customization.
func Dir(dataDir string) string { return filepath.Join(dataDir, "custom") }

// maxFile is the most of one file of a skill, or a rules file, the office takes.
const maxFile = 1 << 20

var skillName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// Skill is a skill, its files by path inside it.
type Skill struct {
	Name, Description string
	Files             map[string][]byte
}

// Set is the customization a worker gets.
type Set struct {
	Rules  string
	Skills []Skill
	MCP    map[string]providers.MCPServer
	// Hooks are Claude Code hooks, by event.
	Hooks map[string][]json.RawMessage `json:",omitempty"`
}

// Load reads the office's own skills, then each folder in turn (the machine's, then the floor's).
// A folder that isn't there adds nothing; what can't be read is left out and logged.
func Load(dirs ...string) Set {
	set := Set{MCP: map[string]providers.MCPServer{}, Hooks: map[string][]json.RawMessage{}}
	skills := map[string]Skill{}
	sub, _ := fs.Sub(Builtin, "skills")
	readSkills(sub, "built in", skills, logProblem)
	var rules []string
	for _, top := range dirs {
		if top == "" {
			continue
		}
		// Each folder's plugins that are on, then the folder itself.
		for _, dir := range append(enabledPlugins(top), top) {
			root := os.DirFS(dir)
			rules = append(rules, readRules(root)...)
			if skillsDir, err := fs.Sub(root, "skills"); err == nil {
				readSkills(skillsDir, dir, skills, logProblem)
			}
			readMCP(filepath.Join(dir, "mcp.json"), set.MCP, logProblem)
			readHooks(root, dir, set.Hooks, logProblem)
		}
	}
	if len(set.Hooks) == 0 {
		set.Hooks = nil
	}
	set.Rules = strings.Join(rules, "\n\n")
	names := make([]string, 0, len(skills))
	for name := range skills {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		set.Skills = append(set.Skills, skills[name])
	}
	return set
}

func readRules(root fs.FS) []string {
	var out []string
	add := func(name string) {
		if b, err := readSmall(root, name); err == nil {
			if text := strings.TrimSpace(string(b)); text != "" {
				out = append(out, text)
			}
		}
	}
	add("rules.md")
	if names, err := fs.Glob(root, "rules/*.md"); err == nil {
		slices.Sort(names)
		for _, name := range names {
			add(name)
		}
	}
	return out
}

func readSmall(root fs.FS, name string) ([]byte, error) {
	info, err := fs.Stat(root, name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxFile {
		return nil, fmt.Errorf("%s isn't a file of up to 1 MB", name)
	}
	return fs.ReadFile(root, name)
}

// logProblem logs what Load leaves out.
func logProblem(what string) { log.Printf("agent-office: %s", what) }

func readSkills(root fs.FS, from string, into map[string]Skill, problem func(string)) {
	entries, err := fs.ReadDir(root, ".")
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		skill, err := readSkill(root, e.Name())
		if err != nil {
			problem(fmt.Sprintf("the skill %s in %s is left out: %v", e.Name(), from, err))
			continue
		}
		into[skill.Name] = skill
	}
}

func readSkill(root fs.FS, dir string) (Skill, error) {
	if !skillName.MatchString(dir) {
		return Skill{}, fmt.Errorf("name it in lower case letters, digits and dashes")
	}
	head, err := readSmall(root, dir+"/SKILL.md")
	if err != nil {
		return Skill{}, err
	}
	name, description := frontmatter(head)
	if name != dir || description == "" {
		return Skill{}, fmt.Errorf("its SKILL.md needs frontmatter with name: %s and a description", dir)
	}
	s := Skill{Name: name, Description: description, Files: map[string][]byte{}}
	err = fs.WalkDir(root, dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || len(s.Files) >= 200 {
			return err
		}
		b, err := readSmall(root, path)
		if err != nil {
			return err
		}
		s.Files[strings.TrimPrefix(path, dir+"/")] = b
		return nil
	})
	return s, err
}

// frontmatter is a SKILL.md's name and description.
func frontmatter(b []byte) (name, description string) {
	text := strings.ReplaceAll(string(b), "\r\n", "\n")
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return "", ""
	}
	head, _, ok := strings.Cut(rest, "\n---")
	if !ok {
		return "", ""
	}
	for _, line := range strings.Split(head, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		switch strings.TrimSpace(key) {
		case "name":
			name = value
		case "description":
			description = value
		}
	}
	return name, description
}

func readMCP(file string, into map[string]providers.MCPServer, problem func(string)) {
	b, err := os.ReadFile(file)
	if err != nil {
		return
	}
	var raw struct {
		MCPServers map[string]providers.MCPServer `json:"mcpServers"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		problem(fmt.Sprintf("%s is left out: %v", file, err))
		return
	}
	for name, s := range raw.MCPServers {
		if !skillName.MatchString(name) || name == providers.MCPName || name == providers.CodeMCPName || name == providers.BoardMCPName || name == providers.HandsMCPName || name == providers.WebMCPName || (s.Command == "") == (s.URL == "") {
			problem(fmt.Sprintf("the MCP server %q in %s is left out: give it a lower-case name of its own and either a command or a url", name, file))
			continue
		}
		into[name] = s
	}
}

// Empty says whether the set gives a worker nothing.
func (s Set) Empty() bool {
	return s.Rules == "" && len(s.Skills) == 0 && len(s.MCP) == 0 && len(s.Hooks) == 0
}

// Build writes the set under dir, in a folder named for what's in it so a running worker's never
// changes under it, and returns it as a worker's CLI takes it. It returns nil for an empty set.
func (s Set) Build(dir string) (*providers.Custom, error) {
	if s.Empty() {
		return nil, nil
	}
	h := sha256.New()
	enc := json.NewEncoder(h)
	_ = enc.Encode(s)
	out := filepath.Join(dir, hex.EncodeToString(h.Sum(nil))[:16])
	c := &providers.Custom{Rules: s.Rules, MCP: s.MCP, RulesFile: filepath.Join(out, "rules.md"), SkillsDir: filepath.Join(out, "plugin", "skills"), PluginDir: filepath.Join(out, "plugin")}
	if s.Rules == "" {
		c.RulesFile = ""
	}
	if len(s.Skills) == 0 {
		c.SkillsDir = ""
	}
	for _, skill := range s.Skills {
		c.Skills = append(c.Skills, providers.SkillInfo{Name: skill.Name, Description: skill.Description})
	}
	if _, err := os.Stat(out); err == nil {
		return c, nil
	}
	temp := out + ".tmp-" + hex.EncodeToString(h.Sum(nil))[16:24]
	_ = os.RemoveAll(temp)
	if err := s.write(temp); err != nil {
		_ = os.RemoveAll(temp)
		return nil, err
	}
	if err := os.Rename(temp, out); err != nil {
		_ = os.RemoveAll(temp)
		// Another launch got there first: it's the same.
		if _, statErr := os.Stat(out); statErr != nil {
			return nil, err
		}
	}
	return c, nil
}

// write lays the set out: rules.md, and a Claude Code plugin with the skills and the MCP servers,
// whose skills folder the other CLIs take too.
func (s Set) write(dir string) error {
	plugin := filepath.Join(dir, "plugin")
	if err := os.MkdirAll(filepath.Join(plugin, ".claude-plugin"), 0o700); err != nil {
		return err
	}
	manifest := `{"name":"agent-office","description":"Hive Deck's skills and MCP servers for its workers"}` + "\n"
	if err := os.WriteFile(filepath.Join(plugin, ".claude-plugin", "plugin.json"), []byte(manifest), 0o600); err != nil {
		return err
	}
	if s.Rules != "" {
		if err := os.WriteFile(filepath.Join(dir, "rules.md"), []byte(s.Rules+"\n"), 0o600); err != nil {
			return err
		}
	}
	if len(s.MCP) > 0 {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetIndent("", "  ")
		if err := enc.Encode(map[string]any{"mcpServers": s.MCP}); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(plugin, ".mcp.json"), b.Bytes(), 0o600); err != nil {
			return err
		}
	}
	for _, skill := range s.Skills {
		if err := writeSkill(filepath.Join(plugin, "skills", skill.Name), skill); err != nil {
			return err
		}
	}
	return writeHooks(plugin, s.Hooks)
}

func writeSkill(dir string, skill Skill) error {
	for name, b := range skill.Files {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(file, b, 0o600); err != nil {
			return err
		}
	}
	return nil
}
