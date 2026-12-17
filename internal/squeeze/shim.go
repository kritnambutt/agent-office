package squeeze

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Shims is the commands a worker whose CLI can't have its commands rewritten (all but Claude Code)
// runs through squeeze, by a script of the same name first on its PATH: builds, tests, installs and
// plans, whose output is for reading. Nothing a script reads the output of as a rule (git, grep, jq,
// ps…), since a shim can't see a pipe the way a rewrite can. A command of these with no filter for
// it (go build) goes through as it is.
var Shims = []string{
	"go", "make", "pnpm", "npx", "yarn", "tsc", "vitest", "jest",
	"terraform", "tofu", "gcc", "g++", "swift", "xcodebuild", "dotnet", "mix", "poetry", "uv", "bundle", "composer",
}

// WriteShims writes a script for each of Shims into dir, each running its command through exe's
// squeeze (keeping what it cuts in store), and is dir, or "" if they couldn't be written.
func WriteShims(dir, exe, store string) string {
	if os.MkdirAll(dir, 0o700) != nil {
		return ""
	}
	for _, name := range Shims {
		body := "#!/bin/sh\n# " + name + " with its output cut down for an agent (agent-office squeeze).\nexec " +
			shellQuote(exe) + " squeeze --store " + shellQuote(store) + " --shim " + shellQuote(dir) + " -- " + shellQuote(name) + " \"$@\"\n"
		file := filepath.Join(dir, name)
		if os.WriteFile(file, []byte(body), 0o700) != nil || os.Chmod(file, 0o700) != nil {
			return ""
		}
	}
	return dir
}

// withoutDir is PATH with dir taken out of it, so the command a shim stands for is the real one.
func withoutDir(path, dir string) string {
	parts := strings.Split(path, string(os.PathListSeparator))
	parts = slices.DeleteFunc(parts, func(p string) bool { return p == "" || filepath.Clean(p) == filepath.Clean(dir) })
	return strings.Join(parts, string(os.PathListSeparator))
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
