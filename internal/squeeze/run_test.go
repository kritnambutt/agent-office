package squeeze

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOnlyAPlainCommandWithAFilterIsRewritten(t *testing.T) {
	for in, want := range map[string]string{
		"go test ./...":                        "squeeze go test ./...",
		"  make check ":                        "squeeze make check",
		"cd /repo && go test ./internal/x":     "cd /repo && squeeze go test ./internal/x",
		`cd "my repo" && pnpm install`:         `cd "my repo" && squeeze pnpm install`,
		"CGO_ENABLED=0 go test -run 'A|B' ./x": "squeeze CGO_ENABLED=0 go test -run 'A|B' ./x",
		"go test -json ./...":                  "",
		"terraform plan --json":                "",
		"go test ./... | tail":                 "",
		"make check > out.txt":                 "",
		"make check && make build":             "",
		"go test $(go list ./...)":             "",
		"cd /repo && make; ls":                 "",
		"git commit -m wip":                    "",
		"git status --porcelain":               "",
		"git status":                           "squeeze git status",
		"squeeze make":                         "",
		"echo hi":                              "",
		"make 'unclosed":                       "",
		"(make check)":                         "",
		"go test ./... &":                      "",
		"cd x && cd y && make":                 "",
		"cd /repo &&":                          "",
	} {
		if got := Rewrite(in); got != want {
			t.Errorf("Rewrite(%q) = %q, want %q", in, got, want)
		}
	}
}

func run(t *testing.T, store string, env map[string]string, args ...string) (string, string, int) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Main(append([]string{"--store", store, "--"}, args...), IO{
		Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb,
		Getenv:   func(k string) string { return env[k] },
		Terminal: func() bool { return env["tty"] != "" },
	})
	return out.String(), errb.String(), code
}

