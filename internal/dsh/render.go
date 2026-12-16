// Package dsh is DeepSeek Harness as a provider, over ACP (src/server/dsh.ts, and
// docs/dsh-acp-integration.md).
//
// dsh has no interactive terminal: its ACP profile speaks newline-delimited JSON-RPC over stdio
// instead. A DSH worker therefore keeps the office's own copy of a terminal, but nothing is mirrored
// into it: committed assistant messages, thoughts, tool calls and permission prompts are drawn into
// it here, as ANSI lines. The renderer is pure; Session owns the wire.
package dsh

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/kritnambutt/agent-office/internal/actions"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

const (
	// ProfileDefault is the DSH profile a worker boots unless --dsh-profile says otherwise.
	ProfileDefault = "acp"
	// SessionsDir is where a floor keeps the sessions the office lists and resumes.
	SessionsDir = "dsh-sessions"
	// PatchFile is the overlay that points DSH at SessionsDir.
	PatchFile = "dsh-patch.yml"
)

const (
	esc       = "\x1b["
	reset     = esc + "0m"
	bold      = esc + "1m"
	italic    = esc + "3m"
	underline = esc + "4m"
)

func fg(hex string) string {
	n, _ := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	return fmt.Sprintf("%s38;2;%d;%d;%dm", esc, (n>>16)&255, (n>>8)&255, n&255)
}

func bg(hex string) string {
	n, _ := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	return fmt.Sprintf("%s48;2;%d;%d;%dm", esc, (n>>16)&255, (n>>8)&255, n&255)
}

// DeepSeek Harness's own design tokens (its dark theme), carried into ANSI, so the transcript and
// the harness's web chat agree.
var (
	cText      = fg("#F9FAFB") // assistant prose
	cSecondary = fg("#CFD3D6") // a tool's title
	cMuted     = fg("#ADB2B8") // reasoning, tool summaries, captions
	cFaint     = fg("#81858C") // the dot between a tool's title and its summary
	cBrand     = fg("#7AAAFF") // notices and the person's own line
	cWarn      = fg("#F59E0B")
	cWarnEdge  = fg("#F7AD31")
	cBad       = fg("#F25A5A")
	cCode      = fg("#E1E5EE")
	cInlineBg  = bg("#292929")
	cBlockBg   = bg("#1B1B1C")
	cFaintBg   = fg("#81858C") // a fenced block's gutter
)

const (
	thoughtRule = "│"
	toolElbow   = "└"
)

// Bounds on everything read off the wire, so a chatty or hostile agent can't grow a terminal.
const (
	maxText            = 4000
	maxLine            = 2000
	maxFrame           = 4_000_000
	maxTyped           = 20_000
	maxOptions         = 20
	maxToolOutputLines = 8
)

func bounded(text string, max int) string {
	if units(text) > max {
		return cut(text, max) + "…"
	}
	return text
}

var spaceRun = regexp.MustCompile(`[` + jsSpace + `]+`)

func oneLine(text string, max int) string {
	flat := trim(spaceRun.ReplaceAllString(text, " "))
	if units(flat) > max {
		return cut(flat, max) + "…"
	}
	return flat
}

// ---------------------------------------------------------------------------
// Permission requests

// Option is one choice a permission request offers.
type Option struct {
	ID   string
	Name string
	Kind string
	// Once: a one-shot choice.
	Once bool
}

// PermissionOptions are the choices a permission request offers, read defensively off the wire.
func PermissionOptions(params any) []Option {
	var raw []any
	if p := rec(params); p != nil {
		raw, _ = p.at("options").([]any)
	}
	options := []Option{}
	for _, entry := range raw {
		if len(options) >= maxOptions {
			break
		}
		e := rec(entry)
		if e == nil {
			continue
		}
		id := str(e.at("optionId"))
		if id == "" {
			continue
		}
		kind := str(e.at("kind"))
		if kind == "" {
			kind = "other"
		}
		name := str(e.at("name"))
		if name == "" {
			name = id
		}
		options = append(options, Option{ID: id, Name: oneLine(name, 120), Kind: kind, Once: strings.Contains(kind, "once")})
	}
	return options
}

var digits = regexp.MustCompile(`^[0-9]+$`)

