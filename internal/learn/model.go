package learn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/smallmodel"
)

// MaxSkill is the longest SKILL.md a rewrite may be, in bytes.
const MaxSkill = 64 << 10

// ---- A lesson for one case ------------------------------------------------------------------

const lessonSchema = `{"type":"object","properties":{"lesson":{"type":"string","maxLength":240}},"required":["lesson"],"additionalProperties":false}`

const lessonSystem = `You read why a piece of work done by coding agents was judged a failure, and write the one lesson a worker should remember next time so it isn't repeated: one plain sentence, an instruction (what to do or check), in the language the report is written in. No names, no links, no secrets.`

// Lesson asks the small model for a case's lesson.
func Lesson(ctx context.Context, ask *smallmodel.Asker, k protocol.LearnCase) (string, error) {
	var out struct{ Lesson string }
	input := fmt.Sprintf("Goal: %s\n\nWhat was said:\n%s", k.Goal, k.Report)
	if err := ask.Ask(ctx, lessonSystem, input, lessonSchema, &out); err != nil {
		return "", err
	}
	l := Cut(oneLine(out.Lesson), MaxLesson)
	if l == "" {
		return "", errors.New("no lesson")
	}
	return l, nil
}

// ---- Rewriting a skill ----------------------------------------------------------------------

const reviseSchema = `{"type":"object","properties":{"changed":{"type":"boolean"},"skill":{"type":"string"},"note":{"type":"string","maxLength":200}},"required":["changed","skill","note"],"additionalProperties":false}`

const reviseSystem = `You maintain a SKILL.md: instructions coding agents read before they work. You get the live SKILL.md and mistakes agents made recently (with the lesson from each). Rewrite the WHOLE file so an agent following it would not make those mistakes.

Rules:
- Rewrite, don't append. Merge a lesson into the section it belongs to, replace instructions it shows were wrong, and drop what is now redundant. Never add a "lessons learned" list at the end.
- Keep the frontmatter (between the --- lines) exactly as it is, with the same name and description.
- Keep everything that still holds. Stay about as long as the file was; grow only by what the lessons need.
- Only take a lesson that is about what this skill covers. If none is, answer changed false and give the file back as it is.
- note: one line on what you changed.`

// Revise asks the small model for a rewrite of a skill's live text from the cases; changed is false
// when none of the cases is about what it covers.
func Revise(ctx context.Context, ask *smallmodel.Asker, name, live string, cases []protocol.LearnCase) (text, note string, changed bool, err error) {
	var b strings.Builder
	fmt.Fprintf(&b, "Live SKILL.md of %s:\n<<<\n%s\n>>>\n\nRecent mistakes:\n", name, live)
	for i, k := range cases {
		fmt.Fprintf(&b, "\n%d. Goal: %s\n   Lesson: %s\n   What was said: %s\n", i+1, Cut(oneLine(k.Goal), 300), k.Lesson, Cut(oneLine(k.Report), 800))
	}
	var out struct {
		Changed bool
		Skill   string
		Note    string
	}
	if err := ask.Ask(ctx, reviseSystem, b.String(), reviseSchema, &out); err != nil {
		return "", "", false, err
	}
	if !out.Changed || strings.TrimSpace(out.Skill) == strings.TrimSpace(live) {
		return live, "", false, nil
	}
	text = keepFrontmatter(live, out.Skill)
	if len(text) > MaxSkill || len(text) > 2*len(live)+4000 {
		return "", "", false, errors.New("the rewrite came back far longer than the skill, so it was left out")
	}
	return text, Cut(oneLine(out.Note), 200), true, nil
}

// keepFrontmatter puts the live file's frontmatter back on a rewrite that lost or changed it.
func keepFrontmatter(live, rewrite string) string {
	head, _ := split(live)
	_, body := split(rewrite)
	if head == "" {
		return strings.TrimSpace(rewrite) + "\n"
	}
	return head + "\n" + strings.TrimLeft(body, "\n")
}

// split is a SKILL.md's frontmatter (with its --- lines) and the rest.
func split(s string) (head, body string) {
	t := strings.TrimLeft(s, "\ufeff \n")
	if !strings.HasPrefix(t, "---") {
		return "", s
	}
	end := strings.Index(t[3:], "\n---")
	if end < 0 {
		return "", s
	}
	cut := 3 + end + len("\n---")
	if nl := strings.IndexByte(t[cut:], '\n'); nl >= 0 {
		cut += nl
	} else {
		cut = len(t)
	}
	return t[:cut], t[cut:]
}

// ---- Judging a rewrite ----------------------------------------------------------------------

const judgeSchema = `{"type":"object","properties":{"better":{"type":"string","enum":["A","B","same"]},"why":{"type":"string","maxLength":240}},"required":["better","why"],"additionalProperties":false}`

const judgeSystem = `You compare two versions of a SKILL.md (instructions coding agents read before they work) against one real mistake an agent made. Decide which version, followed faithfully, would more likely have prevented that mistake without making the agent worse at the rest of its job. Answer A, B, or same when neither would, or both equally. why: one line.`

// Judge sets a candidate against the live text on each case, in both orders over the cases (A is the
// candidate on even ones) so a judge that favours a side doesn't decide it, a few at a time.
func Judge(ctx context.Context, ask *smallmodel.Asker, live, candidate string, cases []protocol.LearnCase, now time.Time) (protocol.LearnEval, error) {
	e := protocol.LearnEval{At: float64(now.UnixMilli()), Notes: []string{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	gate := make(chan struct{}, 3)
	var asked, failed int
	for i, k := range cases {
		wg.Add(1)
		go func() {
			defer wg.Done()
			gate <- struct{}{}
			defer func() { <-gate }()
			a, b := candidate, live
			if i%2 == 1 {
				a, b = live, candidate
			}
			input := fmt.Sprintf("The mistake:\nGoal: %s\nLesson: %s\nWhat was said: %s\n\nVersion A:\n<<<\n%s\n>>>\n\nVersion B:\n<<<\n%s\n>>>", Cut(oneLine(k.Goal), 300), k.Lesson, Cut(oneLine(k.Report), 800), a, b)
			var out struct{ Better, Why string }
			err := ask.Ask(ctx, judgeSystem, input, judgeSchema, &out)
			mu.Lock()
			defer mu.Unlock()
			asked++
			if err != nil {
				failed++
				return
			}
			candidateWon := (out.Better == "A") == (i%2 == 0)
			switch {
			case out.Better == "same":
				e.Ties++
			case candidateWon:
				e.Wins++
			default:
				e.Losses++
			}
			if len(e.Notes) < 6 && out.Why != "" {
				who := map[bool]string{true: "rewrite", false: "live"}[candidateWon]
				if out.Better == "same" {
					who = "same"
				}
				e.Notes = append(e.Notes, fmt.Sprintf("%s: %s", who, Cut(oneLine(out.Why), 200)))
			}
		}()
	}
	wg.Wait()
	e.Cases = e.Wins + e.Losses + e.Ties
	if e.Cases == 0 {
		return e, fmt.Errorf("the judge didn't answer on any of the %d cases", asked)
	}
	switch {
	case e.Wins > e.Losses:
		e.Verdict = "better"
	case e.Losses > e.Wins:
		e.Verdict = "worse"
	default:
		e.Verdict = "same"
	}
	return e, nil
}
