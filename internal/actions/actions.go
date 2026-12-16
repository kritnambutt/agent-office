// Package actions is what a worker is doing, read off its latest tool call, so the office can act it
// out: flipping through papers while it reads, typing fast while it edits, leaning back while its
// tests run, a globe spinning over the desk while it's on the web (src/shared/actions.ts).
package actions

import (
	"regexp"
	"strings"
)

// FailsToDespair is how many test runs or builds fail in a row before a worker puts its head in its
// hands.
const FailsToDespair = 2

// Tool names, lowercased, across Claude Code, Codex and OpenCode.
var (
	readTools  = set("read", "read_file", "view", "view_file", "grep", "grep_files", "glob", "ls", "list", "list_dir", "list_files", "find", "codesearch", "search_files", "notebookread", "grep_search", "code_search", "list_directory", "view_file_outline", "view_code_item", "find_by_name")
	editTools  = set("edit", "multiedit", "write", "write_file", "create_file", "notebookedit", "apply_patch", "patch", "str_replace", "str_replace_editor", "str_replace_based_edit_tool", "write_to_file", "replace_file_content", "multi_replace_file_content", "edit_file")
	webTools   = set("websearch", "webfetch", "web_search", "web_fetch", "fetch", "browse", "search_web", "read_url_content", "open_browser_url")
	shellTools = set("bash", "shell", "exec_command", "local_shell", "run_command", "terminal")
)

func set(names ...string) map[string]bool {
	m := map[string]bool{}
	for _, n := range names {
		m[n] = true
	}
	return m
}

var (
	toolPrefix = regexp.MustCompile(`^.*[.:/]`)
	mcpWeb     = regexp.MustCompile(`web|fetch|brows|url|http`)
)

// Tool is the action for a tool call: tool is its name ("Bash", "read_file", "mcp__fetch__fetch")
// and input its arguments when the provider sends them, which is how a shell command gets told
// apart. "" is none. tool that isn't a string is none.
func Tool(tool any, input any) string {
	t, ok := tool.(string)
	if !ok {
		return ""
	}
	name := toolPrefix.ReplaceAllString(strings.ToLower(t), "")
	switch {
	case readTools[name]:
		return "read"
	case editTools[name]:
		return "edit"
	case webTools[name]:
		return "web"
	case strings.HasPrefix(name, "mcp__"):
		// An MCP server's own tools: mcp__<server>__<tool>.
		if mcpWeb.MatchString(name) {
			return "web"
		}
		return ""
	case shellTools[name]:
		if command, ok := field(input, "command").(string); ok {
			return Command(command)
		}
	}
	return ""
}

// field is input[key] for a JSON object input (a map, or anything with a Get), else nil.
func field(input any, key string) any {
	switch m := input.(type) {
	case map[string]any:
		return m[key]
	case interface{ Get(string) (any, bool) }:
		v, _ := m.Get(key)
		return v
	}
	return nil
}

var (
	// check runs tests, a build, a type check or a linter: the programs that always do, and the
	// subcommands that do.
	check = regexp.MustCompile(`^(?:tsc|vue-tsc|svelte-check|jest|vitest|mocha|ava|pytest|py\.test|tox|nox|rspec|phpunit|karma|mypy|pyright|eslint|make|cmake|ninja|gradlew?|mvnw?|xcodebuild|ctest|bazel|bazelisk|webpack|rollup|turbo|nx|sbt)$|^(?:go (?:test|build|vet)|cargo (?:test|build|check|clippy|nextest)|dotnet (?:test|build)|swift (?:test|build)|mix (?:test|compile)|zig (?:build|test)|deno (?:test|check)|bun test|(?:flutter|dart) test|playwright test|cypress run|ruff check|(?:next|vite|nuxt|astro|ng) build|rake (?:test|spec))\b`)
	// checkScript is a package.json script that tests or builds (`npm test`, `pnpm run build:web`).
	checkScript = regexp.MustCompile(`^(?:t|test|tests|build|check|lint|typecheck|type-check|tsc|compile|e2e|spec|verify|ci)(?:[:-]\S*)?$`)
	// read looks at code or history without changing it: the programs, and the subcommands.
	read    = regexp.MustCompile(`^(?:cat|bat|head|tail|less|more|grep|egrep|fgrep|rg|ag|ack|find|fd|ls|tree|wc|stat|file|du|jq|diff|nl|awk)$`)
	readSub = regexp.MustCompile(`^sed -n\b|^git(?: (?:-C \S+|--?[\w-]+(?:=\S+)?))* (?:log|show|diff|status|blame|grep|ls-files|shortlog)\b|^gh (?:issue|pr|repo|run) (?:view|list|diff)\b`)
	// prefix is leading FOO=bar assignments and the wrappers in front of the program that really runs.
	prefix   = regexp.MustCompile(`^(?:\w+=(?:'[^']*'|"[^"]*"|\S*)\s+|(?:sudo|time|nice|nohup|command|exec|env|npx|bunx|pnpx|caffeinate|xvfb-run)\s+|(?:bundle exec|poetry run|uv run|pipenv run|pdm run|pnpm exec|yarn exec|python3? -m)\s+|timeout\s+\S+\s+)`)
	parts    = regexp.MustCompile(`&&|\|\||[;|\n]`)
	moving   = regexp.MustCompile(`^(?:cd|pushd|export|source|set|\.)$`)
	opening  = regexp.MustCompile(`^[\s({]+`)
	dirPart  = regexp.MustCompile(`^.*[/\\]`)
	winExt   = regexp.MustCompile(`(?i)\.(?:cmd|exe|bat)$`)
	runtimes = regexp.MustCompile(`^(?:node|tsx|bun|deno)$`)
	pkgMgrs  = regexp.MustCompile(`^(?:npm|pnpm|yarn|bun)$`)
)

