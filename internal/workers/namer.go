package workers

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// Names what each worker is on: a few words and a one-line summary for the card above its head,
// written by a small model through the `claude` CLI from its prompts and recent tool calls
// (src/server/tasks.ts). Without it, the card shows the prompt itself (fallbackTask).

const (
	nameMax          = 40
	summaryMax       = 110
	promptMax        = 600
	namerConcurrency = 2
	namerDebounce    = 800 * time.Millisecond
	namerTimeout     = 45 * time.Second
	// After this many failures in a row (not signed in, no network), stop asking for a while.
	failsBeforeBackoff = 3
	namerBackoff       = 10 * time.Minute
)

const namerSchema = `{"type":"object","properties":{"name":{"type":"string"},"summary":{"type":"string"}},"required":["name","summary"],"additionalProperties":false}`

// taskContext is what a worker has been asked and has been doing lately.
type taskContext struct {
	prompts  []string
	tools    []string
	previous *protocol.WorkerTask
	// Bumped when the conversation starts over, so late answers about the old one are dropped.
	epoch int
}

type namer struct {
	claude string // "" when there is none: only the prompt is ever the label
	env    []string
	done   func(id string, task protocol.WorkerTask, ctx taskContext)
	// prompt is the sign writer's instructions as the office has them now.
	prompt func() string

	mu          sync.Mutex
	pending     map[string]taskContext
	timers      map[string]*time.Timer
	running     map[string]bool
	queue       []string
	fails       int
	pausedUntil time.Time
}

func newNamer(claude string, env []string, prompt func() string, done func(string, protocol.WorkerTask, taskContext)) *namer {
	return &namer{claude: claude, env: env, prompt: prompt, done: done, pending: map[string]taskContext{}, timers: map[string]*time.Timer{}, running: map[string]bool{}}
}

func (n *namer) enabled() bool { return n.claude != "" && !time.Now().Before(n.pausedUntil) }

// request asks for a fresh label. Calls for the same worker close together collapse into one.
func (n *namer) request(id string, ctx taskContext) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.enabled() || len(ctx.prompts) == 0 {
		return
	}
	n.pending[id] = ctx
	if t := n.timers[id]; t != nil {
		t.Stop()
	}
	n.timers[id] = time.AfterFunc(namerDebounce, func() {
		n.mu.Lock()
		delete(n.timers, id)
		queued := false
		for _, q := range n.queue {
			queued = queued || q == id
		}
		if !queued {
			n.queue = append(n.queue, id)
		}
		n.pump()
		n.mu.Unlock()
	})
}

func (n *namer) forget(id string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if t := n.timers[id]; t != nil {
		t.Stop()
	}
	delete(n.timers, id)
	delete(n.pending, id)
	q := n.queue[:0]
	for _, x := range n.queue {
		if x != id {
			q = append(q, x)
		}
	}
	n.queue = q
}

// pump starts what the queue holds, as far as there is room; n.mu is held.
func (n *namer) pump() {
	for len(n.running) < namerConcurrency {
		// One call per worker at a time; a newer request waits for it and runs after.
		i := -1
		for j, id := range n.queue {
			if !n.running[id] {
				i = j
				break
			}
		}
		if i < 0 {
			return
		}
		id := n.queue[i]
		n.queue = append(n.queue[:i:i], n.queue[i+1:]...)
		ctx, ok := n.pending[id]
		delete(n.pending, id)
		if !ok {
			continue
		}
		n.running[id] = true
		go func() {
			task := n.generate(ctx)
			if task != nil {
				n.done(id, *task, ctx)
			}
			n.mu.Lock()
			delete(n.running, id)
			n.pump()
			n.mu.Unlock()
		}()
	}
}

