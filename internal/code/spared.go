package code

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// sparedMost is how many files an answer that names files is weighed against.
const sparedMost = 50

var namedFile = regexp.MustCompile(`(?m)^\s*([^\s:]+):L?\d+`)

// Spared is how many bytes an agent would have read without the tool's answer: the whole file for
// outline, diagnostics, read_range and symbol in a file, and every file named for refs, impls and
// symbol without one. 0 for the tools that change files or search them (an agent's own grep reads
// no more), and when it can't be told.
func Spared(root string, r Request, answer string) int {
	size := func(file string) int {
		if !filepath.IsAbs(file) {
			file = filepath.Join(root, file)
		}
		info, err := os.Stat(file)
		if err != nil || info.IsDir() {
			return 0
		}
		return int(info.Size())
	}
	switch r.Tool {
	case "outline", "diagnostics", "read_range":
		return size(r.File)
	case "symbol", "refs", "impls":
		if r.Tool == "symbol" && r.File != "" {
			return size(r.File)
		}
		seen, n := map[string]bool{}, 0
		for _, m := range namedFile.FindAllStringSubmatch(answer, -1) {
			if f := m[1]; !seen[f] && len(seen) < sparedMost && !strings.HasPrefix(f, "…") {
				seen[f] = true
				n += size(f)
			}
		}
		return n
	}
	return 0
}
