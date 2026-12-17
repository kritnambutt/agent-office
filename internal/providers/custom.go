package providers

import (
	"encoding/json"
	"strings"
)

// How each CLI takes the person's rules, skills and MCP servers (Custom), for one session and
// without writing to the project: Claude Code gets them as a plugin (--plugin-dir) and
// --append-system-prompt; Codex as -c overrides (developer_instructions, mcp_servers); OpenCode in
// its inline config (instructions, skills, mcp). The others read skills from .agents/skills in a
// worktree the office made (custom.SyncWorktree).

// codexCustomArgs are Codex's -c overrides for c. TOML basic strings and arrays read JSON's.
func codexCustomArgs(c *Custom) []string {
	if c == nil {
		return nil
	}
	var out []string
	if c.Rules != "" {
		out = append(out, "-c", "developer_instructions="+jsonText(c.Rules, ""))
	}
	for _, name := range sortedKeys(c.MCP) {
		s, key := c.MCP[name], "mcp_servers."+name
		if s.URL != "" {
			out = append(out, "-c", key+".url="+jsonText(s.URL, ""))
			continue
		}
		out = append(out, "-c", key+".command="+jsonText(s.Command, ""))
		if len(s.Args) > 0 {
			out = append(out, "-c", key+".args="+jsonText(s.Args, ""))
		}
		if len(s.Env) > 0 {
			var pairs []string
			for _, k := range sortedKeys(s.Env) {
				pairs = append(pairs, jsonText(k, "")+" = "+jsonText(s.Env[k], ""))
			}
			out = append(out, "-c", key+".env={"+strings.Join(pairs, ", ")+"}")
		}
	}
	return out
}

// mergeOpenCodeCustom adds c to OpenCode's inline config: content is MergeOpenCodeConfig's, so it
// parses.
func mergeOpenCodeCustom(content string, c *Custom) string {
	if c == nil {
		return content
	}
	config, err := parseRawObj([]byte(content))
	if err != nil {
		return content
	}
	appendTo := func(key, value string) {
		list, _ := config.array(key)
		config.setValue(key, append(list, json.RawMessage(jsonText(value, ""))))
	}
	if c.RulesFile != "" {
		appendTo("instructions", c.RulesFile)
	}
	if c.SkillsDir != "" {
		appendTo("skills", c.SkillsDir)
	}
	if len(c.MCP) > 0 {
		mcp := config.obj("mcp")
		if mcp == nil {
			mcp = newRawObj()
		}
		for _, name := range sortedKeys(c.MCP) {
			s := c.MCP[name]
			if s.URL != "" {
				mcp.setValue(name, obj("type", "remote", "url", s.URL, "enabled", true))
				continue
			}
			entry := obj("type", "local", "command", append([]string{s.Command}, s.Args...), "enabled", true)
			if len(s.Env) > 0 {
				entry = obj("type", "local", "command", append([]string{s.Command}, s.Args...), "environment", s.Env, "enabled", true)
			}
			mcp.setValue(name, entry)
		}
		config.setValue("mcp", mcp)
	}
	return jsonText(config, "")
}
