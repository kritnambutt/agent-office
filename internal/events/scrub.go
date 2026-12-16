package events

import (
	"regexp"
)

// Redacted stands in for a secret the log won't keep.
const Redacted = "[redacted]"

// secretKey is a field whose value is a secret whatever it looks like.
var secretKey = regexp.MustCompile(`(?i)token|secret|passw(or)?d|passphrase|api[_\-]?key|access[_\-]?key|private[_\-]?key|authorization|cookie|credential`)

// secretValue is text that looks like a credential, wherever it turns up: in a command line, a
// file it writes, an error.
var secretValue = regexp.MustCompile(anyOf(
	`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(-----END [A-Z ]*PRIVATE KEY-----|$)`,
	`\b(sk|rk|pk)-(ant-|proj-|live-|test-)?[A-Za-z0-9_\-]{20,}`, // Anthropic, OpenAI, Stripe
	`\bgh[pousr]_[A-Za-z0-9]{30,}`,                              // GitHub tokens
	`\bgithub_pat_[A-Za-z0-9_]{30,}`,
	`\bglpat-[A-Za-z0-9_\-]{20,}`,                                     // GitLab
	`\bxox[abprs]-[A-Za-z0-9\-]{10,}`,                                 // Slack
	`\b(AKIA|ASIA)[0-9A-Z]{16}\b`,                                     // AWS access key ids
	`\bAIza[0-9A-Za-z_\-]{35}`,                                        // Google API keys
	`\beyJ[A-Za-z0-9_\-]{8,}\.eyJ[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]+`, // JWTs
	`(?i)\b(bearer|basic|token)\s+[A-Za-z0-9._~+/\-]{16,}=*`,
	`(?i)(://[^/\s:@]+:)[^@\s/]+@`, // a password in a URL
	`(?i)\b([A-Z0-9_]*(TOKEN|SECRET|PASSWORD|PASSWD|API_?KEY|ACCESS_KEY|PRIVATE_KEY)[A-Z0-9_]*\s*=\s*)("[^"]*"|'[^']*'|[^\s"']+)`,
))

func anyOf(parts ...string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += "|"
		}
		out += "(?:" + p + ")"
	}
	return out
}

// Scrub is v with every secret in it replaced: the values of fields named like one, and text
// that looks like one.
func Scrub(v any) any {
	switch t := v.(type) {
	case string:
		return scrubString(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			if secretKey.MatchString(k) && !empty(x) {
				out[k] = Redacted
			} else {
				out[k] = Scrub(x)
			}
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = Scrub(x)
		}
		return out
	}
	return v
}

// empty: nothing secret in it, so the field is kept (a count of tokens, a flag, an empty string).
func empty(v any) bool {
	switch t := v.(type) {
	case string:
		return t == ""
	case map[string]any:
		return len(t) == 0
	case []any:
		return len(t) == 0
	}
	return true
}

var urlPassword = regexp.MustCompile(`(?i)^(://[^/\s:@]+:)[^@\s/]+@$`)
var assignment = regexp.MustCompile(`(?i)^([A-Z0-9_]*(TOKEN|SECRET|PASSWORD|PASSWD|API_?KEY|ACCESS_KEY|PRIVATE_KEY)[A-Z0-9_]*\s*=\s*)`)

// ScrubText is s with anything that looks like a secret taken out.
func ScrubText(s string) string { return scrubString(s) }

func scrubString(s string) string {
	return secretValue.ReplaceAllStringFunc(s, func(m string) string {
		// Keep what says where the secret was: the URL's user, the variable's name.
		if p := urlPassword.FindStringSubmatch(m); p != nil {
			return p[1] + Redacted + "@"
		}
		if p := assignment.FindStringSubmatch(m); p != nil {
			return p[1] + Redacted
		}
		return Redacted
	})
}