// A fake `make` on PATH: prints lines and exits with $CODE.
func fakeMake(t *testing.T, lines int) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\ni=0\nwhile [ $i -lt " + itoa(lines) + " ]; do echo \"line $i\"; i=$((i+1)); done\necho oops >&2\nexit ${CODE:-0}\n"
	if err := os.WriteFile(filepath.Join(dir, "make"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func itoa(n int) string {
	var b []byte
	for {
		b = append([]byte{byte('0' + n%10)}, b...)
		if n /= 10; n == 0 {
			return string(b)
		}
	}
}

func TestALongRunKeepsItsEndAndTheWholeOutputCanBeHadBack(t *testing.T) {
	fakeMake(t, 120)
	store := t.TempDir()
	t.Setenv("CODE", "3")
	out, errOut, code := run(t, store, nil, "make", "check")
	if code != 3 {
		t.Fatalf("exit code %d", code)
	}
	if errOut != "oops\n" {
		t.Fatalf("stderr goes straight through: %q", errOut)
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if lines[0] != "... (70 lines omitted)" || lines[1] != "line 70" || lines[50] != "line 119" {
		t.Fatalf("make keeps its last 50 lines: %q", lines[:3])
	}
	hint := lines[len(lines)-1]
	if !strings.HasPrefix(hint, "[squeeze: cut from 120 lines; all of it: squeeze --full ") {
		t.Fatalf("hint: %q", hint)
	}
	id := strings.TrimSuffix(strings.TrimPrefix(hint, "[squeeze: cut from 120 lines; all of it: squeeze --full "), "]")
	var full bytes.Buffer
	if Main([]string{"--store", store, "--full", id}, IO{Stdout: &full, Stderr: &full}) != 0 || strings.Count(full.String(), "\n") != 120 {
		t.Fatalf("--full: %q", full.String()[:40])
	}
	if Main([]string{"--store", store, "--full", "../x"}, IO{Stdout: &full, Stderr: &full}) != 1 {
		t.Fatal("--full takes only an id")
	}
}

func TestOutputGoesThroughAsItIs(t *testing.T) {
	fakeMake(t, 60)
	store := t.TempDir()
	for name, env := range map[string]map[string]string{
		"a screen":   {"tty": "1"},
		"turned off": {"AGENT_OFFICE_SQUEEZE": "off"},
	} {
		out, _, code := run(t, store, env, "make")
		if code != 0 || strings.Count(out, "\n") != 60 || strings.Contains(out, "omitted") {
			t.Errorf("%s: %d %q", name, code, out[:20])
		}
	}
	if entries, _ := os.ReadDir(store); len(entries) != 0 {
		t.Fatal("nothing kept when nothing is cut")
	}
	// No filter for it.
	out, _, code := run(t, store, nil, "sh", "-c", "echo a; echo b; exit 4")
	if out != "a\nb\n" || code != 4 {
		t.Fatalf("no filter: %q %d", out, code)
	}
	if _, _, code := run(t, store, nil, "no-such-command-here"); code != 127 {
		t.Fatalf("missing command: %d", code)
	}
}

func TestANoiseOnlyRunIsOneLineAndKeepsNothing(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\necho 'ok  \texample.com/a\t0.1s'\necho '?   \texample.com/b\t[no test files]'\n"
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	store := t.TempDir()
	out, _, code := run(t, store, nil, "GOFLAGS=-count=1", "go", "test", "./...")
	if out != "go test: ok\n" || code != 0 {
		t.Fatalf("%q %d", out, code)
	}
	if entries, _ := os.ReadDir(store); len(entries) != 0 {
		t.Fatal("dropping noise isn't a cut")
	}
}

func TestOnlySoManyOutputsAreKept(t *testing.T) {
	store := t.TempDir()
	for i := 0; i < Keep+5; i++ {
		if _, err := keep(store, "x\n"); err != nil {
			t.Fatal(err)
		}
	}
	if entries, _ := os.ReadDir(store); len(entries) != Keep {
		t.Fatalf("%d kept", len(entries))
	}
}

func TestAShimRunsTheRealCommandThroughSqueeze(t *testing.T) {
	real := t.TempDir()
	script := "#!/bin/sh\necho \"args: $*\"\necho 'ok  \texample.com/a\t0.1s'\ncase \"$PATH\" in *shims*) echo 'saw the shims';; esac\n"
	if err := os.WriteFile(filepath.Join(real, "go"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	shims := WriteShims(filepath.Join(t.TempDir(), "shims"), "/nowhere/agent-office", t.TempDir())
	if shims == "" {
		t.Fatal("no shims")
	}
	if b, _ := os.ReadFile(filepath.Join(shims, "go")); !strings.Contains(string(b), "'/nowhere/agent-office' squeeze --store ") || !strings.Contains(string(b), "-- 'go' \"$@\"") {
		t.Fatalf("shim %s", b)
	}
	if _, err := os.Stat(filepath.Join(shims, "git")); err == nil {
		t.Fatal("git output is read by scripts: no shim")
	}
	t.Setenv("PATH", shims+string(os.PathListSeparator)+real+string(os.PathListSeparator)+os.Getenv("PATH"))
	shim := func(args ...string) string {
		var out bytes.Buffer
		Main(append([]string{"--shim", shims, "--"}, args...), IO{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out, Getenv: func(string) string { return "" }, Terminal: func() bool { return false }})
		return out.String()
	}
	if out := shim("go", "test", "./..."); !strings.HasPrefix(out, "args: test ./...") || strings.Contains(out, "ok  ") || strings.Contains(out, "saw the shims") {
		t.Fatalf("go test by a shim: %q", out)
	}
	if out := shim("go", "test", "-json", "./..."); !strings.Contains(out, "ok  ") {
		t.Fatalf("a format a program reads goes through: %q", out)
	}
	if out := shim("go", "build"); !strings.Contains(out, "ok  ") {
		t.Fatalf("no filter, as it is: %q", out)
	}
}
