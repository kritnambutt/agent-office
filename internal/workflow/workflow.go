// Package workflow keeps the ways of working a project can follow: who it hires, in what order,
// and what every worker is told about this kind of job. The office ships some (web app, bug fix,
// film, animation…); the user writes their own for the machine or for one floor, and those win
// over the office's by name. Choose picks one for a goal, and solo or a swarm with it.
package workflow

import (
	_ "embed"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kritnambutt/hive-deck/internal/protocol"
	"github.com/kritnambutt/hive-deck/internal/shared"
)

//go:embed builtin.json
var builtinJSON []byte

// Builtins are the office's own workflows, in the order they're offered.
func Builtins() []protocol.Workflow {
	var list []protocol.Workflow
	if err := json.Unmarshal(builtinJSON, &list); err != nil {
		panic("workflow: builtin.json: " + err.Error())
	}
	src := "built-in"
	for i := range list {
		list[i].Source = &src
	}
	return list
}

// File is where a scope keeps its workflows, under dir (the data folder, or a floor's).
func File(dir string) string { return filepath.Join(dir, "workflows.json") }

type file struct {
	Workflows []protocol.Workflow `json:"workflows"`
}

// Saved is the workflows kept under dir, each checked; one that no longer checks out is left out.
func Saved(dir, source string) []protocol.Workflow {
	data, err := os.ReadFile(File(dir))
	if err != nil {
		return nil
	}
	var f file
	if json.Unmarshal(data, &f) != nil {
		return nil
	}
	var out []protocol.Workflow
	for _, w := range f.Workflows {
		if Check(&w) == "" {
			s := source
			w.Source = &s
			out = append(out, w)
		}
	}
	return out
}

// List is every workflow a floor can use: the office's, then the machine's, then the floor's, a
// later one with the same name taking the earlier one's place.
func List(machineDir, floorDir string) []protocol.Workflow {
	list := Builtins()
	put := func(more []protocol.Workflow) {
		for _, w := range more {
			if i := slices.IndexFunc(list, func(x protocol.Workflow) bool { return x.Name == w.Name }); i >= 0 {
				list[i] = w
			} else {
				list = append(list, w)
			}
		}
	}
	put(Saved(machineDir, "machine"))
	if floorDir != "" {
		put(Saved(floorDir, "floor"))
	}
	return list
}

// Find is the workflow called name, if any.
func Find(list []protocol.Workflow, name string) (protocol.Workflow, bool) {
	i := slices.IndexFunc(list, func(w protocol.Workflow) bool { return w.Name == name })
	if i < 0 {
		return protocol.Workflow{}, false
	}
	return list[i], true
}

// Save keeps w under dir, in place of one of the same name.
func Save(dir string, w protocol.Workflow) error {
	if why := Check(&w); why != "" {
		return errors.New(why)
	}
	w.Source = nil
	list := Saved(dir, "")
	for i := range list {
		list[i].Source = nil
	}
	if i := slices.IndexFunc(list, func(x protocol.Workflow) bool { return x.Name == w.Name }); i >= 0 {
		list[i] = w
	} else {
		if len(list) >= MaxSaved {
			return errors.New("Keep at most 50 workflows here.")
		}
		list = append(list, w)
	}
	return write(dir, list)
}

// Delete forgets the workflow called name under dir.
func Delete(dir, name string) error {
	list := Saved(dir, "")
	for i := range list {
		list[i].Source = nil
	}
	n := len(list)
	list = slices.DeleteFunc(list, func(w protocol.Workflow) bool { return w.Name == name })
	if len(list) == n {
		return errors.New("No such workflow here.")
	}
	return write(dir, list)
}

func write(dir string, list []protocol.Workflow) error {
	if list == nil {
		list = []protocol.Workflow{}
	}
	data, err := json.MarshalIndent(file{list}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temp := File(dir) + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, File(dir))
}

// The limits on a workflow someone writes.
const (
	MaxSaved    = 50
	MaxRoles    = 12
	MaxKeywords = 40
	MaxGuidance = 2000
)

var phase = map[protocol.RoleKind]int{protocol.RoleKindPlan: 0, protocol.RoleKindBuild: 1, protocol.RoleKindLead: 2, protocol.RoleKindVerify: 3}

