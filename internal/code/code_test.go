package code

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func need(t *testing.T, l Lang) {
	t.Helper()
	if _, err := l.find(t.TempDir()); err != nil {
		t.Skip(err)
	}
}

func lang(id string) Lang {
	for _, l := range Langs {
		if l.ID == id {
			return l
		}
	}
	panic(id)
}

func ask(t *testing.T, tools Tools, r Request) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := tools.Run(ctx, r)
	if err != nil {
		t.Fatalf("%+v: %v", r, err)
	}
	return out
}

func TestGoCodeThroughGopls(t *testing.T) {
	need(t, lang("go"))
	root := t.TempDir()
	write(t, root, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.22\n",
		"a.go":   "package m\n\n// Server runs things.\ntype Server struct{ n int }\n\nfunc New() *Server { return &Server{} }\n\nfunc (s *Server) Start() int { return s.n }\n",
		"b.go":   "package m\n\nfunc use() int {\n\ts := New()\n\treturn s.Start() + s.Start()\n}\n",
	})
	pool := NewPool()
	defer pool.Close()
	tools := Tools{Pool: pool, Root: root}

	if got := ask(t, tools, Request{Tool: "outline", File: "a.go"}); got != "a.go\nstruct Server L4-4\nfunc New L6-6\nmethod (*Server).Start L8-8" {
		t.Fatalf("outline:\n%s", got)
	}
	if got := ask(t, tools, Request{Tool: "symbol", Symbol: "Server/Start", Body: true}); got != "a.go:L8-8 method Server/Start  func() int\nfunc (s *Server) Start() int { return s.n }" {
		t.Fatalf("symbol:\n%s", got)
	}
	if got := ask(t, tools, Request{Tool: "refs", Symbol: "Start"}); !strings.HasPrefix(got, "2 references to Server/Start") || strings.Count(got, "\nb.go:5: return s.Start() + s.Start()") != 2 {
		t.Fatalf("refs:\n%s", got)
	}
	if got := ask(t, tools, Request{Tool: "diagnostics", File: "b.go"}); got != "b.go: no problems found" {
		t.Fatalf("diagnostics:\n%s", got)
	}
	write(t, root, map[string]string{"b.go": "package m\n\nfunc use() int {\n\treturn \"x\"\n}\n"})
	if got := ask(t, tools, Request{Tool: "diagnostics", File: "b.go"}); !strings.HasPrefix(got, "b.go:4:9 error: ") {
		t.Fatalf("diagnostics after a change:\n%s", got)
	}
	write(t, root, map[string]string{"b.go": "package m\n\nfunc use() int {\n\ts := New()\n\treturn s.Start() + s.Start()\n}\n"})

	if got := ask(t, tools, Request{Tool: "rename", Symbol: "Server/Start", NewName: "Begin"}); got != "Renamed Server/Start to Begin: 3 edits in 2 files (a.go, b.go)." {
		t.Fatalf("rename: %s", got)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "b.go")); !strings.Contains(string(b), "s.Begin() + s.Begin()") {
		t.Fatalf("b.go after the rename:\n%s", b)
	}
	if got := ask(t, tools, Request{Tool: "replace_symbol", File: "a.go", Symbol: "New", Text: "func New() *Server {\n\treturn &Server{n: 1}\n}"}); got != "Replaced New in a.go (lines 6-6, now 3 lines)." {
		t.Fatalf("replace: %s", got)
	}
	if got := ask(t, tools, Request{Tool: "symbol", File: "a.go", Symbol: "/New", Body: true}); got != "a.go:L6-8 func New  func() *Server\nfunc New() *Server {\n\treturn &Server{n: 1}\n}" {
		t.Fatalf("symbol after the replace:\n%s", got)
	}
	if got := ask(t, tools, Request{Tool: "outline", File: "a.go", MaxChars: 10}); !strings.HasPrefix(got, "The answer is ") {
		t.Fatalf("cap: %s", got)
	}
	for _, r := range []Request{
		{Tool: "outline", File: "../x.go"},
		{Tool: "outline"},
		{Tool: "refs", Symbol: "Nope"},
		{Tool: "rename", Symbol: "New"},
		{Tool: "dig"},
	} {
		if _, err := tools.Run(context.Background(), r); !errors.Is(err, ErrUsage) {
			t.Errorf("%+v: %v", r, err)
		}
	}
	if pool.Running() != 1 {
		t.Fatalf("%d servers", pool.Running())
	}
	pool.StopIdle(0)
	if pool.Running() != 0 {
		t.Fatal("still running")
	}
	// Asked again, it starts again.
	if got := ask(t, tools, Request{Tool: "symbol", File: "b.go", Symbol: "use"}); got != "b.go:L3-6 func use  func() int" {
		t.Fatalf("after a restart: %s", got)
	}
}

