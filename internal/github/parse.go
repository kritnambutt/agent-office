package github

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// What gh prints is read loosely, as the Node office does: a field that's missing or null reads as
// its default.

type obj = map[string]any

func asObj(v any) obj {
	o, _ := v.(obj)
	return o
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

// str is JavaScript's String(v ?? def).
func str(v any, def string) string {
	switch x := v.(type) {
	case nil:
		return def
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// strOr is v when it's a string, else def (a field that "?? ”" in Node, and is always a string when there).
func strOr(v any, def string) string {
	if s, ok := v.(string); ok {
		return s
	}
	if v == nil {
		return def
	}
	return str(v, def)
}

func num(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err == nil {
			return f
		}
	case bool:
		if x {
			return 1
		}
	}
	return 0
}

func login(v any) (string, bool) {
	o := asObj(v)
	if o == nil {
		return "", false
	}
	if l, ok := o["login"]; ok && l != nil {
		return str(l, ""), true
	}
	return "", false
}

func ptr[T any](v T) *T { return &v }

// cut is JavaScript's s.slice(0, n): n UTF-16 units, never splitting a character.
func cut(s string, n int) string {
	units := 0
	for i, r := range s {
		w := utf16.RuneLen(r)
		if w < 0 {
			w = 1
		}
		if units+w > n {
			return s[:i]
		}
		units += w
	}
	return s
}

func labelsOf(raw any) []protocol.GhLabel {
	out := []protocol.GhLabel{}
	for _, l := range asList(raw) {
		o := asObj(l)
		color := "888888"
		if c, ok := o["color"]; ok && c != nil {
			color = str(c, "")
		}
		out = append(out, protocol.GhLabel{Name: str(o["name"], "undefined"), Color: "#" + color})
	}
	return out
}

var failed = []string{"FAILURE", "ERROR", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED"}

// checksOf sums up a PR's statusCheckRollup for its card.
func checksOf(rollup any) string {
	list := asList(rollup)
	if len(list) == 0 {
		return "none"
	}
	pending := false
	for _, c := range list {
		o := asObj(c)
		concl := strings.ToUpper(str(first(o["conclusion"], o["state"]), ""))
		status := strings.ToUpper(str(o["status"], ""))
		if slices.Contains(failed, concl) {
			return "fail"
		}
		if status != "" && status != "COMPLETED" {
			pending = true
		}
		if concl == "PENDING" || concl == "EXPECTED" {
			pending = true
		}
	}
	if pending {
		return "pending"
	}
	return "pass"
}

// first is a ?? b.
func first(a, b any) any {
	if a != nil {
		return a
	}
	return b
}

// Check is one of a PR's checks, in its window.
type Check struct {
	Name  string  `json:"name"`
	State string  `json:"state"`
	URL   *string `json:"url,omitzero"`
}

var failedCheck = append(slices.Clone(failed), "STARTUP_FAILURE")

func checkOf(o obj) Check {
	concl := strings.ToUpper(str(first(o["conclusion"], o["state"]), ""))
	status := strings.ToUpper(str(o["status"], ""))
	state := "pass"
	switch {
	case slices.Contains(failedCheck, concl):
		state = "fail"
	case (status != "" && status != "COMPLETED") || concl == "" || concl == "PENDING" || concl == "EXPECTED":
		state = "pending"
	case concl == "SKIPPED" || concl == "NEUTRAL" || concl == "STALE":
		state = "skip"
	}
	name := str(first(o["name"], o["context"]), "check")
	if wf := o["workflowName"]; wf != nil && wf != "" && wf != false {
		name = str(wf, "") + " / " + name
	}
	c := Check{Name: name, State: state}
	if u := first(o["detailsUrl"], o["targetUrl"]); u != nil {
		c.URL = ptr(str(u, ""))
	}
	return c
}

func commentsOf(raw any) []protocol.GhComment {
	out := []protocol.GhComment{}
	for _, c := range asList(raw) {
		o := asObj(c)
		author, ok := login(o["author"])
		if !ok {
			author = "ghost"
		}
		gc := protocol.GhComment{
			Id:        str(o["id"], "undefined"),
			Author:    author,
			Body:      str(o["body"], ""),
			CreatedAt: str(first(o["createdAt"], o["submittedAt"]), ""),
		}
		if u, ok := o["url"].(string); ok {
			gc.Url = ptr(u)
		}
		if s, ok := o["state"].(string); ok {
			gc.State = ptr(s)
		}
		out = append(out, gc)
	}
	return out
}

func issueOf(o obj) protocol.GhIssue {
	author, _ := login(o["author"])
	assignees := []string{}
	for _, a := range asList(o["assignees"]) {
		l, _ := login(a)
		assignees = append(assignees, l)
	}
	comments := num(o["comments"])
	if l, ok := o["comments"].([]any); ok {
		comments = float64(len(l))
	}
	return protocol.GhIssue{
		Number:    num(o["number"]),
		Title:     strOr(o["title"], ""),
		State:     strOr(o["state"], ""),
		Url:       strOr(o["url"], ""),
		Author:    author,
		Labels:    labelsOf(o["labels"]),
		Assignees: assignees,
		CreatedAt: strOr(o["createdAt"], ""),
		UpdatedAt: strOr(o["updatedAt"], ""),
		Body:      cut(str(o["body"], ""), 4000),
		Comments:  comments,
	}
}

func pullOf(o obj, repo string) protocol.GhPull {
	author, _ := login(o["author"])
	url, _ := o["url"].(string)
	if url == "" && repo != "" {
		url = fmt.Sprintf("https://github.com/%s/pull/%s", repo, str(o["number"], ""))
	}
	p := protocol.GhPull{
		Number:         num(o["number"]),
		Title:          strOr(o["title"], ""),
		State:          strOr(o["state"], ""),
		IsDraft:        truthy(o["isDraft"]),
		Url:            url,
		Author:         author,
		Labels:         labelsOf(o["labels"]),
		ReviewDecision: strOr(o["reviewDecision"], ""),
		HeadRefName:    strOr(o["headRefName"], ""),
		BaseRefName:    strOr(o["baseRefName"], ""),
		CreatedAt:      strOr(o["createdAt"], ""),
		UpdatedAt:      strOr(first(o["updatedAt"], o["createdAt"]), ""),
		Additions:      num(o["additions"]),
		Deletions:      num(o["deletions"]),
		Checks:         checksOf(o["statusCheckRollup"]),
		Body:           cut(str(o["body"], ""), 4000),
		Closes:         []float64{},
	}
	if oid, ok := o["headRefOid"].(string); ok {
		p.HeadRefOid = ptr(oid)
	}
	if m, ok := o["mergeable"].(string); ok && m != "" {
		p.Mergeable = ptr(m)
	}
	for _, r := range asList(o["closingIssuesReferences"]) {
		n := num(asObj(r)["number"])
		if n > 0 && n == float64(int64(n)) {
			p.Closes = append(p.Closes, n)
		}
	}
	return p
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case float64:
		return x != 0
	}
	return true
}

func parseList(out string) ([]obj, error) {
	var raw []any
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		return nil, err
	}
	list := make([]obj, 0, len(raw))
	for _, r := range raw {
		list = append(list, asObj(r))
	}
	return list, nil
}

// lines reads gh's --jq output: a JSON value a line.
func lines(out string) ([]obj, error) {
	var list []obj
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		var o obj
		if err := json.Unmarshal([]byte(l), &o); err != nil {
			return nil, err
		}
		list = append(list, o)
	}
	return list, nil
}
