// Package smallmodel asks a small model one question through the `claude` CLI and gets JSON back
// that fits a schema: the office's own helper for drafting a roster, revising a skill and judging
// an eval. It runs with no tools, no settings, no MCP servers and no saved session, in a neutral
// folder, so nothing of the project leaks into it but what it is given.
package smallmodel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Asker asks; a nil Asker or one without a claude never answers.
type Asker struct {
	Claude string
	Env    []string
	// Model is the model alias to use ("haiku" when empty).
	Model   string
	Timeout time.Duration
	// Run replaces running the CLI, for tests: it gets the system prompt and the input.
	Run func(system, input, schema string) ([]byte, error)
}

// ErrUnavailable is an Asker with no claude to run.
var ErrUnavailable = errors.New("no claude CLI to ask")

var fence = regexp.MustCompile("(?m)^```(?:json)?\\s*$")

// Ask asks and decodes the answer into out.
func (a *Asker) Ask(ctx context.Context, system, input, schema string, out any) error {
	if a == nil || (a.Claude == "" && a.Run == nil) {
		return ErrUnavailable
	}
	var raw []byte
	var err error
	if a.Run != nil {
		raw, err = a.Run(system, input, schema)
		if err != nil {
			return err
		}
		return json.Unmarshal(raw, out)
	}
	timeout := a.Timeout
	if timeout == 0 {
		timeout = 90 * time.Second
	}
	model := a.Model
	if model == "" {
		model = "haiku"
	}
	c, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(c, a.Claude, "-p", "--model", model, "--output-format", "json", "--json-schema", schema,
		"--system-prompt", system, "--tools", "", "--setting-sources", "", "--strict-mcp-config",
		"--disable-slash-commands", "--no-session-persistence")
	cmd.Dir = os.TempDir()
	cmd.Env = append(append([]string{}, a.Env...), "MAX_THINKING_TOKENS=0")
	cmd.Stdin = strings.NewReader(input)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err = cmd.Run(); err != nil {
		return err
	}
	return Decode(stdout.Bytes(), out)
}

// Decode takes the structured answer out of the CLI's JSON output.
func Decode(output []byte, out any) error {
	var res struct {
		IsError          bool            `json:"is_error"`
		StructuredOutput json.RawMessage `json:"structured_output"`
		Result           *string         `json:"result"`
	}
	if err := json.Unmarshal(output, &res); err != nil {
		return err
	}
	if res.IsError {
		return errors.New("the model refused or failed")
	}
	raw := res.StructuredOutput
	if len(raw) == 0 || string(raw) == "null" {
		if res.Result == nil {
			return errors.New("no answer")
		}
		raw = []byte(fence.ReplaceAllString(*res.Result, ""))
	}
	return json.Unmarshal(raw, out)
}
