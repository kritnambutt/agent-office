// Package prompts is the office's prompts as ⚙️ Settings has them (src/server/prompts.ts): the ones
// it writes for workers by itself (shared.Prompts), rewritten or not, and the provider, model and
// effort every worker starts on unless whoever starts it picks others. The same for the whole
// building, kept in prompts.json in the office's data; admins change them.
package prompts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/providers"
	"github.com/kritnambutt/agent-office/internal/shared"
)

// Custom is a prompt someone rewrote.
type Custom struct {
	Text string  `json:"text"`
	By   string  `json:"by"`
	At   float64 `json:"at"`
}

// Agent is the worker everyone starts on, and who picked it.
type Agent struct {
	Provider protocol.AgentProvider `json:"provider"`
	Model    string                 `json:"model,omitempty"`
	Effort   protocol.AgentEffort   `json:"effort,omitempty"`
	By       string                 `json:"by"`
	At       float64                `json:"at"`
}

// State is what ⚙️ Settings shows (protocol's PromptsState).
type State struct {
	Custom map[string]Custom `json:"custom"`
	Agent  *Agent            `json:"agent,omitempty"`
}

// Store keeps the office's prompts.
type Store struct {
	file       string
	list       []string
	configured string
	onState    func(State)

	mu    sync.Mutex
	saved State
}

// Open reads prompts.json in dataDir. list is the providers the office can start, configured the
// one it was started with (--agent); onState hears each change.
func Open(dataDir string, list []string, configured string, onState func(State)) *Store {
	s := &Store{file: filepath.Join(dataDir, "prompts.json"), list: list, configured: configured, onState: onState, saved: State{Custom: map[string]Custom{}}}
	s.restore()
	return s
}

// State is the prompts as ⚙️ Settings shows them.
func (s *Store) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stateLocked()
}

func (s *Store) stateLocked() State {
	out := State{Custom: make(map[string]Custom, len(s.saved.Custom))}
	for id, c := range s.saved.Custom {
		out.Custom[id] = c
	}
	if a := s.saved.Agent; a != nil {
		copied := *a
		out.Agent = &copied
	}
	return out
}

// Text is a prompt as the office has it now: rewritten, or the default. A nil store has the defaults.
func (s *Store) Text(id string) string {
	if s != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		if c, ok := s.saved.Custom[id]; ok {
			return c.Text
		}
	}
	return shared.Prompts[id].Text
}

// Prompt is a prompt filled in with vars (see Fill).
func (s *Store) Prompt(id string, vars map[string]string) string { return Fill(s.Text(id), vars) }

// Agent is the worker picked in ⚙️ Settings, if one was.
func (s *Store) Agent() *protocol.AgentChoice {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.saved.Agent
	if a == nil {
		return nil
	}
	c := &protocol.AgentChoice{Provider: a.Provider}
	if a.Model != "" {
		c.Model = &a.Model
	}
	if a.Effort != "" {
		effort := a.Effort
		c.Effort = &effort
	}
	return c
}

// SetPrompt rewrites a prompt; text nil (or the default's own text) puts the default back. It
// returns why it can't, if it can't.
func (s *Store) SetPrompt(id string, text *string, by string) string {
	def, ok := shared.Prompts[id]
	if !ok {
		return "Unknown prompt"
	}
	var clean *string
	if text != nil {
		c := jsTrim(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(*text))
		clean = &c
	}
	if clean != nil && units(*clean) > shared.PromptMax {
		return "A prompt can be 20,000 characters at most"
	}
	if clean != nil && *clean == "" && !def.Optional {
		return "That prompt can’t be empty: write something, or put the default back"
	}
	s.mu.Lock()
	if clean == nil || *clean == def.Text {
		delete(s.saved.Custom, id)
	} else {
		s.saved.Custom[id] = Custom{Text: *clean, By: by, At: now()}
	}
	s.changedLocked()
	return ""
}

// SetAgent picks the worker everyone starts on; nil goes back to the one the office was started with.
func (s *Store) SetAgent(choice *protocol.AgentChoice, by string) string {
	if choice != nil {
		if why := s.problem(choice); why != "" {
			return why
		}
	}
	s.mu.Lock()
	s.saved.Agent = nil
	if choice != nil {
		a := &Agent{Provider: choice.Provider, By: by, At: now()}
		if choice.Model != nil {
			a.Model = *choice.Model
		}
		if choice.Effort != nil {
			a.Effort = *choice.Effort
		}
		s.saved.Agent = a
	}
	s.changedLocked()
	return ""
}