// PermissionChoice is what a typed line means while a permission prompt is open: an option, or nil.
func PermissionChoice(line string, options []Option) *Option {
	text := trim(line)
	if text == "" {
		return nil
	}
	if digits.MatchString(text) {
		n, _ := strconv.ParseFloat(text, 64)
		if n >= 1 && n <= float64(len(options)) {
			return &options[int(n)-1]
		}
		return nil
	}
	for i := range options {
		if options[i].ID == text {
			return &options[i]
		}
	}
	for i := range options {
		if strings.ToLower(options[i].Name) == strings.ToLower(text) {
			return &options[i]
		}
	}
	return nil
}

// notice is a one-line notice from the office itself, rather than from the model.
func notice(kind, text string) string {
	glyph, paint := "◆", cBrand
	switch kind {
	case "bad":
		glyph, paint = "✖", cBad
	case "warn":
		glyph, paint = "▲", cWarn
	case "quiet":
		glyph, paint = "·", cMuted
	}
	return paint + glyph + reset + " " + paint + escapeText(text) + reset + "\r\n"
}

var rejectKind = regexp.MustCompile(`reject|cancel|deny`)
var allowKind = regexp.MustCompile(`allow|approve|accept`)

// RenderPermission is the prompted lines for an outstanding permission request. remembered is what
// the tool call's own row said it would do, for a request that carries only the call's id.
func RenderPermission(params any, options []Option, remembered string) string {
	toolCall := rec(rec(params).at("toolCall"))
	// The approval card names the tool the way the harness does, and shows what it will run under
	// it, in full: what is being approved must never be cut off or left to the model's own words.
	label := str(toolCall.at("title"))
	if label == "" {
		label = str(toolCall.at("name"))
	}
	detail := ""
	if in := rec(toolCall.at("rawInput")); in != nil {
		detail = toolSummary(in, detailKeys)
	}
	if detail == "" {
		detail = remembered
	}
	what := "A tool call requests privileged execution"
	if label != "" {
		what = "Tool " + escapeText(oneLine(label, 120)) + " requests privileged execution"
	}
	var b strings.Builder
	b.WriteString("\r\n" + cWarn + bold + "  ▲ Waiting for approval" + reset + " " + cSecondary + what + reset + "\r\n")
	if detail != "" && detail != label {
		b.WriteString("    " + cCode + escapeText(oneLine(detail, maxText)) + reset + "\r\n")
	}
	width := 0
	for _, o := range options {
		width = max(width, units(o.Name))
	}
	for i, o := range options {
		// The card paints reject in the error color and allow in the warning's own; so does this.
		paint := cWarnEdge
		if rejectKind.MatchString(o.Kind) {
			paint = cBad
		}
		name := o.Name + strings.Repeat(" ", width-units(o.Name))
		fmt.Fprintf(&b, "  %s%s%d%s%s)%s %s%s%s  %s%s%s\r\n", paint, bold, i+1, reset, cFaint, reset, cSecondary, escapeText(name), reset, cFaint, escapeText(o.Kind), reset)
	}
	hint := "Type a number to choose, or Esc to reject."
	if allowOption(options) != nil {
		hint = "Enter allows once, Esc rejects, or type a number for another choice."
	}
	b.WriteString("  " + cMuted + hint + reset + "\r\n")
	return b.String()
}

// allowOption is the choice the harness's Enter key means: allow once, and only that. A request
// with no one-shot allow needs a number typed, so a stray Enter never grants more than one call.
func allowOption(options []Option) *Option {
	for i := range options {
		if options[i].Once && allowKind.MatchString(options[i].Kind) {
			return &options[i]
		}
	}
	return nil
}

// rejectOption is the choice its Escape key means: reject, if the tool offers one.
func rejectOption(options []Option) *Option {
	for i := range options {
		if rejectKind.MatchString(options[i].Kind) {
			return &options[i]
		}
	}
	return nil
}

// detailKeys are what a tool call will act on, most specific first: the approval card shows this,
// not the model's description of it.
var detailKeys = []string{"command", "path", "file_path", "query", "pattern", "url", "description"}

var webish = regexp.MustCompile(`web|fetch|http|url|brows`)

