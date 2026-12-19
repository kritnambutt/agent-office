package providers

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/hive-deck/internal/shared"
)

// The models a provider's own CLI lists, for the hire dialog: what each is called and which
// reasoning efforts it takes, where the CLI says. Each is asked without a shell, and only what
// looks like a model gets through.

// ModelOption is one model a provider offers.
type ModelOption struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	// Efforts are the reasoning efforts it takes, when its catalogue says (nil: every one).
	Efforts []string `json:"efforts,omitempty"`
	// More is an older one its CLI keeps behind "More models" (Claude Code's /model).
	More bool `json:"more,omitempty"`
	// Note is what its CLI says it's for ("For your toughest challenges").
	Note string `json:"note,omitempty"`
	// effortsKnown keeps an empty list, which says it takes none.
	effortsKnown bool
}

// MarshalJSON writes efforts whenever the catalogue named them, even none.
func (m ModelOption) MarshalJSON() ([]byte, error) {
	o := obj("id", m.ID)
	if m.Name != "" {
		o.set("name", m.Name)
	}
	if m.effortsKnown {
		o.set("efforts", append([]string{}, m.Efforts...))
	}
	if m.More {
		o.set("more", true)
	}
	if m.Note != "" {
		o.set("note", m.Note)
	}
	return []byte(jsonText(o, "")), nil
}

var (
	// ModelCommandTimeout: a CLI that lists its models in a second or two takes ten times that on a busy machine.
	ModelCommandTimeout = 30 * time.Second
	modelCommandMax     = int64(1 << 20)
	// A catalogue with every model's details in it (Codex's, OpenCode's --verbose) runs to several hundred KB.
	modelDetailsMax = int64(16 << 20)
	modelCacheTTL   = time.Minute
)

const modelNameMax = 80

// ModelRunner runs a CLI and gives what it printed.
type ModelRunner func(file string, args []string, cwd string, max int64) (string, error)

// runModelCommand runs a CLI with its output going to a file rather than a pipe: a CLI that exits
// with output still in a pipe loses the end of it, and OpenCode does on a long list.
func runModelCommand(file string, args []string, cwd string, max int64) (string, error) {
	return runModelCommandWith(file, args, cwd, max, "")
}

// runModelCommandWith is runModelCommand with input on its stdin, which then closes.
func runModelCommandWith(file string, args []string, cwd string, max int64, input string) (string, error) {
	dir, err := os.MkdirTemp("", "agent-office-models-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	out, err := os.OpenFile(filepath.Join(dir, "stdout"), os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	defer out.Close()
	ctx, cancel := context.WithTimeout(context.Background(), ModelCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, file, args...)
	cmd.Dir, cmd.Stdout, cmd.Stdin = cwd, out, strings.NewReader(input)
	if err := cmd.Run(); err != nil {
		return "", err
	}
	if st, err := out.Stat(); err != nil || st.Size() > max {
		return "", errors.New("too much output")
	}
	data, err := os.ReadFile(out.Name())
	return string(data), err
}

var csi = regexp.MustCompile("\x1b\\[[0-?]*[ -/]*[@-~]")

func plain(text string) string { return csi.ReplaceAllString(text, "") }

// shownName is a model's name as its catalogue gives it, when a window can show it and it says
// more than the id.
func shownName(v any, id string) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	name := jsTrim(strings.Map(func(r rune) rune {
		if control(r) {
			return -1
		}
		return r
	}, s))
	if name == "" || name == id || utf16Len(name) > modelNameMax {
		return ""
	}
	return name
}

// knownEfforts are the office's efforts among levels, in the office's order.
func knownEfforts(levels []any) []string {
	out := []string{}
	for _, e := range Efforts {
		if slices.Contains(levels, any(e)) {
			out = append(out, e)
		}
	}
	return out
}

func unique(models []ModelOption) []ModelOption {
	seen := map[string]bool{}
	return slices.DeleteFunc(models, func(m ModelOption) bool {
		if seen[m.ID] {
			return true
		}
		seen[m.ID] = true
		return false
	})
}

func lines(text string) []string { return regexp.MustCompile(`\r?\n`).Split(plain(text), -1) }

var (
	listBullet = regexp.MustCompile(`^[-*]\s+`)
	jsonLine   = regexp.MustCompile(`^[{}\s]`)
)

// openCodeDetails reads `opencode models --verbose`: each model's id on a line of its own, then
// its details as JSON, of which the office takes its name and its variants (its efforts).
func openCodeDetails(stdout string) []ModelOption {
	var models []ModelOption
	id := ""
	var js []string
	flush := func() {
		if id == "" {
			return
		}
		var details map[string]any
		_ = json.Unmarshal([]byte(strings.Join(js, "\n")), &details)
		m := ModelOption{ID: id, Name: shownName(details["name"], id)}
		if v, ok := details["variants"].(map[string]any); ok {
			var keys []any
			for k := range v {
				keys = append(keys, k)
			}
			m.Efforts, m.effortsKnown = knownEfforts(keys), true
		}
		models = append(models, m)
	}
	for _, line := range lines(stdout) {
		// Its JSON is indented, but for the braces around it: anything else at the margin is the next id.
		if line == "" || jsonLine.MatchString(line) {
			js = append(js, line)
			continue
		}
		flush()
		id = ""
		if t := jsTrim(line); ValidModel("opencode", t) {
			id = t
		}
		js = nil
	}
	flush()
	return unique(models)
}

