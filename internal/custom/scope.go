package custom

// What ⚙️ Settings shows and changes: one folder's rules.md, mcp.json and skills, read as they are,
// with what Load would leave out and why.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/kritnambutt/hive-deck/internal/protocol"
	"github.com/kritnambutt/hive-deck/internal/providers"
)

// Scope reads one folder for Settings. A folder that isn't there yet reads as empty.
func Scope(dir string) protocol.CustomScope {
	out := protocol.CustomScope{Dir: dir, Skills: []protocol.CustomSkillInfo{}, Plugins: PluginInfos(dir), Problems: []string{}, CodeTools: CodeTools(dir)}
	problem := func(what string) {
		out.Problems = append(out.Problems, strings.ReplaceAll(what, dir+string(filepath.Separator), ""))
	}
	root := os.DirFS(dir)
	if b, err := readSmall(root, "rules.md"); err == nil {
		out.Rules = string(b)
	}
	if b, err := readSmall(root, "mcp.json"); err == nil {
		out.Mcp = string(b)
	}
	skills := map[string]Skill{}
	if sub, err := fs.Sub(root, "skills"); err == nil {
		readSkills(sub, "skills", skills, problem)
	}
	out.Skills = infos(skills)
	readMCP(filepath.Join(dir, "mcp.json"), map[string]providers.MCPServer{}, problem)
	return out
}

// Builtins are the office's own skills, for Settings.
func Builtins() []protocol.CustomSkillInfo {
	skills := map[string]Skill{}
	sub, _ := fs.Sub(Builtin, "skills")
	readSkills(sub, "built in", skills, func(string) {})
	return infos(skills)
}

func infos(skills map[string]Skill) []protocol.CustomSkillInfo {
	out := make([]protocol.CustomSkillInfo, 0, len(skills))
	for _, s := range skills {
		out = append(out, protocol.CustomSkillInfo{Name: s.Name, Description: s.Description})
	}
	slices.SortFunc(out, func(a, b protocol.CustomSkillInfo) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// SetRules writes the folder's rules.md; blank takes it away.
func SetRules(dir, text string) error {
	if len(text) > maxFile || !utf8.ValidString(text) {
		return errors.New("Rules can be 1 MB of text at most")
	}
	return put(dir, "rules.md", strings.TrimSpace(text))
}

// SetMCP writes the folder's mcp.json, once it reads as one; blank takes it away. A server Load
// would leave out is refused here, with why.
func SetMCP(dir, text string) error {
	text = strings.TrimSpace(text)
	if len(text) > maxFile {
		return errors.New("mcp.json can be 1 MB at most")
	}
	if text != "" {
		var raw struct {
			MCPServers map[string]providers.MCPServer `json:"mcpServers"`
		}
		if err := json.Unmarshal([]byte(text), &raw); err != nil {
			return fmt.Errorf("That isn't JSON like {\"mcpServers\": {\"name\": {\"command\": …}}}: %v", err)
		}
		for name, s := range raw.MCPServers {
			if !skillName.MatchString(name) || name == providers.MCPName || name == providers.CodeMCPName || name == providers.BoardMCPName || name == providers.HandsMCPName || name == providers.WebMCPName || (s.Command == "") == (s.URL == "") {
				return fmt.Errorf("The MCP server %q needs a lower-case name of its own and either a command or a url", name)
			}
		}
	}
	return put(dir, "mcp.json", text)
}

func put(dir, name, text string) error {
	file := filepath.Join(dir, name)
	if text == "" {
		if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, []byte(text+"\n"), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}