// ToolKindAction maps an ACP ToolKind to the office's action. Kinds are semantic, so they are
// trusted ahead of the tool's name; a call with no usable kind falls back to the name.
func ToolKindAction(kind, name, title, rawInput any) string {
	switch k := str(kind); k {
	case "read":
		return "read"
	case "edit", "delete", "move":
		return "edit"
	case "fetch":
		return "web"
	case "execute":
		if command := str(rec(rawInput).at("command")); command != "" {
			return actions.Command(command)
		}
		return ""
	case "search":
		// A code search reads; a web search browses. The title is where the difference shows.
		if webish.MatchString(strings.ToLower(str(title) + " " + str(name))) {
			return "web"
		}
		return "read"
	case "":
		tool := name
		if tool == nil {
			tool = title
		}
		return actions.Tool(tool, objInput{rec(rawInput)})
	}
	return "" // think, switch_mode, other: plain typing
}

// objInput lets actions read a tool's arguments.
type objInput struct{ o *Obj }

func (i objInput) Get(key string) (any, bool) { return i.o.Get(key) }

// Usage maps ACP's usage_update (context occupancy and, maybe, a cumulative cost) onto the office's
// Usage: context tokens as input with an authoritative total, and cost only when the agent says.
func Usage(update any) *protocol.Usage {
	u := rec(update)
	used, ok1 := num(u.at("used"))
	size, ok2 := num(u.at("size"))
	if !ok1 || !ok2 {
		return nil
	}
	cost, costKnown := num(rec(u.at("cost")).at("amount"))
	round := func(f float64) float64 { return math.Max(0, math.Floor(f+0.5)) }
	zero, f := 0.0, false
	total, ctx := round(used), round(size)
	out := &protocol.Usage{Input: total, Reasoning: &zero, CostKnown: &costKnown, CallsKnown: &f, TotalTokens: &total, ContextSize: &ctx}
	if costKnown {
		out.Cost = math.Max(0, cost)
	}
	return out
}

// ---------------------------------------------------------------------------
// The renderer

// Rendered is what one update draws and means.
type Rendered struct {
	// Text is ANSI for the worker's terminal ("" when the update isn't worth a line).
	Text string
	// Action is what the worker should act out now, "" for no change.
	Action string
	// Failed: a tool call failed.
	Failed bool
	Usage  *protocol.Usage
}

// Renderer draws committed ACP updates as terminal lines, in the harness's own visual language.
// Text is buffered by line rather than written as it streams, so markdown is formatted whole, a
// span never splits across chunks, and every line ends CRLF.
type Renderer struct {
	mode      string // "", "text" or "thought"
	buffer    string
	fence     bool
	tools     map[string]toolRow
	toolCalls int
}

// ToolDetail is what tool call id said it would act on, for the approval card.
func (r *Renderer) ToolDetail(id string) string {
	if id == "" {
		return ""
	}
	return r.tools[id].detail
}

// EndTurn closes the turn: flush what's left, close an open code fence, and report the turn the way
// the chat's process row does ("Worked · 3 tool calls"). outcome is Worked, Stopped or Failed.
func (r *Renderer) EndTurn(outcome string) string {
	var out []string
	r.flush(&out, true)
	r.closeFence(&out)
	r.mode = ""
	calls := r.toolCalls
	r.toolCalls = 0
	paint := cMuted
	switch outcome {
	case "Failed":
		paint = cBad
	case "Stopped":
		paint = cWarn
	}
	count := ""
	if calls > 0 {
		count = fmt.Sprintf(" · %d tool call", calls)
		if calls != 1 {
			count += "s"
		}
	}
	out = append(out, paint+"  "+outcome+count+reset+"\r\n")
	return strings.Join(out, "")
}