func TestPythonCodeThroughPyright(t *testing.T) {
	need(t, lang("python"))
	root := t.TempDir()
	write(t, root, map[string]string{
		"pyproject.toml": "[project]\nname = \"m\"\n",
		"m/shop.py":      "class Cart:\n    def total(self) -> int:\n        return 1\n\n\ndef make() -> Cart:\n    return Cart()\n",
	})
	pool := NewPool()
	defer pool.Close()
	tools := Tools{Pool: pool, Root: root}
	if got := ask(t, tools, Request{Tool: "outline", File: "m/shop.py"}); got != "m/shop.py\nclass Cart L1-3\n  method total L2-3\nfunc make L6-7" {
		t.Fatalf("outline:\n%s", got)
	}
	if got := ask(t, tools, Request{Tool: "symbol", File: "m/shop.py", Symbol: "Cart/total", Body: true}); !strings.HasSuffix(got, "    def total(self) -> int:\n        return 1") {
		t.Fatalf("symbol:\n%s", got)
	}
	if got := ask(t, tools, Request{Tool: "insert_symbol", File: "m/shop.py", Symbol: "make", Text: "\n\ndef empty() -> Cart:\n    return Cart()"}); got != "Inserted 4 lines after make in m/shop.py, at line 8." {
		t.Fatalf("insert_symbol: %s", got)
	}
	if got := ask(t, tools, Request{Tool: "insert_symbol", File: "m/shop.py", Symbol: "Cart", Where: "before", Text: "import os\n\n"}); !strings.HasPrefix(got, "Inserted 2 lines before Cart") {
		t.Fatalf("insert_symbol before: %s", got)
	}
	b, _ := os.ReadFile(filepath.Join(root, "m/shop.py"))
	if string(b) != "import os\n\nclass Cart:\n    def total(self) -> int:\n        return 1\n\n\ndef make() -> Cart:\n    return Cart()\n\n\ndef empty() -> Cart:\n    return Cart()\n" {
		t.Fatalf("after the inserts:\n%s", b)
	}
	if got := ask(t, tools, Request{Tool: "outline", File: "m/shop.py"}); !strings.Contains(got, "func empty L12-13") {
		t.Fatalf("outline after the inserts:\n%s", got)
	}
}

func TestPositionsCountUTF16(t *testing.T) {
	text := "a😀b\nxyz"
	for _, c := range []struct {
		p    Position
		want int
	}{{Position{0, 0}, 0}, {Position{0, 1}, 1}, {Position{0, 3}, 5}, {Position{0, 9}, 6}, {Position{1, 2}, 9}, {Position{2, 0}, -1}} {
		if got := offset(text, c.p); got != c.want {
			t.Errorf("%+v: %d, want %d", c.p, got, c.want)
		}
	}
	if !matches([]string{"Server", "Start"}, "Start") || !matches([]string{"Server", "Start"}, "/Server/Start") || matches([]string{"Server", "Start"}, "/Start") || matches([]string{"Start"}, "Server/Start") {
		t.Fatal("matches")
	}
	if got := segments("(*cache[K]).Get"); strings.Join(got, "/") != "cache/Get" {
		t.Fatal(got)
	}
}

func TestTypeScriptCodeThroughItsServer(t *testing.T) {
	need(t, lang("typescript"))
	root := t.TempDir()
	write(t, root, map[string]string{
		"tsconfig.json": `{"compilerOptions":{"strict":true,"module":"esnext","target":"es2022"},"include":["src"]}`,
		"src/shop.ts":   "export class Cart {\n  total(): number {\n    return 1;\n  }\n}\n\nexport function make(): Cart {\n  return new Cart();\n}\n",
		"src/use.ts":    "import { make } from './shop';\n\nexport const n = make().total() + make().total();\n",
	})
	pool := NewPool()
	defer pool.Close()
	tools := Tools{Pool: pool, Root: root}
	if got := ask(t, tools, Request{Tool: "outline", File: "src/shop.ts"}); got != "src/shop.ts\nclass Cart L1-5\n  method total L2-4\nfunc make L7-9" {
		t.Fatalf("outline:\n%s", got)
	}
	if got := ask(t, tools, Request{Tool: "refs", Symbol: "Cart/total"}); !strings.HasPrefix(got, "2 references to Cart/total") || !strings.Contains(got, "\nsrc/use.ts:3: export const n = make().total() + make().total();") {
		t.Fatalf("refs:\n%s", got)
	}
	if got := ask(t, tools, Request{Tool: "rename", Symbol: "make", NewName: "newCart"}); !strings.HasPrefix(got, "Renamed make to newCart: ") {
		t.Fatalf("rename: %s", got)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "src/use.ts")); !strings.Contains(string(b), "newCart().total() + newCart().total()") {
		t.Fatalf("use.ts after the rename:\n%s", b)
	}
	write(t, root, map[string]string{"src/use.ts": "export const n: string = 1;\n"})
	if got := ask(t, tools, Request{Tool: "diagnostics", File: "src/use.ts"}); !strings.HasPrefix(got, "src/use.ts:1:14 error: ") {
		t.Fatalf("diagnostics:\n%s", got)
	}
}