func fetchOpenCode(run ModelRunner, command, cwd string) ([]ModelOption, error) {
	if out, err := run(command, []string{"models", "--verbose"}, cwd, modelDetailsMax); err == nil {
		if m := openCodeDetails(out); len(m) > 0 {
			return m, nil
		}
	}
	out, err := run(command, []string{"models"}, cwd, modelCommandMax)
	if err != nil {
		return nil, errors.New("OpenCode model catalogue unavailable")
	}
	var models []ModelOption
	for _, raw := range lines(out) {
		if id := listBullet.ReplaceAllString(jsTrim(raw), ""); ValidModel("opencode", id) {
			models = append(models, ModelOption{ID: id})
		}
	}
	return unique(models), nil
}

var grokDefault = regexp.MustCompile(`(?i)\s*\(default\)\s*$`)

func fetchGrok(run ModelRunner, command, cwd string) ([]ModelOption, error) {
	out, err := run(command, []string{"models"}, cwd, modelCommandMax)
	if err != nil {
		return nil, errors.New("Grok model catalogue unavailable")
	}
	var models []ModelOption
	for _, raw := range lines(out) {
		id := jsTrim(grokDefault.ReplaceAllString(listBullet.ReplaceAllString(jsTrim(raw), ""), ""))
		if ValidModel("grok", id) {
			models = append(models, ModelOption{ID: id})
		}
	}
	return unique(models), nil
}

// fetchCodex reads `codex debug models`: Codex's catalogue as JSON, of which the office takes the
// models its own picker lists, what each is called and the efforts it supports.
func fetchCodex(run ModelRunner, command, cwd string) ([]ModelOption, error) {
	bad := errors.New("Codex model catalogue unavailable")
	out, err := run(command, []string{"debug", "models"}, cwd, modelDetailsMax)
	if err != nil {
		return nil, bad
	}
	var doc struct {
		Models []any `json:"models"`
	}
	if json.Unmarshal([]byte(out), &doc) != nil || doc.Models == nil {
		return nil, bad
	}
	var models []ModelOption
	for _, raw := range doc.Models {
		m, _ := raw.(map[string]any)
		slug, _ := m["slug"].(string)
		if m == nil || !ValidModel("codex", slug) {
			continue
		}
		if vis, has := m["visibility"]; has && vis != "list" {
			continue
		}
		opt := ModelOption{ID: slug, Name: shownName(m["display_name"], slug)}
		if levels, ok := m["supported_reasoning_levels"].([]any); ok {
			var efforts []any
			for _, l := range levels {
				if lm, ok := l.(map[string]any); ok {
					efforts = append(efforts, lm["effort"])
				} else {
					efforts = append(efforts, nil)
				}
			}
			opt.Efforts, opt.effortsKnown = knownEfforts(efforts), true
		}
		models = append(models, opt)
	}
	return unique(models), nil
}

var cursorListed = regexp.MustCompile(`^\S+(?: - (.*?))?(?: \((?:current|default)[^)]*\))?$`)

// fetchCursor reads `cursor-agent models`: a model a line, `<id> - <name>`, with (current) or
// (default) after some, under a heading and over a tip.
func fetchCursor(run ModelRunner, command, cwd string) ([]ModelOption, error) {
	out, err := run(command, []string{"models"}, cwd, modelCommandMax)
	if err != nil {
		return nil, errors.New("Cursor model catalogue unavailable")
	}
	var models []ModelOption
	for _, raw := range lines(out) {
		line := jsTrim(raw)
		id := line
		if i := strings.IndexFunc(line, jsSpace); i >= 0 {
			id = line[:i]
		}
		listed := cursorListed.FindStringSubmatch(line)
		if listed == nil || !ValidModel("cursor", id) {
			continue
		}
		models = append(models, ModelOption{ID: id, Name: shownName(listed[1], id)})
	}
	return unique(models), nil
}

// fetchPi reads `pi --list-models`: a table of provider, model, context, max output, thinking
// and images under a heading row. A model that doesn't think takes no effort.
func fetchPi(run ModelRunner, command, cwd string) ([]ModelOption, error) {
	out, err := run(command, []string{"--list-models"}, cwd, modelCommandMax)
	if err != nil {
		return nil, errors.New("Pi model catalogue unavailable")
	}
	thinking, columns := -1, 0
	var models []ModelOption
	for _, raw := range lines(out) {
		f := strings.Fields(raw)
		if len(f) >= 2 && strings.EqualFold(f[0], "provider") && strings.EqualFold(f[1], "model") {
			thinking = slices.IndexFunc(f, func(s string) bool { return strings.EqualFold(s, "thinking") })
			columns = len(f)
			continue
		}
		// Only the table's own rows: none before its heading, and a row has every column.
		if columns == 0 || len(f) != columns {
			continue
		}
		id := f[0] + "/" + f[1]
		if !ValidModel("pi", id) {
			continue
		}
		m := ModelOption{ID: id}
		if thinking > 0 && thinking < len(f) {
			switch strings.ToLower(f[thinking]) {
			case "no", "false", "-":
				m.effortsKnown = true
			}
		}
		models = append(models, m)
	}
	if len(models) == 0 {
		return nil, errors.New("Pi model catalogue unavailable")
	}
	return unique(models), nil
}