// Render draws one session/update.
func (r *Renderer) Render(update any) Rendered {
	u := rec(update)
	if u == nil {
		return Rendered{}
	}
	var out []string
	switch kind := str(u.at("sessionUpdate")); kind {
	case "agent_message_chunk", "agent_thought_chunk":
		text := str(rec(u.at("content")).at("text"))
		if text == "" {
			return Rendered{}
		}
		mode := "text"
		if kind == "agent_thought_chunk" {
			mode = "thought"
		}
		r.write(&out, mode, text)
		return Rendered{Text: strings.Join(out, "")}

	case "tool_call":
		r.closeFence(&out)
		r.flush(&out, true)
		id := str(u.at("toolCallId"))
		row := newToolRow(u, nil)
		if id != "" {
			r.remember(id, row)
		}
		r.toolCalls++
		out = append(out, row.line())
		return Rendered{Text: strings.Join(out, ""), Action: ToolKindAction(u.at("kind"), u.at("name"), u.at("title"), u.at("rawInput"))}

	case "tool_call_update":
		id := str(u.at("toolCallId"))
		var remembered *toolRow
		if old, ok := r.tools[id]; id != "" && ok {
			remembered = &old
		}
		row := newToolRow(u, remembered)
		if id != "" {
			r.remember(id, row)
		}
		if str(u.at("status")) == "failed" {
			r.closeFence(&out)
			r.flush(&out, true)
			why := ""
			if w := toolError(u); w != "" {
				why = " " + cFaint + "·" + reset + " " + cMuted + escapeText(w) + reset
			}
			out = append(out, "  "+cFaint+toolElbow+reset+" "+cBad+escapeText(row.title)+" failed"+reset+why+"\r\n")
			out = append(out, toolOutput(u)...)
			return Rendered{Text: strings.Join(out, ""), Action: "failing", Failed: true}
		}
		// Completed: the harness leaves a finished tool call collapsed, with nothing to add.
		return Rendered{Action: ToolKindAction(u.at("kind"), u.at("name"), u.at("title"), u.at("rawInput"))}

	case "usage_update":
		return Rendered{Usage: Usage(u)}

	case "config_option_update":
		r.closeFence(&out)
		r.flush(&out, true)
		options, _ := u.at("configOptions").([]any)
		for _, o := range options {
			opt := rec(o)
			if opt == nil {
				continue
			}
			id := str(opt.at("id"))
			value := str(opt.at("currentValue"))
			if b, ok := opt.at("currentValue").(bool); ok && value == "" {
				value = strconv.FormatBool(b)
			}
			if id != "" && value != "" {
				out = append(out, "  "+cMuted+escapeText(id)+" "+cFaint+"→"+reset+" "+cMuted+escapeText(oneLine(value, 120))+reset+"\r\n")
			}
		}
		return Rendered{Text: strings.Join(out, "")}
	}
	// plan, current_mode, available_commands and anything newer: not part of this surface.
	return Rendered{}
}

func (r *Renderer) remember(id string, row toolRow) {
	if r.tools == nil {
		r.tools = map[string]toolRow{}
	}
	r.tools[id] = row
}

// write buffers streamed text for mode, flushing whole lines as they complete.
func (r *Renderer) write(out *[]string, mode, text string) {
	if r.mode != mode {
		wasThinking := r.mode == "thought"
		r.closeFence(out)
		r.flush(out, true)
		r.mode = mode
		// The chat introduces reasoning with a "Think" row; the answer starts clear of it.
		if mode == "thought" {
			*out = append(*out, cSecondary+"  ✻ Think"+reset+"\r\n")
		} else if wasThinking {
			*out = append(*out, "\r\n")
		}
	}
	r.buffer += text
	r.flush(out, false)
}

var crlf = regexp.MustCompile(`\r\n?`)

func (r *Renderer) flush(out *[]string, final bool) {
	// Model text is untrusted: keep newlines and tabs, and strip whole escape sequences before
	// anything else looks at the text, so no trace of one shows up as if the model had typed it.
	r.buffer = escapeText(crlf.ReplaceAllString(r.buffer, "\n"))
	for {
		nl := strings.IndexByte(r.buffer, '\n')
		if nl < 0 {
			break
		}
		line := r.buffer[:nl]
		r.buffer = r.buffer[nl+1:]
		*out = append(*out, r.line(line))
	}
	// A single line that never ends still has to show something before it's finished.
	if units(r.buffer) > 4000 {
		*out = append(*out, r.line(r.buffer))
		r.buffer = ""
	}
	if final && r.buffer != "" {
		*out = append(*out, r.line(r.buffer))
		r.buffer = ""
	}
}