func (n *namer) generate(ctx taskContext) *protocol.WorkerTask {
	n.mu.Lock()
	ok := n.enabled()
	n.mu.Unlock()
	if !ok {
		return nil
	}
	out, err := n.run(describe(ctx))
	var task *protocol.WorkerTask
	if err == nil {
		task = parseTask(out)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if task != nil {
		n.fails = 0
	} else if n.fails++; n.fails >= failsBeforeBackoff {
		n.fails = 0
		n.pausedUntil = time.Now().Add(namerBackoff)
	}
	return task
}

func (n *namer) run(input string) ([]byte, error) {
	c, cancel := context.WithTimeout(context.Background(), namerTimeout)
	defer cancel()
	cmd := exec.CommandContext(c, n.claude,
		"-p",
		"--model", "haiku",
		"--output-format", "json",
		"--json-schema", namerSchema,
		"--system-prompt", n.prompt(),
		"--tools", "",
		// Not the user's or the project's settings: no hooks, no MCP servers, no plugins, no transcript.
		"--setting-sources", "",
		"--strict-mcp-config",
		"--disable-slash-commands",
		"--no-session-persistence",
	)
	// A neutral directory, so it doesn't pick up the project's CLAUDE.md.
	cmd.Dir = os.TempDir()
	cmd.Env = append(append([]string{}, n.env...), "MAX_THINKING_TOKENS=0")
	cmd.Stdin = strings.NewReader(input)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return out.Bytes(), err
}

func describe(ctx taskContext) string {
	var parts []string
	if ctx.previous != nil {
		parts = append(parts, "Current label:\nName: "+ctx.previous.Name+"\nSummary: "+ctx.previous.Summary)
	}
	asked := make([]string, len(ctx.prompts))
	for i, p := range ctx.prompts {
		asked[i] = itoa(i+1) + ". " + clip(p, promptMax)
	}
	parts = append(parts, "What it was asked, oldest first:\n"+strings.Join(asked, "\n"))
	if len(ctx.tools) > 0 {
		did := make([]string, len(ctx.tools))
		for i, t := range ctx.tools {
			did[i] = "- " + t
		}
		parts = append(parts, "What it did most recently, oldest first:\n"+strings.Join(did, "\n"))
	}
	return strings.Join(parts, "\n\n")
}

var (
	fence        = regexp.MustCompile("^```(json)?|```$")
	quotesAround = regexp.MustCompile(`^["'\s]+|["'.\s]+$`)
	quotesAbout  = regexp.MustCompile(`^["'\s]+|["'\s]+$`)
	courtesy     = regexp.MustCompile(`(?i)^(please|can you|could you|hey|ok|so)\b[\s,]*`)
	trailPunct   = regexp.MustCompile(`[\s,.;:!?-]+$`)
	spaces       = regexp.MustCompile(`\s+`)
)

func parseTask(out []byte) *protocol.WorkerTask {
	var res struct {
		IsError          bool            `json:"is_error"`
		StructuredOutput json.RawMessage `json:"structured_output"`
		Result           *string         `json:"result"`
	}
	if json.Unmarshal(out, &res) != nil || res.IsError {
		return nil
	}
	var v struct {
		Name    any `json:"name"`
		Summary any `json:"summary"`
	}
	raw := res.StructuredOutput
	if len(raw) == 0 || string(raw) == "null" {
		if res.Result == nil {
			return nil
		}
		raw = []byte(fence.ReplaceAllString(*res.Result, ""))
	}
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	str := func(x any) string {
		if x == nil {
			return ""
		}
		if s, ok := x.(string); ok {
			return s
		}
		b, _ := json.Marshal(x)
		return string(b)
	}
	name := clip(quotesAround.ReplaceAllString(str(v.Name), ""), nameMax)
	summary := clip(strings.TrimSuffix(quotesAbout.ReplaceAllString(str(v.Summary), ""), "."), summaryMax)
	if name == "" || summary == "" {
		return nil
	}
	return &protocol.WorkerTask{Name: name, Summary: summary}
}

// fallbackTask is the label to show while the model is still thinking, or when there is none.
func fallbackTask(prompt string) protocol.WorkerTask {
	one := strings.TrimSpace(spaces.ReplaceAllString(prompt, " "))
	words := strings.Split(courtesy.ReplaceAllString(one, ""), " ")
	if len(words) > 4 {
		words = words[:4]
	}
	name := trailPunct.ReplaceAllString(strings.Join(words, " "), "")
	return protocol.WorkerTask{Name: capFirst(clip(name, nameMax)), Summary: capFirst(clip(one, summaryMax))}
}

// clip is s on one line, cut to n characters (UTF-16 units, as JavaScript counts) with an ellipsis.
func clip(s string, n int) string {
	one := strings.TrimSpace(spaces.ReplaceAllString(s, " "))
	if units(one) <= n {
		return one
	}
	return strings.TrimRightFunc(cutUnits(one, n-1), unicode.IsSpace) + "…"
}

// truncate is clip without trimming before the ellipsis (src/server/workers/util.ts).
func truncate(s string, n int) string {
	one := strings.TrimSpace(spaces.ReplaceAllString(s, " "))
	if units(one) <= n {
		return one
	}
	return cutUnits(one, n-1) + "…"
}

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

// cutUnits is the start of s that is n UTF-16 units long, a character cut in two left out.
func cutUnits(s string, n int) string {
	u := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if u+w > n {
			return s[:i]
		}
		u += w
	}
	return s
}

func capFirst(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[size:]
}
