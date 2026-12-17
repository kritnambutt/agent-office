package changes

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// gitError is a reason worth showing a person as it is; anything else is shown by its message too,
// but it's a bug or the machine's trouble rather than git's answer.
type gitError struct{ msg string }

func (e *gitError) Error() string { return e.msg }

func gitErr(format string, a ...any) error { return &gitError{fmt.Sprintf(format, a...)} }

type result struct {
	out, err string
	code     int
}

const defaultTimeout = 30 * time.Second

// environ is the environment a command runs in: env (someone's own sign-in, see signins) or the
// office's, without git's optional locks, so polling never holds up the worker's own git.
func environ(env []string) []string {
	if env == nil {
		env = os.Environ()
	}
	return append(env[:len(env):len(env)], "GIT_OPTIONAL_LOCKS=0")
}

// run runs a command; a non-zero exit is a result, not an error. Only "can't run it at all" is one.
func run(name string, args []string, dir string, timeout time.Duration, env []string) (result, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = environ(env)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	r := result{out: out.String(), err: errb.String()}
	if err == nil {
		return r, nil
	}
	if ctx.Err() != nil {
		return r, gitErr("%s %s took more than %ds and was stopped", name, first(args), int(math.Round(timeout.Seconds())))
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() >= 0 {
		r.code = exit.ExitCode()
		return r, nil
	}
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return r, gitErr("%s is not installed on the server", name)
	}
	return r, gitErr("%s", err.Error())
}

func first(a []string) string {
	if len(a) == 0 {
		return ""
	}
	return a[0]
}

var fatalLine = regexp.MustCompile(`(?i)^(fatal|error):\s*`)

// reason is the line of stderr worth showing a person: git's "fatal:"/"error:" line, else the last one.
func reason(r result, fallback string) string {
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(r.err), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	line := ""
	for _, l := range lines {
		if fatalLine.MatchString(l) {
			line = l
			break
		}
	}
	if line == "" && len(lines) > 0 {
		line = lines[len(lines)-1]
	}
	if line == "" {
		return fallback
	}
	return fatalLine.ReplaceAllString(line, "")
}

func gitT(args []string, dir string, timeout time.Duration, env []string) (string, error) {
	r, err := run("git", args, dir, timeout, env)
	if err != nil {
		return "", err
	}
	if r.code != 0 {
		return "", &gitError{reason(r, "git "+first(args)+" failed")}
	}
	return strings.TrimSuffix(r.out, "\n"), nil
}

func git(dir string, args ...string) (string, error) { return gitT(args, dir, defaultTimeout, nil) }

// gitMaybe is git, but a failing command (a missing ref, no upstream) is just "".
func gitMaybe(dir string, args ...string) string {
	out, err := git(dir, args...)
	if err != nil {
		return ""
	}
	return out
}

// fields are the records of `git ... -z` output: NUL-separated.
func fields(out string) []string {
	f := strings.Split(out, "\x00")
	if len(f) > 0 && f[len(f)-1] == "" {
		f = f[:len(f)-1]
	}
	return f
}

// countLines counts an untracked file's lines, or says it's binary.
func countLines(file string) (lines int, binary bool) {
	s, err := os.Stat(file)
	if err != nil || !s.Mode().IsRegular() || s.Size() > maxCountBytes {
		return 0, false
	}
	buf, err := os.ReadFile(file)
	if err != nil {
		return 0, false
	}
	if bytes.IndexByte(buf[:min(len(buf), 8000)], 0) >= 0 {
		return 0, true
	}
	n := bytes.Count(buf, []byte{'\n'})
	if len(buf) > 0 && buf[len(buf)-1] != '\n' {
		n++
	}
	return n, false
}

// InsideCheckout is where a file of a checkout really is, or "" when it's missing or leads outside
// the checkout (a symlink pointing elsewhere, a path with .. in it).
func InsideCheckout(cwd, file string) string {
	root, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return ""
	}
	if root, err = filepath.Abs(root); err != nil {
		return ""
	}
	p := file
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	abs, err := filepath.EvalSymlinks(p)
	if err != nil {
		return ""
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return ""
	}
	return abs
}

// signature fingerprints a working copy file (size and mtime); a new one means its diff changed.
func signature(file string) string {
	s, err := os.Stat(file)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d:%d", s.Size(), int64(math.Round(float64(s.ModTime().UnixNano())/1e6)))
}

var imageTypes = map[string]string{
	"png": "image/png", "jpg": "image/jpeg", "jpeg": "image/jpeg", "gif": "image/gif", "webp": "image/webp",
	"avif": "image/avif", "bmp": "image/bmp", "ico": "image/x-icon", "svg": "image/svg+xml",
}

// ImageType is the content type of a changed picture, or "" when the file isn't one.
func ImageType(file string) string {
	name := file[strings.LastIndex(file, "/")+1:]
	dot := strings.LastIndex(name, ".")
	if dot <= 0 {
		return ""
	}
	return imageTypes[strings.ToLower(name[dot+1:])]
}