// line is one complete line, styled for what it is: fenced code, reasoning, or the answer.
func (r *Renderer) line(raw string) string {
	text := trimEnd(strings.ReplaceAll(raw, "\t", "  "))
	probe := trim(text)
	if strings.HasPrefix(probe, "```") {
		opening := !r.fence
		r.fence = opening
		if opening {
			language := oneLine(probe[3:], 40)
			if language != "" {
				language = " " + cCode + cBlockBg + escapeText(language)
			}
			return "  " + cFaintBg + "┌─" + language + reset + "\r\n"
		}
		return "  " + cFaintBg + "└─" + reset + "\r\n"
	}
	if r.fence {
		return "  " + cBlockBg + cCode + escapeText(text) + reset + "\r\n"
	}
	if r.mode == "thought" {
		return cMuted + "  " + thoughtRule + " " + markdown(text, cMuted) + reset + "\r\n"
	}
	return markdown(text, cText) + reset + "\r\n"
}

func (r *Renderer) closeFence(out *[]string) {
	if !r.fence {
		return
	}
	r.fence = false
	*out = append(*out, "  "+cFaintBg+"└─"+reset+"\r\n")
}

// toolOutput is a failing tool's own output, tail first, so it says why without burying the turn.
func toolOutput(u *Obj) []string {
	text := contentText(u)
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = trimEnd(lines[i])
	}
	for len(lines) > 0 && trim(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	shown := lines[max(0, len(lines)-maxToolOutputLines):]
	omitted := len(lines) - len(shown)
	var out []string
	if omitted > 0 {
		s := ""
		if omitted != 1 {
			s = "s"
		}
		out = append(out, fmt.Sprintf("      %s… %d more line%s%s\r\n", cFaint, omitted, s, reset))
	}
	for _, l := range shown {
		out = append(out, "      "+cMuted+escapeText(oneLine(l, maxLine))+reset+"\r\n")
	}
	return out
}

// toolRow is one tool call as the chat draws it: a leading icon, a title, and a one-line summary.
type toolRow struct {
	icon, title, summary string
	// detail is what it acts on (the command, the path), for an approval that names only its id.
	detail string
}

type rowKind struct {
	name  *regexp.Regexp
	icon  string
	title string
	keys  []string
}

// toolRows mirror the harness's own tool rows, which it picks by the tool's wire name. The icons are
// glyphs standing in for the SVGs the chat draws.
var toolRows = []rowKind{
	{regexp.MustCompile(`^(pwsh|bash)$`), "❯", "Bash", []string{"description", "command"}},
	{regexp.MustCompile(`^run_code$`), "{ }", "Code", []string{"description"}},
	{regexp.MustCompile(`^read_image$`), "▤", "Read image", []string{"path", "file_path"}},
	{regexp.MustCompile(`^read$`), "▤", "Read", []string{"path", "file_path", "url"}},
	{regexp.MustCompile(`^web_fetch$`), "⇅", "Fetch", []string{"url"}},
	{regexp.MustCompile(`^web_search$`), "⌕", "Search", []string{"query", "url"}},
	{regexp.MustCompile(`^grep$`), "⌕", "Grep", []string{"pattern", "path"}},
	{regexp.MustCompile(`^glob$`), "⌕", "Glob", []string{"pattern", "path"}},
	{regexp.MustCompile(`^write$`), "✎", "Write", []string{"path", "file_path"}},
	{regexp.MustCompile(`^edit$`), "✎", "Edit", []string{"path", "file_path"}},
}

// kindRow is the row for a tool this office doesn't know, from its semantic kind.
func kindRow(kind string) rowKind {
	switch kind {
	case "read":
		return rowKind{icon: "▤", title: "Read", keys: []string{"path", "file_path"}}
	case "edit", "delete", "move":
		return rowKind{icon: "✎", title: "Edit", keys: []string{"path", "file_path"}}
	case "execute":
		return rowKind{icon: "❯", title: "Bash", keys: []string{"description", "command"}}
	case "search":
		return rowKind{icon: "⌕", title: "Search", keys: []string{"query", "pattern"}}
	case "fetch":
		return rowKind{icon: "⇅", title: "Fetch", keys: []string{"url"}}
	}
	return rowKind{icon: "✦", title: "Tool call"}
}