// ValidName says whether name can name a workflow: 1 to 40 lower-case letters, digits and dashes.
func ValidName(name string) bool {
	if name == "" || len(name) > 40 || strings.HasPrefix(name, "-") {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

func text(s string, max int, line bool) bool {
	if utf8.RuneCountInString(s) > max || strings.ContainsRune(s, 0) {
		return false
	}
	return !line || !strings.ContainsFunc(s, unicode.IsControl)
}

// Check says what's wrong with w, if anything, and tidies its words.
func Check(w *protocol.Workflow) string {
	if !ValidName(w.Name) {
		return "Name the workflow with lower-case letters, digits and dashes (up to 40)."
	}
	w.Label, w.About = strings.TrimSpace(w.Label), strings.TrimSpace(w.About)
	if w.Label == "" || !text(w.Label, 60, true) || !text(w.About, 300, false) {
		return "Give the workflow a label of up to 60 characters and a description of up to 300."
	}
	if !slices.Contains([]protocol.ProjectMode{"solo", "team", "swarm", "stages"}, w.Shape) {
		return "Choose solo, team, swarm or stages."
	}
	stages := w.Shape == "stages"
	if len(w.Keywords) > MaxKeywords {
		return "Use at most 40 keywords."
	}
	kw := w.Keywords[:0]
	for _, k := range w.Keywords {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if !text(k, 40, true) {
			return "Keep each keyword to 40 characters."
		}
		kw = append(kw, k)
	}
	w.Keywords = kw
	if w.Guidance != nil && !text(*w.Guidance, MaxGuidance, false) {
		return "Keep the guidance to 2000 characters."
	}
	if why := checkDiagram(w); why != "" {
		return why
	}
	if w.Rounds != nil && (*w.Rounds < 1 || *w.Rounds > 5 || *w.Rounds != float64(int(*w.Rounds))) {
		return "Choose 1 to 5 rounds of checks."
	}
	if len(w.Roles) == 0 || len(w.Roles) > MaxRoles {
		return "Give the workflow 1 to 12 roles."
	}
	last, doers, seen := -1, 0, map[string]bool{}
	for i := range w.Roles {
		r := &w.Roles[i]
		r.Role, r.Focus = strings.TrimSpace(r.Role), strings.TrimSpace(r.Focus)
		if r.Role == "" || strings.HasPrefix(r.Role, "-") || !text(r.Role, 40, true) || !text(r.Focus, 240, false) {
			return "Use a role name of up to 40 characters and a focus of up to 240."
		}
		if seen[strings.ToLower(r.Role)] {
			return "Give each role a different name."
		}
		seen[strings.ToLower(r.Role)] = true
		p, ok := phase[r.Kind]
		if !ok {
			return "Choose plan, build, lead or verify for " + r.Role + "."
		}
		if !stages && p < last {
			return "Put the roles in order: plan, build, lead, then verify."
		}
		last = p
		if !stages {
			r.Stage, r.Ask, r.Approve, r.Back = nil, nil, nil, nil
		} else {
			for _, f := range []**string{&r.Stage, &r.Back} {
				if *f != nil {
					s := strings.TrimSpace(**f)
					*f = &s
					if s == "" {
						*f = nil
					}
				}
			}
		}
		if r.Kind != protocol.RoleKindVerify {
			doers++
		}
		for _, x := range r.Prefer {
			if !slices.Contains(shared.AgentProviders, string(x)) || x == "custom" {
				return "Prefer only agent CLIs for " + r.Role + "."
			}
		}
	}
	if doers == 0 {
		return "Someone has to do the work, not only check it."
	}
	if stages {
		parts := make([]StagePart, len(w.Roles))
		for i, r := range w.Roles {
			parts[i] = StagePart{Role: r.Role, Stage: r.Stage, Kind: r.Kind, Approve: r.Approve != nil && *r.Approve, Back: r.Back}
		}
		return CheckStages(parts)
	}
	return ""
}

// The most shapes and text boxes a workflow's diagram keeps, and the longest a text box can be.
const (
	MaxSpots    = 64
	MaxNotes    = 30
	MaxNoteText = 500
)

// checkDiagram says what's wrong with where the editor drew a workflow's shapes, if anything. The
// run never reads it; it's only kept within bounds.
func checkDiagram(w *protocol.Workflow) string {
	if len(w.Layout) > MaxSpots || len(w.Notes) > MaxNotes {
		return "The diagram has too many shapes or text boxes."
	}
	for _, s := range w.Layout {
		if s.Id == "" || len(s.Id) > 120 || math.IsNaN(s.X) || math.IsNaN(s.Y) || math.Abs(s.X) > 1e6 || math.Abs(s.Y) > 1e6 {
			return "The diagram has a shape in a place it can't be."
		}
	}
	for _, n := range w.Notes {
		if !text(n.Text, MaxNoteText, false) || math.IsNaN(n.X) || math.IsNaN(n.Y) || math.Abs(n.X) > 1e6 || math.Abs(n.Y) > 1e6 {
			return "Keep each text box on the diagram to 500 characters."
		}
	}
	return ""
}
