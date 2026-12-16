package squeeze

import (
	"regexp"
	"strings"
	"sync"
)

// Command is the name of the office's command a worker runs a command through: a script of that
// name is in every worker's PATH (providers.WriteOfficeCommands).
const Command = "squeeze"

var (
	cdPrefix = regexp.MustCompile(`^cd\s+("[^"$` + "`" + `\\]*"|'[^']*'|[^\s"'$` + "`" + `\\;&|<>()]+)\s*&&\s*`)
	envVar   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=\S*\s+`)
	// A format a program will read: never cut that.
	asked = regexp.MustCompile(`(^|\s)--?(json|format|porcelain|reporter)(=|\s|$)`)

	loaded struct {
		once    sync.Once
		filters []*Filter
		err     error
	}
)

// Filters is the office's built-in filters, read once.
func Filters() ([]*Filter, error) {
	loaded.once.Do(func() { loaded.filters, loaded.err = Builtin() })
	return loaded.filters, loaded.err
}

// Rewrite is command run through squeeze, or "" to leave it as it is. Only a plain command (with
// at most a `cd dir &&` before it) a filter is for is rewritten: anything with a pipe, a redirect,
// a list or a subshell might hand its output to something other than the agent, and a command
// asked for a format (--json, --format…) is read by a program.
func Rewrite(command string) string {
	command = strings.TrimSpace(command)
	prefix := cdPrefix.FindString(command)
	rest := command[len(prefix):]
	if rest == "" || !plain(rest) || asked.MatchString(rest) {
		return ""
	}
	bare := rest
	for {
		m := envVar.FindString(bare)
		if m == "" {
			break
		}
		bare = bare[len(m):]
	}
	if bare == "" || strings.HasPrefix(bare, Command+" ") || strings.HasPrefix(bare, "agent-office ") {
		return ""
	}
	filters, err := Filters()
	if err != nil || Find(filters, bare) == nil {
		return ""
	}
	return prefix + Command + " " + rest
}

// plain: s is one simple command, as far as a shell sees it: nothing outside quotes that pipes,
// redirects, chains, backgrounds, groups or substitutes.
func plain(s string) bool {
	var quote rune
	escaped := false
	for _, r := range s {
		switch {
		case escaped:
			escaped = false
		case quote == '\'':
			if r == '\'' {
				quote = 0
			}
		case r == '\\':
			escaped = true
		case quote == '"':
			if r == '"' {
				quote = 0
			} else if r == '`' || r == '$' {
				return false
			}
		case r == '\'' || r == '"':
			quote = r
		case strings.ContainsRune("|&;<>()`$\n\r{}*?[~#", r):
			return false
		}
	}
	return quote == 0 && !escaped
}