// toolSummary is the first of the summary keys the tool actually sent, else its first short string.
func toolSummary(input *Obj, keys []string) string {
	for _, k := range keys {
		if v := str(input.at(k)); v != "" {
			return v
		}
	}
	for _, v := range input.values() {
		if s, ok := v.(string); ok && trim(s) != "" && units(s) <= 160 {
			return s
		}
	}
	return ""
}

// newToolRow is the row for a tool call, keeping what was already shown when an update carries only
// its id.
func newToolRow(u *Obj, remembered *toolRow) toolRow {
	wireName := str(u.at("name"))
	if wireName == "" {
		wireName = str(u.at("title"))
	}
	wireName = strings.ToLower(wireName)
	var described *rowKind
	for i := range toolRows {
		if toolRows[i].name.MatchString(wireName) {
			described = &toolRows[i]
			break
		}
	}
	kind := str(u.at("kind"))
	if described == nil && (wireName != "" || kind != "") {
		k := kindRow(kind)
		described = &k
	}
	var icon, title string
	switch {
	case described != nil:
		icon, title = described.icon, described.title
	case remembered != nil:
		icon, title = remembered.icon, remembered.title
	default:
		k := kindRow("")
		icon, title = k.icon, k.title
	}
	input := rec(u.at("rawInput"))
	summary := ""
	if input != nil {
		var keys []string
		if described != nil {
			keys = described.keys
		}
		summary = toolSummary(input, keys)
	}
	if summary == "" && remembered != nil {
		summary = remembered.summary
	}
	detail := ""
	if input != nil {
		detail = toolSummary(input, detailKeys)
	}
	if detail == "" && remembered != nil {
		detail = remembered.detail
	}
	row := toolRow{icon: icon, title: title}
	if summary != "" {
		row.summary = oneLine(summary, 160)
	}
	if detail != "" {
		row.detail = bounded(detail, maxText)
	}
	return row
}

// line is a tool row: icon, title, then the harness's dot separator before the summary.
func (row toolRow) line() string {
	summary := ""
	if row.summary != "" {
		summary = " " + cFaint + "·" + reset + " " + cMuted + escapeText(row.summary) + reset
	}
	return "  " + cFaint + row.icon + reset + " " + cSecondary + escapeText(row.title) + reset + summary + "\r\n"
}

// toolError is why a tool failed, from its raw output or its content blocks.
func toolError(u *Obj) string {
	raw := u.at("rawOutput")
	if o := rec(raw); o != nil {
		message := str(o.at("message"))
		if message == "" {
			message = str(o.at("error"))
		}
		if message != "" {
			return oneLine(message, 200)
		}
	}
	if s, ok := raw.(string); ok && trim(s) != "" {
		return oneLine(s, 200)
	}
	if text := contentText(u); text != "" {
		return oneLine(text, 200)
	}
	return ""
}

// contentText is the text of a tool update's content blocks, in order.
func contentText(u *Obj) string {
	items, _ := u.at("content").([]any)
	var parts []string
	for _, item := range items {
		it := rec(item)
		if it == nil {
			continue
		}
		if direct := str(it.at("text")); direct != "" {
			parts = append(parts, direct)
			continue
		}
		if nested := str(rec(it.at("content")).at("text")); nested != "" {
			parts = append(parts, nested)
		}
	}
	return strings.Join(parts, "\n")
}

var (
	oscSeq    = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	csiSeq    = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	twoByte   = regexp.MustCompile(`\x1b[@-Z\\-_]`)
	controls  = regexp.MustCompile(`[\x00-\x08\x0b-\x1f\x7f-\x{9f}\x{202a}-\x{202e}\x{2066}-\x{2069}]`)
	ss3Seq    = regexp.MustCompile(`\x1bO[@-~]`)
	typedJunk = regexp.MustCompile(`[\x{80}-\x{9f}\x{202a}-\x{202e}\x{2066}-\x{2069}]`)
)

// escapeText drops control characters and whole escape sequences from text the harness sent, so it
// can't drive the terminal, and so the remains of a sequence never show up as if the model typed it.
func escapeText(text string) string {
	text = oscSeq.ReplaceAllString(text, "")
	text = csiSeq.ReplaceAllString(text, "")
	text = twoByte.ReplaceAllString(text, "")
	return controls.ReplaceAllString(text, "")
}

