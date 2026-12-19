// Package providers is what the office knows about each agent CLI a worker can run, and how it
// starts one (src/shared/providers.ts): its command line and environment,
// the files it needs on a floor (hook helpers, homes, plugins), what its screen says when it can't be
// used yet, and the models its own CLI lists. Its hooks' reports come with the hooks part.
package providers

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/kritnambutt/hive-deck/internal/shared"
)

// Meta is what the shared table says about a provider.
type Meta struct {
	Name         string `json:"name"`
	Model        bool   `json:"model"`
	InvalidModel string `json:"invalidModel"`
	Effort       bool   `json:"effort"`
	Catalog      bool   `json:"catalog"`
}

var meta = func() map[string]Meta {
	var m map[string]Meta
	if err := json.Unmarshal([]byte(shared.Providers), &m); err != nil {
		panic("shared.Providers: " + err.Error())
	}
	return m
}()

// Efforts are the reasoning efforts, fastest first.
var Efforts = []string{"low", "medium", "high", "xhigh", "max"}

// MetaOf is the table's entry for provider, if it's one.
func MetaOf(provider string) (Meta, bool) {
	m, ok := meta[provider]
	return m, ok
}

// TakesModel says whether a model can be picked for a worker on provider; TakesEffort, an effort.
func TakesModel(provider string) bool  { return meta[provider].Model }
func TakesEffort(provider string) bool { return meta[provider].Effort }

// ValidModel says whether provider takes model: they end up on its command line, so they're checked.
func ValidModel(provider, model string) bool {
	n := len(utf16.Encode([]rune(model)))
	switch provider {
	case "claude":
		return slices.Contains([]string{"fable", "opus", "sonnet", "haiku"}, model) || claudeID.MatchString(model)
	case "opencode":
		if n == 0 || n > 256 || hasSpaceOrControl(model) {
			return false
		}
		parts := strings.Split(model, "/")
		if len(parts) < 2 || !openCodeHead.MatchString(parts[0]) {
			return false
		}
		for _, p := range parts[1:] {
			if p == "" {
				return false
			}
		}
		return true
	case "grok":
		return n <= 64 && plainID.MatchString(model)
	case "muse":
		return n <= 128 && plainID.MatchString(model)
	case "codex", "antigravity", "gemini":
		return n > 0 && n <= 128 && codexID.MatchString(model)
	case "pi":
		return n > 0 && n <= 256 && piID.MatchString(model)
	case "cursor":
		return n <= 128 && cursorID.MatchString(model)
	case "dsh":
		return n > 0 && n <= 256 && !strings.ContainsFunc(model, control)
	}
	return false
}

var (
	openCodeHead = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.-]*$`)
	plainID      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	codexID      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]*$`)
	claudeID     = regexp.MustCompile(`^claude-[a-z]+-\d{1,2}(?:-\d{1,2})?(?:-\d{8})?$`)
	piID         = regexp.MustCompile(`^[A-Za-z0-9._:/@+][A-Za-z0-9._:/@+-]*$`)
	cursorID     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(?:\[[A-Za-z0-9._-]+=[A-Za-z0-9._-]+(?:,[A-Za-z0-9._-]+=[A-Za-z0-9._-]+)*\])?$`)
)

// control is \p{Cc} or \p{Cf}.
func control(r rune) bool { return unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) }

// hasSpaceOrControl is JavaScript's /[\s\p{Cc}\p{Cf}]/u: Go's idea of a space and JavaScript's
// differ only on characters that are Cc or Cf anyway.
func hasSpaceOrControl(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || control(r) })
}

// names is "a, b or c": the names of the providers has holds for, in the table's order.
func names(has func(Meta) bool) string {
	var out []string
	for _, p := range shared.AgentProviders {
		if m := meta[p]; has(m) {
			out = append(out, m.Name)
		}
	}
	if len(out) > 1 {
		return strings.Join(out[:len(out)-1], ", ") + " or " + out[len(out)-1]
	}
	return strings.Join(out, "")
}

// ValidateModel is what's wrong with picking model (nil: none picked) for a worker, if anything.
func ValidateModel(kind, provider string, model *string) string {
	if model == nil {
		return ""
	}
	if kind == "shell" {
		return "Shell workers do not have an agent model"
	}
	m, ok := meta[provider]
	if !ok || !m.Model {
		return "Models can only be selected for " + names(func(m Meta) bool { return m.Model }) + " workers"
	}
	if ValidModel(provider, *model) {
		return ""
	}
	return m.InvalidModel
}

// ValidateEffort is what's wrong with picking effort ("": none picked) for a worker, if anything.
func ValidateEffort(kind, provider, effort string) string {
	if effort == "" {
		return ""
	}
	if kind == "shell" {
		return "Shell workers do not have a reasoning effort"
	}
	if !TakesEffort(provider) {
		return "Reasoning effort can only be selected for " + names(func(m Meta) bool { return m.Effort }) + " workers"
	}
	if !slices.Contains(Efforts, effort) {
		return "Invalid effort (expected low, medium, high, xhigh or max)"
	}
	return ""
}

// SavedModel is a model workers.json kept, when provider takes it; SavedEffort, an effort.
func SavedModel(provider, model string) string {
	if TakesModel(provider) && ValidModel(provider, model) {
		return model
	}
	return ""
}

func SavedEffort(provider, effort string) string {
	if TakesEffort(provider) && slices.Contains(Efforts, effort) {
		return effort
	}
	return ""
}
