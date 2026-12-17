package savings

import (
	"cmp"
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/kritnambutt/agent-office/internal/events"
)

// SlipBytes is how much output a shell command has to have had to count as slipped through: less
// costs too little to be worth a filter.
const SlipBytes = 2000

// Slip is a shell command whose output went into a context uncut.
type Slip struct {
	Command string `json:"command"`
	Runs    int    `json:"runs"`
	// Out is all their output, in bytes, and Tokens about how many tokens that is.
	Out    int     `json:"out"`
	Tokens float64 `json:"tokens"`
}

var (
	envAssign = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	subWord   = regexp.MustCompile(`^[a-z][a-z0-9:_-]*$`)
	ourOwn    = regexp.MustCompile(`^(agent-office|squeeze|office-code)$`)
)

// Head is a command's first words, as the reports group it: the program and, when it reads like
// one, its subcommand (git status, go test, pnpm run); the first of a chain of commands, without
// the variables set before it and with its program's folder taken off.
func Head(command string) string {
	first := command
	if i := strings.IndexAny(first, ";&|\n"); i >= 0 {
		first = first[:i]
	}
	words := strings.Fields(first)
	for len(words) > 0 && envAssign.MatchString(words[0]) {
		words = words[1:]
	}
	if len(words) == 0 {
		return strings.TrimSpace(command)
	}
	head := filepath.Base(words[0])
	if len(words) > 1 && subWord.MatchString(words[1]) {
		head += " " + words[1]
	}
	return head
}

// Slipped reads a worker's events, oldest first, for its shell calls (Claude Code's Bash) that
// weren't squeezed and put SlipBytes or more in its context, by command.
func Slipped(evs []events.Event) []Slip {
	commands := map[string]string{} // call id → its command
	squeezed := map[string]bool{}
	m := map[string]*Slip{}
	for _, e := range evs {
		if e.Tool != "Bash" || e.Call == "" {
			continue
		}
		switch e.Kind {
		case events.ToolStart:
			var args struct {
				Command string `json:"command"`
			}
			if json.Unmarshal(e.Args, &args) == nil && args.Command != "" {
				commands[e.Call] = args.Command
			}
		case events.Guard:
			if e.Status == "squeeze" || e.Rule == "squeeze" {
				squeezed[e.Call] = true
			}
		case events.ToolEnd:
			command, ok := commands[e.Call]
			delete(commands, e.Call)
			if !ok || squeezed[e.Call] || e.Out < SlipBytes {
				continue
			}
			head := Head(command)
			if ourOwn.MatchString(strings.Fields(head)[0]) {
				continue
			}
			s := m[head]
			if s == nil {
				s = &Slip{Command: head}
				m[head] = s
			}
			s.Runs++
			s.Out += e.Out
			s.Tokens += Tokens(e.Out)
		}
	}
	out := make([]Slip, 0, len(m))
	for _, s := range m {
		out = append(out, *s)
	}
	return sortSlips(out)
}

// JoinSlips is a and b with the same command's added together.
func JoinSlips(a, b []Slip) []Slip {
	m := map[string]*Slip{}
	for _, s := range append(slices.Clone(a), b...) {
		if m[s.Command] == nil {
			c := s
			m[s.Command] = &c
			continue
		}
		m[s.Command].Runs += s.Runs
		m[s.Command].Out += s.Out
		m[s.Command].Tokens += s.Tokens
	}
	out := make([]Slip, 0, len(m))
	for _, s := range m {
		out = append(out, *s)
	}
	return sortSlips(out)
}

func sortSlips(out []Slip) []Slip {
	slices.SortFunc(out, func(a, b Slip) int { return cmp.Or(cmp.Compare(b.Out, a.Out), strings.Compare(a.Command, b.Command)) })
	if len(out) > Top {
		out = out[:Top]
	}
	return out
}
