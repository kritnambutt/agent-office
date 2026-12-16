// Package guard is the office's check before a worker's tool call runs: rules, from a file for the
// whole machine and one for each floor, that let a call through without asking, ask the person
// first, refuse it, or change its arguments. Each CLI hears the decision in its own PreToolUse
// answer, as far as that CLI can take one (Answer). With no rules, nothing changes: every call goes
// the way it would without the office. The Node office has no guard; this part is new in Go.
package guard

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sync"
	"time"
)

// FileName is the rules file, in the office's data folder (every floor) and in a floor's.
const FileName = "guard.json"

// Rule is one line of a rules file:
//
//	{"tool": "Bash|run_command|shell", "match": "\\brm -rf /", "action": "deny", "reason": "Not on this machine"}
//	{"tool": "Bash", "match": "^npm (test|run)", "action": "allow"}
//	{"tool": "Bash", "match": "^npm ", "replace": "pnpm ", "action": "ask"}
//	{"providers": ["codex"], "tool": "apply_patch", "action": "ask"}
type Rule struct {
	// Tool is a regular expression the tool's name must match (all of it); "" is any tool.
	Tool string `json:"tool,omitempty"`
	// Match is a regular expression the call's text must contain: Field's value, or else the first
	// of the usual fields it has (a command, a path, a URL, a query). "" matches any call.
	Match string `json:"match,omitempty"`
	Field string `json:"field,omitempty"`
	// Providers it holds for (claude, codex, antigravity…); none is every one.
	Providers []string `json:"providers,omitempty"`
	// Action is allow (run it without asking), ask (ask the person first) or deny.
	Action string `json:"action"`
	Reason string `json:"reason,omitempty"`
	// Set puts these arguments in place, and Replace rewrites what Match matched in the call's
	// text ($1 for a group): with allow or ask, never deny.
	Set     map[string]any `json:"set,omitempty"`
	Replace *string        `json:"replace,omitempty"`

	tool, match *regexp.Regexp
}

// textFields are where a call's text is, in the order they're looked for.
var textFields = []string{"command", "CommandLine", "cmd", "file_path", "path", "Path", "AbsolutePath", "TargetFile", "url", "Url", "query", "Query", "pattern", "prompt", "Prompt"}

func (r *Rule) compile() error {
	switch r.Action {
	case "allow", "ask", "deny":
	default:
		return fmt.Errorf("action %q is not allow, ask or deny", r.Action)
	}
	if r.Action == "deny" && (r.Set != nil || r.Replace != nil) {
		return fmt.Errorf("a deny rule changes nothing")
	}
	if r.Replace != nil && r.Match == "" {
		return fmt.Errorf("replace needs match")
	}
	var err error
	if r.Tool != "" {
		if r.tool, err = regexp.Compile("^(?:" + r.Tool + ")$"); err != nil {
			return fmt.Errorf("tool: %v", err)
		}
	}
	if r.Match != "" {
		if r.match, err = regexp.Compile(r.Match); err != nil {
			return fmt.Errorf("match: %v", err)
		}
	}
	return nil
}

// Call is a tool call as a worker's hook names it.
type Call struct {
	Provider string
	Tool     string
	Args     map[string]any
	// CutAt: a text this long (in UTF-16 units) may have been cut short on its way to the office,
	// so it isn't rewritten (agy's helper passes on 2000 of each); 0 for never.
	CutAt int
}

// Decision is what the rules say of a call.
type Decision struct {
	// Action is allow, ask or deny; "" leaves that as it would have been, and only changes Args.
	Action string
	Reason string
	// Args is the call's arguments as changed, and Changed the keys that changed (nil: none).
	Args    map[string]any
	Changed []string
	// Rule says which: the file and the rule's place in it (from 1).
	Rule string
}

// Rules is the rules of some files, read again when a file changes.
type Rules struct {
	files []string

	mu    sync.Mutex
	read  map[string]fileRules
	stamp map[string]time.Time
}

type fileRules struct {
	rules []Rule
	err   error
}

// Open is the rules of files, in order: the first rule that matches a call decides it. A file
// that isn't there has no rules; one that can't be read or has a bad rule decides nothing (Errors
// says why) rather than half its rules.
func Open(files ...string) *Rules {
	return &Rules{files: files, read: map[string]fileRules{}, stamp: map[string]time.Time{}}
}

func (g *Rules) load(file string) fileRules {
	st, err := os.Stat(file)
	if err != nil {
		delete(g.read, file)
		return fileRules{}
	}
	if at, ok := g.stamp[file]; ok && at.Equal(st.ModTime()) {
		return g.read[file]
	}
	g.stamp[file] = st.ModTime()
	fr := parse(file)
	g.read[file] = fr
	return fr
}

func parse(file string) fileRules {
	b, err := os.ReadFile(file)
	if err != nil {
		return fileRules{err: err}
	}
	var doc struct {
		Rules []Rule `json:"rules"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return fileRules{err: err}
	}
	for i := range doc.Rules {
		if err := doc.Rules[i].compile(); err != nil {
			return fileRules{err: fmt.Errorf("rule %d: %v", i+1, err)}
		}
	}
	return fileRules{rules: doc.Rules}
}

// Errors is what's wrong with each file that has rules the guard can't use.
func (g *Rules) Errors() map[string]error {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := map[string]error{}
	for _, f := range g.files {
		if fr := g.load(f); fr.err != nil {
			out[f] = fr.err
		}
	}
	return out
}

// Decide is what the rules say of c, or nil when none holds for it.
func (g *Rules) Decide(c Call) *Decision {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, f := range g.files {
		for i, r := range g.load(f).rules {
			if d := r.decide(c); d != nil {
				d.Rule = fmt.Sprintf("%s#%d", f, i+1)
				return d
			}
		}
	}
	return nil
}

func (r *Rule) decide(c Call) *Decision {
	if len(r.Providers) > 0 && !contains(r.Providers, c.Provider) {
		return nil
	}
	if r.tool != nil && !r.tool.MatchString(c.Tool) {
		return nil
	}
	field, text := r.Field, ""
	if field != "" {
		text, _ = c.Args[field].(string)
	} else {
		for _, k := range textFields {
			if s, ok := c.Args[k].(string); ok {
				field, text = k, s
				break
			}
		}
	}
	if r.match != nil && (field == "" || !r.match.MatchString(text)) {
		return nil
	}
	d := &Decision{Action: r.Action, Reason: r.Reason}
	if r.Set == nil && r.Replace == nil {
		return d
	}
	args := make(map[string]any, len(c.Args)+len(r.Set))
	for k, v := range c.Args {
		args[k] = v
	}
	if r.Replace != nil {
		if c.CutAt > 0 && units(text) >= c.CutAt {
			// What reached the office may be cut short: decide, but change nothing.
			return d
		}
		if changed := r.match.ReplaceAllString(text, *r.Replace); changed != text {
			args[field] = changed
			d.Changed = append(d.Changed, field)
		}
	}
	for k, v := range r.Set {
		args[k] = v
		if !contains(d.Changed, k) {
			d.Changed = append(d.Changed, k)
		}
	}
	if len(d.Changed) > 0 {
		d.Args = args
	}
	return d
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// units is s's length in UTF-16 units, as the helpers cut it.
func units(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}
