package workflow

// Stages: a workflow (or a run) whose roles go one stage after another, in the order they're
// listed, rather than plan, build, lead and verify. Roles next to each other with the same stage
// work at the same time; a verify stage checks the stage of work before it and can send it back;
// a role can talk with the person (ask) or wait for their OK (approve). Checked the same way for a
// saved workflow and for a run started from one.

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kritnambutt/hive-deck/internal/protocol"
)

// MaxStageRoles is how many roles one stage can have at once.
const MaxStageRoles = 4

// StagePart is what the stage check needs of a role: its name, its stage (as given, nil for
// none: then it's a stage of its own, named after the role) and its kind.
type StagePart struct {
	Role  string
	Stage *string
	Kind  protocol.RoleKind
	// Approve: the person approves its stage. Back: the earlier stage a NO goes back to.
	Approve bool
	Back    *string
}

// StageName is the stage a role belongs to.
func StageName(role string, stage *string) string {
	if stage != nil && strings.TrimSpace(*stage) != "" {
		return strings.TrimSpace(*stage)
	}
	return role
}

// ValidStage says whether s can name a stage: up to 40 characters on one line.
func ValidStage(s string) bool {
	s = strings.TrimSpace(s)
	return s != "" && utf8.RuneCountInString(s) <= 40 && !strings.ContainsFunc(s, unicode.IsControl)
}

// CheckStages says what's wrong with a stages roster, if anything: each stage's roles are next to
// each other, a stage either does the work or checks it, the first one does the work, and no stage
// is too big.
func CheckStages(parts []StagePart) string {
	seen := map[string]bool{}
	// work: whether each stage seen so far does the work, by its key.
	work := map[string]bool{}
	last, size, check := "", 0, false
	for i, r := range parts {
		if r.Stage != nil && !ValidStage(*r.Stage) {
			return "Name each stage with up to 40 characters."
		}
		if _, ok := phase[r.Kind]; !ok {
			return "Choose plan, build, lead or verify for " + r.Role + "."
		}
		name := StageName(r.Role, r.Stage)
		key := strings.ToLower(name)
		verify := r.Kind == protocol.RoleKindVerify
		if i == 0 || key != last {
			if seen[key] {
				return "Keep the roles of the stage " + name + " next to each other."
			}
			if i == 0 && verify {
				return "Start with a stage that does the work: a check needs something to check."
			}
			seen[key], last, size, check = true, key, 0, verify
			work[key] = !verify
		} else if verify != check {
			return "A stage either does the work or checks it: " + name + " does both."
		}
		if size++; size > MaxStageRoles {
			return "Give a stage at most 4 roles at once."
		}
		if r.Back != nil {
			to := strings.ToLower(strings.TrimSpace(*r.Back))
			switch {
			case !verify && !r.Approve:
				return "Only a check or a stage you approve can go back: " + r.Role + " does neither."
			case !seen[to] || to == key && verify:
				return r.Role + " can only go back to a stage before it."
			case !work[to]:
				return r.Role + " has to go back to a stage that does the work, not a check."
			}
		}
	}
	return ""
}