// fetchAntigravity reads `agy models`: a model a line, `<id>\t<name>` (a TAB when not on a terminal,
// which is how the office runs it; spaces on one), with "Fetching available models..." on stderr.
// The effort is part of most ids (`gemini-4-neon-high`), and `agy` also takes `--effort`.
func fetchAntigravity(run ModelRunner, command, cwd string) ([]ModelOption, error) {
	out, err := run(command, []string{"models"}, cwd, modelCommandMax)
	if err != nil {
		return nil, errors.New("Antigravity model catalogue unavailable")
	}
	var models []ModelOption
	for _, raw := range lines(out) {
		line := jsTrim(raw)
		id, name := line, ""
		if i := strings.IndexFunc(line, jsSpace); i >= 0 {
			id, name = line[:i], jsTrim(line[i:])
		}
		if !ValidModel("antigravity", id) {
			continue
		}
		models = append(models, ModelOption{ID: id, Name: shownName(name, id)})
	}
	return unique(models), nil
}

// listers are the providers whose CLI lists its models, and how each is asked.
var listers = map[string]func(ModelRunner, string, string) ([]ModelOption, error){
	"claude": func(_ ModelRunner, command, cwd string) ([]ModelOption, error) {
		return fetchClaude(runClaudeInit, command, cwd)
	},
	"pi":          fetchPi,
	"opencode":    fetchOpenCode,
	"codex":       fetchCodex,
	"grok":        fetchGrok,
	"cursor":      fetchCursor,
	"antigravity": fetchAntigravity,
}

// Catalogue is one provider's models: asked for once however many ask at the same time, and kept.
// A list older than a minute is still what the next asker gets, at once, while the CLI is asked
// again for the one after: the models seldom change, and the CLI can take its time.
type Catalogue struct {
	list func() ([]ModelOption, error)
	now  func() time.Time

	mu      sync.Mutex
	models  []ModelOption
	expires time.Time
	cached  bool
	pending *flight
}

type flight struct {
	done   chan struct{}
	models []ModelOption
	err    error
}

func newCatalogue(list func() ([]ModelOption, error), now func() time.Time) *Catalogue {
	return &Catalogue{list: list, now: now}
}

func (c *Catalogue) refresh() *flight {
	if c.pending != nil {
		return c.pending
	}
	f := &flight{done: make(chan struct{})}
	c.pending = f
	go func() {
		models, err := c.list()
		c.mu.Lock()
		if err == nil {
			c.models, c.expires, c.cached = models, c.now().Add(modelCacheTTL), true
		}
		f.models, f.err = models, err
		c.pending = nil
		c.mu.Unlock()
		close(f.done)
	}()
	return f
}

// Get is the provider's models.
func (c *Catalogue) Get() ([]ModelOption, error) {
	c.mu.Lock()
	if !c.cached {
		f := c.refresh()
		c.mu.Unlock()
		<-f.done
		return slices.Clone(f.models), f.err
	}
	// One that can't be listed any more leaves the last list standing.
	if !c.now().Before(c.expires) {
		c.refresh()
	}
	models := slices.Clone(c.models)
	c.mu.Unlock()
	return models, nil
}

// Catalogues are every listing provider's catalogue, for an office whose command(provider) runs
// that provider's CLI in cwd.
func Catalogues(command func(provider string) string, cwd string) map[string]*Catalogue {
	out := map[string]*Catalogue{}
	for p, list := range listers {
		out[p] = newCatalogue(func() ([]ModelOption, error) { return list(runModelCommand, command(p), cwd) }, time.Now)
	}
	return out
}

// Configured is the provider an --agent command runs, by its executable's name.
func Configured(command string) string {
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(command, `\`, "/")))
	base = exeSuffix.ReplaceAllString(base, "")
	for _, p := range Order {
		if bin, ok := shared.ProviderBins[p]; ok && bin == base {
			return p
		}
	}
	return "custom"
}

var exeSuffix = regexp.MustCompile(`\.(?:exe|cmd|bat|com)$`)

// Command is what a provider's workers run: the office's --agent when it's that provider, else its
// own CLI.
func Command(provider, agentCmd string) string {
	if Configured(agentCmd) == provider {
		return agentCmd
	}
	if bin := shared.ProviderBins[provider]; bin != "" {
		return bin
	}
	return agentCmd
}