// Command is "test" for a command that runs tests or a build, "read" for one that only looks at
// things, else "".
func Command(command string) string {
	first := ""
	leading := true
	for _, part := range parts.Split(command, -1) {
		words := normalize(part)
		if len(words) == 0 {
			continue
		}
		if isCheck(words) {
			return "test"
		}
		// Moving around first (`cd app && grep …`) doesn't decide it; the first real command does.
		if !leading || moving.MatchString(words[0]) {
			continue
		}
		leading = false
		if read.MatchString(words[0]) || readSub.MatchString(strings.Join(words, " ")) {
			first = "read"
		}
	}
	return first
}

func normalize(part string) []string {
	s := strings.TrimSpace(opening.ReplaceAllString(part, ""))
	for prev := ""; prev != s; {
		prev = s
		s = prefix.ReplaceAllString(s, "")
	}
	words := strings.Fields(s)
	// ./node_modules/.bin/vitest, ./gradlew, jest.cmd: the program's own name.
	if len(words) > 0 {
		words[0] = winExt.ReplaceAllString(dirPart.ReplaceAllString(words[0], ""), "")
	}
	return words
}

func isCheck(words []string) bool {
	prog, rest := words[0], words[1:]
	next := ""
	if len(rest) > 0 {
		next = rest[0]
	}
	if check.MatchString(prog) || check.MatchString(prog+" "+next) {
		return true
	}
	if runtimes.MatchString(prog) {
		for _, w := range rest {
			if w == "--test" {
				return true
			}
		}
	}
	if pkgMgrs.MatchString(prog) {
		for _, w := range rest {
			if !strings.HasPrefix(w, "-") && w != "run" && w != "run-script" {
				return checkScript.MatchString(w)
			}
		}
	}
	return false
}

// failed are the summary lines test runners and compilers print when something failed, for a run
// whose exit code the agent piped away (`npm test 2>&1 | tail`). Only the summary formats, so a
// passing test that happens to be named "reports 3 errors" doesn't count.
var failed = []*regexp.Regexp{
	regexp.MustCompile(`(?m)^Tests:\s.*\b[1-9]\d* failed`),               // jest
	regexp.MustCompile(`(?m)^\s*(?:Test Files|Tests)\s+[1-9]\d* failed`), // vitest
	regexp.MustCompile(`(?m)^(?:#|ℹ) fail [1-9]`),                        // node --test
	regexp.MustCompile(`(?m)^=+ .*\b[1-9]\d* (?:failed|errors?)\b`),      // pytest
	regexp.MustCompile(`(?m)^\s+[1-9]\d* failing$`),                      // mocha
	regexp.MustCompile(`(?m)^[1-9]\d* examples?, [1-9]\d* failures?`),    // rspec
	regexp.MustCompile(`(?m)^(?:FAIL|--- FAIL)\b`),                       // go
	regexp.MustCompile(`(?m)^test result: FAILED`),                       // cargo
	regexp.MustCompile(`(?m)^error(?:\[E\d{4}\])?: `),                    // rustc
	regexp.MustCompile(`(?m)\berror TS\d{4}:|^Found [1-9]\d* errors?\b`), // tsc
	regexp.MustCompile(`(?m)^npm (?:ERR!|error) `),
	regexp.MustCompile(`(?m)^make: \*\*\*|\bBUILD FAILED\b`),
}

// OutputFailed says whether a command's output says a test run or build failed.
func OutputFailed(output string) bool {
	tail := output
	if units := len([]rune(output)); units > 8000 {
		tail = string([]rune(output)[units-8000:])
	}
	for _, re := range failed {
		if re.MatchString(tail) {
			return true
		}
	}
	return false
}