// TerminalSafe is text the office writes into a DSH terminal that didn't come through the renderer.
func TerminalSafe(text string) string { return escapeText(text) }

// ---------------------------------------------------------------------------
// Markdown, as far as a terminal can show it

var (
	notNL     = `[^\n\r\x{2028}\x{2029}]`
	heading   = regexp.MustCompile(`^[` + jsSpace + `]{0,3}(#{1,6})[` + jsSpace + `]+(` + notNL + `*)$`)
	quote     = regexp.MustCompile(`^[` + jsSpace + `]{0,3}>[` + jsSpace + `]?(` + notNL + `*)$`)
	bullet    = regexp.MustCompile(`^([` + jsSpace + `]*)[-*+][` + jsSpace + `]+(` + notNL + `*)$`)
	codeSpan  = regexp.MustCompile("`([^`]+)`")
	boldSpan  = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	starSpan  = regexp.MustCompile(`(^|[` + jsSpace + `(])\*([^*\n]+)\*`)
	underSpan = regexp.MustCompile(`(^|[` + jsSpace + `(])_([^_\n]+)_`)
	linkSpan  = regexp.MustCompile(`\[([^\][]{1,500})\]\(([^)` + jsSpace + `]+)\)`)
	held      = regexp.MustCompile("\x01([0-9]+)\x01")
)

// isRule is a markdown rule: up to three spaces, then three or more of one of - * _, with spaces
// between them allowed.
func isRule(text string) bool {
	rs := []rune(text)
	i := 0
	for i < len(rs) && i < 3 && isSpace(rs[i]) {
		i++
	}
	if i >= len(rs) || (rs[i] != '-' && rs[i] != '*' && rs[i] != '_') {
		return false
	}
	c, n := rs[i], 0
	for ; i < len(rs); i++ {
		switch {
		case rs[i] == c:
			n++
		case isSpace(rs[i]):
		default:
			return false
		}
	}
	return n >= 3
}

func markdown(text, base string) string {
	if m := heading.FindStringSubmatch(text); m != nil {
		return bold + underline + escapeText(m[2]) + reset + base
	}
	if isRule(text) {
		return cFaint + strings.Repeat("─", 24) + reset + base
	}
	if m := quote.FindStringSubmatch(text); m != nil {
		return cMuted + thoughtRule + " " + inline(m[1], cMuted) + reset
	}
	if m := bullet.FindStringSubmatch(text); m != nil {
		return m[1] + cFaint + "•" + reset + base + " " + inline(m[2], base)
	}
	return inline(text, base)
}

// inline draws inline spans, always falling back to the line's own color after each one. Every span
// is swapped for a placeholder before the next pattern runs, and the ANSI goes in at the end: the
// escapes contain "[", which the link pattern would otherwise match backwards into.
func inline(raw, base string) string {
	var painted []string
	hold := func(ansi string) string {
		painted = append(painted, ansi)
		return fmt.Sprintf("\x01%d\x01", len(painted)-1)
	}
	text := escapeText(raw)
	text = replace(codeSpan, text, func(m []string) string { return hold(cInlineBg + cCode + m[1] + reset + base) })
	text = replace(boldSpan, text, func(m []string) string { return hold(bold + m[1] + reset + base) })
	text = replace(starSpan, text, func(m []string) string { return m[1] + hold(italic+m[2]+reset+base) })
	text = replace(underSpan, text, func(m []string) string { return m[1] + hold(italic+m[2]+reset+base) })
	text = replace(linkSpan, text, func(m []string) string {
		if units(m[2]) > 2000 {
			return m[0]
		}
		return hold(underline + m[1] + reset + base + " " + cMuted + m[2] + reset + base)
	})
	return replace(held, text, func(m []string) string {
		i, err := strconv.Atoi(m[1])
		if err != nil || i >= len(painted) {
			return ""
		}
		return painted[i]
	})
}

