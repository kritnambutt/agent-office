package providers

import (
	"errors"
	"regexp"
	"slices"
	"strings"
)

// agyVariant is an `agy models` id that ends in its effort (`gemini-4-neon-high`), and agyVariantName
// the name it gives it (`Gemini Neon (High)`).
var (
	agyVariant     = regexp.MustCompile(`^(.+)-(low|medium|high|xhigh|max)$`)
	agyVariantName = regexp.MustCompile(`(?i)^(.+?)\s*\((?:low|medium|high|xhigh|max)\)$`)
)

// fetchAntigravity reads `agy models`: a model a line, `<id>\t<name>` (a TAB when not on a terminal,
// which is how the office runs it; spaces on one), with "Fetching available models..." on stderr.
//
// agy lists each model once per effort (`gemini-4-neon-high`, `gemini-4-neon-low`…). The office
// lists the model once, by the name without the effort, with those efforts for its Effort menu,
// under the id of the first one agy lists, which is what runs when no effort is picked;
// AntigravityModel picks the one for an effort at launch.
func fetchAntigravity(run ModelRunner, command, cwd string) ([]ModelOption, error) {
	out, err := run(command, []string{"models"}, cwd, modelCommandMax)
	if err != nil {
		return nil, errors.New("Antigravity model catalogue unavailable")
	}
	var models []ModelOption
	family := map[string]int{} // a model id without its effort -> its place in models
	for _, raw := range lines(out) {
		line := jsTrim(raw)
		id, name := line, ""
		if i := strings.IndexFunc(line, jsSpace); i >= 0 {
			id, name = line[:i], jsTrim(line[i:])
		}
		if !ValidModel("antigravity", id) {
			continue
		}
		v := agyVariant.FindStringSubmatch(id)
		if v == nil {
			models = append(models, ModelOption{ID: id, Name: shownName(name, id)})
			continue
		}
		if at, ok := family[v[1]]; ok {
			m := &models[at]
			if !slices.Contains(m.Efforts, v[2]) {
				m.Efforts = knownEfforts(append(anyOf(m.Efforts), v[2]))
			}
			continue
		}
		if n := agyVariantName.FindStringSubmatch(name); n != nil {
			name = n[1]
		}
		family[v[1]] = len(models)
		models = append(models, ModelOption{ID: id, Name: shownName(name, id), Note: v[1], Efforts: []string{v[2]}, effortsKnown: true})
	}
	return unique(models), nil
}

func anyOf(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

// AntigravityModel is the `agy` model id to run for a model picked from its list and an effort:
// `gemini-4-neon-high` with low runs `gemini-4-neon-low`. Without an effort, or for a model whose
// id names none, it is the model as picked.
func AntigravityModel(model, effort string) string {
	v := agyVariant.FindStringSubmatch(model)
	if v == nil || effort == "" || !slices.Contains(Efforts, effort) {
		return model
	}
	return v[1] + "-" + effort
}