func (s *Store) problem(c *protocol.AgentChoice) string {
	p := string(c.Provider)
	if !slices.Contains(shared.AgentProviders, p) || !slices.Contains(s.list, p) {
		return "Unknown agent provider"
	}
	if p == "custom" && s.configured != "custom" {
		return "Custom is not the configured agent provider"
	}
	if why := providers.ValidateModel("agent", p, c.Model); why != "" {
		return why
	}
	effort := ""
	if c.Effort != nil {
		effort = string(*c.Effort)
	}
	return providers.ValidateEffort("agent", p, effort)
}

// changedLocked saves and tells; it lets go of s.mu.
func (s *Store) changedLocked() {
	data, _ := json.MarshalIndent(s.saved, "", "  ")
	// Disk issues shouldn't take the office down.
	_ = os.WriteFile(s.file, data, 0o600)
	state := s.stateLocked()
	s.mu.Unlock()
	if s.onState != nil {
		s.onState(state)
	}
}

func (s *Store) restore() {
	data, err := os.ReadFile(s.file)
	if err != nil {
		return // never changed: the defaults
	}
	var raw struct {
		Custom map[string]struct {
			Text any `json:"text"`
			By   any `json:"by"`
			At   any `json:"at"`
		} `json:"custom"`
		Agent *struct {
			Provider any `json:"provider"`
			Model    any `json:"model"`
			Effort   any `json:"effort"`
			By       any `json:"by"`
			At       any `json:"at"`
		} `json:"agent"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return
	}
	for id, v := range raw.Custom {
		text, ok := v.Text.(string)
		if _, known := shared.Prompts[id]; !known || !ok {
			continue
		}
		s.saved.Custom[id] = Custom{Text: cutUnits(text, shared.PromptMax), By: orString(v.By, "someone"), At: orNumber(v.At)}
	}
	if a := raw.Agent; a != nil {
		provider, _ := a.Provider.(string)
		if !slices.Contains(shared.AgentProviders, provider) {
			return
		}
		choice := &protocol.AgentChoice{Provider: protocol.AgentProvider(provider)}
		if m, ok := a.Model.(string); ok {
			choice.Model = &m
		}
		if e, ok := a.Effort.(string); ok && slices.Contains(providers.Efforts, e) {
			effort := protocol.AgentEffort(e)
			choice.Effort = &effort
		}
		// One the office can't start any more (it was started with another --agent) is forgotten.
		if s.problem(choice) == "" {
			agent := &Agent{Provider: choice.Provider, By: orString(a.By, "someone"), At: orNumber(a.At)}
			if choice.Model != nil {
				agent.Model = *choice.Model
			}
			if choice.Effort != nil {
				agent.Effort = *choice.Effort
			}
			s.saved.Agent = agent
		}
	}
}

var placeholder = regexp.MustCompile(`\{\{\s*([A-Za-z]\w*)\s*\}\}`)
var onlyPlaceholder = regexp.MustCompile(`^\s*\{\{\s*([A-Za-z]\w*)\s*\}\}\s*$`)

// Fill fills in a prompt's {{placeholders}} (fillPrompt in src/shared/prompts.ts). A line that's
// nothing but a placeholder with nothing to say goes, and so does the blank line after it. A name
// it doesn't know stays as it's written, and what goes in is never looked at again.
func Fill(template string, vars map[string]string) string {
	empty := func(name string) bool {
		v, ok := vars[name]
		return ok && jsTrim(v) == ""
	}
	lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(template), "\n")
	var kept []string
	for i := 0; i < len(lines); i++ {
		if m := onlyPlaceholder.FindStringSubmatch(lines[i]); m != nil && empty(m[1]) {
			if i+1 < len(lines) && jsTrim(lines[i+1]) == "" {
				i++
			}
			continue
		}
		kept = append(kept, lines[i])
	}
	out := placeholder.ReplaceAllStringFunc(strings.Join(kept, "\n"), func(all string) string {
		name := placeholder.FindStringSubmatch(all)[1]
		if v, ok := vars[name]; ok {
			return v
		}
		return all
	})
	return jsTrim(out)
}

func jsTrim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r == '\uFEFF' })
}

func units(s string) int { return len(utf16.Encode([]rune(s))) }

func cutUnits(s string, n int) string {
	if units(s) <= n {
		return s
	}
	u := utf16.Encode([]rune(s))[:n]
	return string(utf16.Decode(u))
}

func orString(v any, or string) string {
	if s, ok := v.(string); ok {
		return s
	}
	return or
}

func orNumber(v any) float64 {
	if n, ok := v.(float64); ok {
		return n
	}
	return 0
}

func now() float64 { return float64(time.Now().UnixMilli()) }