// replace is String.prototype.replace with a global pattern and a function.
func replace(re *regexp.Regexp, s string, f func(m []string) string) string {
	var b strings.Builder
	last := 0
	for _, loc := range re.FindAllStringSubmatchIndex(s, -1) {
		b.WriteString(s[last:loc[0]])
		m := make([]string, len(loc)/2)
		for i := range m {
			if loc[2*i] >= 0 {
				m[i] = s[loc[2*i]:loc[2*i+1]]
			}
		}
		b.WriteString(f(m))
		last = loc[1]
	}
	b.WriteString(s[last:])
	return b.String()
}

// ---------------------------------------------------------------------------
// Configuration options

// ConfigValue is one choice a select configuration option advertises.
type ConfigValue struct {
	Value, Name string
}

// ConfigOptionValues are the choices a select option advertises, flattened across its groups.
func ConfigOptionValues(option any) []ConfigValue {
	opts, _ := rec(option).at("options").([]any)
	values := []ConfigValue{}
	add := func(entry any) {
		if v := str(rec(entry).at("value")); v != "" {
			values = append(values, ConfigValue{v, str(rec(entry).at("name"))})
		}
	}
	for _, entry := range opts {
		// Model options arrive grouped by provider: [{group, name, options: [...]}].
		if inner, ok := rec(entry).at("options").([]any); ok {
			for _, e := range inner {
				add(e)
			}
		} else {
			add(entry)
		}
	}
	return values
}

// routeModel is the model inside an advertised route value, which DSH writes as a JSON
// [provider, model] pair.
func routeModel(value string) (string, bool) {
	v, err := parse([]byte(value))
	if a, ok := v.([]any); err == nil && ok && len(a) > 0 {
		if s, ok := a[len(a)-1].(string); ok {
			return s, true
		}
	}
	return "", false
}

// ResolveConfigValue matches what someone typed against the live catalog: the exact value, the
// option's label, or the model inside a route tuple. Anything else goes through unchanged and the
// harness has the final say.
func ResolveConfigValue(input string, option any) string {
	wanted := trim(input)
	values := ConfigOptionValues(option)
	if len(values) == 0 {
		return wanted
	}
	for _, e := range values {
		if e.Value == wanted {
			return e.Value
		}
	}
	lower := strings.ToLower(wanted)
	for _, e := range values {
		if e.Name != "" && strings.ToLower(e.Name) == lower {
			return e.Value
		}
	}
	for _, e := range values {
		m, _ := routeModel(e.Value)
		if strings.ToLower(m) == lower {
			return e.Value
		}
	}
	return wanted
}

// Effort puts the office's effort levels on DSH's ladder (off, low, high, max).
func Effort(effort string) string {
	switch effort {
	case "low":
		return "low"
	case "xhigh", "max":
		return "max"
	}
	return "high" // medium and high: DSH's default balance
}

// ---------------------------------------------------------------------------
// Launch configuration

// SessionsRoot is where a floor's DSH sessions are kept.
func SessionsRoot(dataDir string) string { return filepath.Join(dataDir, SessionsDir) }

// Args is the dsh command line: the office's own --agent-args first, then the profile, then the
// patch overlays. A trailing --profile wins over anything before it.
func Args(profile string, patches, extra []string) []string {
	args := append([]string{}, extra...)
	args = append(args, "--profile", profile)
	for _, p := range patches {
		args = append(args, "--patch", p)
	}
	return args
}

// WritePatch writes the overlay that keeps a floor's DSH sessions under the office's own folder
// instead of ~/.dsh/sessions, so the office can list and resume exactly what it started.
func WritePatch(dataDir string) (string, error) {
	file := filepath.Join(dataDir, PatchFile)
	root := jsonString(SessionsRoot(dataDir))
	body := strings.Join([]string{
		"# Written by the office: keep DeepSeek Harness sessions in this checkout.",
		"- id: session-persistence-jsonl",
		"  config:",
		"    root: " + root,
		"",
	}, "\n")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		return "", err
	}
	return file, os.Chmod(file, 0o600)
}

// jsonString is s as JSON.stringify writes it: no HTML escapes, and line and paragraph separators
// left as they are.
func jsonString(s string) string {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(s)
	out := strings.TrimSuffix(b.String(), "\n")
	bs := string(rune(92)) + "u"
	return strings.NewReplacer(bs+"2028", string(rune(0x2028)), bs+"2029", string(rune(0x2029))).Replace(out)
}
