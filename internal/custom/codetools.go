package custom

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// The office's code tools (office-code, internal/code) can be turned off for the machine or for a
// floor: a code-tools file in its folder that says on or off. The floor's word beats the machine's,
// and with neither they're on.

const codeToolsFile = "code-tools"

// CodeTools is what dir's folder says: "on", "off" or "" for nothing.
func CodeTools(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, codeToolsFile))
	if err != nil {
		return ""
	}
	switch v := strings.TrimSpace(string(b)); v {
	case "on", "off":
		return v
	}
	return ""
}

// SetCodeTools writes it; "" takes it away.
func SetCodeTools(dir, v string) error {
	switch v {
	case "", "on", "off":
		return put(dir, codeToolsFile, v)
	}
	return errors.New("The code tools are on, off, or as the machine has them")
}

// CodeToolsOn is whether new sessions get the code tools, going by each folder in turn (the
// machine's, then the floor's).
func CodeToolsOn(dirs ...string) bool {
	on := true
	for _, d := range dirs {
		switch CodeTools(d) {
		case "on":
			on = true
		case "off":
			on = false
		}
	}
	return on
}
