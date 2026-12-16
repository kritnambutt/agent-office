package code

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Lang is a language server the office can start, and the files it's for.
type Lang struct {
	ID string
	// Exts are the file extensions it takes, and LanguageID what it calls each.
	Exts map[string]string
	// Markers are files at a project's root that say it uses this language.
	Markers []string
	// Commands are the servers to try, in order: the first one found runs.
	Commands [][]string
	// Hint is how to install one.
	Hint string
	// Init is the server's initializationOptions, if it needs some.
	Init func(root, server string) any
	// First, if set, is a server to use before Commands, or nil.
	First func(root string) []string
}

// Langs are the languages the office's code tools know.
var Langs = []Lang{
	{ID: "go", Exts: map[string]string{".go": "go"}, Markers: []string{"go.mod", "go.work"},
		Commands: [][]string{{"gopls"}}, Hint: "go install golang.org/x/tools/gopls@latest"},
	{ID: "typescript", Exts: map[string]string{".ts": "typescript", ".tsx": "typescriptreact", ".mts": "typescript", ".cts": "typescript", ".js": "javascript", ".jsx": "javascriptreact", ".mjs": "javascript", ".cjs": "javascript"},
		Markers:  []string{"tsconfig.json", "jsconfig.json", "package.json"},
		Commands: [][]string{{"typescript-language-server", "--stdio"}}, Hint: "TypeScript 7 or later in the project (its tsc has a language server), or pnpm add -g typescript-language-server typescript",
		Init: tsserver, First: tsgo},
	{ID: "python", Exts: map[string]string{".py": "python", ".pyi": "python"}, Markers: []string{"pyproject.toml", "setup.py", "setup.cfg", "requirements.txt"},
		Commands: [][]string{{"basedpyright-langserver", "--stdio"}, {"pyright-langserver", "--stdio"}}, Hint: "uv tool install basedpyright"},
}

// LangOf is the language of a file, by its extension.
func LangOf(file string) (Lang, bool) {
	ext := strings.ToLower(filepath.Ext(file))
	for _, l := range Langs {
		if _, ok := l.Exts[ext]; ok {
			return l, true
		}
	}
	return Lang{}, false
}

// find is the command line of the first of l's servers that's installed: on PATH, in the
// project's node_modules/.bin, or Go's bin folder.
func (l Lang) find(root string) ([]string, error) {
	if l.First != nil {
		if argv := l.First(root); argv != nil {
			return argv, nil
		}
	}
	for _, c := range l.Commands {
		if p, err := exec.LookPath(c[0]); err == nil {
			return append([]string{p}, c[1:]...), nil
		}
		for _, dir := range []string{filepath.Join(root, "node_modules", ".bin"), goBin()} {
			if p := filepath.Join(dir, c[0]); dir != "" && executable(p) {
				return append([]string{p}, c[1:]...), nil
			}
		}
	}
	return nil, fmt.Errorf("no %s language server is installed (%s)", l.ID, l.Hint)
}

// tsgo is TypeScript 7's own language server (tsc --lsp --stdio): the project's TypeScript, or
// the tsc on PATH, when it's version 7 or later.
func tsgo(root string) []string {
	candidates := []string{filepath.Join(root, "node_modules", ".bin", "tsc")}
	if p, err := exec.LookPath("tsc"); err == nil {
		candidates = append(candidates, p)
	}
	for _, tsc := range candidates {
		if !executable(tsc) {
			continue
		}
		// node_modules/.bin/tsc is beside node_modules/typescript; a linked one is in typescript/bin.
		pkgs := []string{filepath.Join(filepath.Dir(filepath.Dir(tsc)), "typescript")}
		if real, err := filepath.EvalSymlinks(tsc); err == nil {
			pkgs = append(pkgs, filepath.Dir(filepath.Dir(real)))
		}
		for _, pkg := range pkgs {
			b, err := os.ReadFile(filepath.Join(pkg, "package.json"))
			if err != nil {
				continue
			}
			var meta struct{ Name, Version string }
			if json.Unmarshal(b, &meta) == nil && meta.Name == "typescript" {
				var major int
				if _, err := fmt.Sscanf(meta.Version, "%d", &major); err == nil && major >= 7 {
					return []string{tsc, "--lsp", "--stdio"}
				}
				break
			}
		}
	}
	return nil
}

// tsserver points typescript-language-server at a TypeScript when the project has none of its own:
// the one installed beside the server.
func tsserver(root, server string) any {
	if _, err := os.Stat(filepath.Join(root, "node_modules", "typescript", "lib", "tsserver.js")); err == nil {
		return nil
	}
	dir, err := filepath.EvalSymlinks(server)
	for err == nil {
		dir = filepath.Dir(dir)
		p := filepath.Join(dir, "node_modules", "typescript", "lib", "tsserver.js")
		if _, e := os.Stat(p); e == nil {
			return map[string]any{"tsserver": map[string]string{"path": p}}
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	return nil
}

func goBin() string {
	if gp := os.Getenv("GOPATH"); gp != "" {
		return filepath.Join(filepath.SplitList(gp)[0], "bin")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, "go", "bin")
	}
	return ""
}

func executable(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}

// LSP's types, as far as the tools use them. Characters are UTF-16 units.
type (
	Position struct {
		Line      int `json:"line"`
		Character int `json:"character"`
	}
	Range struct {
		Start Position `json:"start"`
		End   Position `json:"end"`
	}
	Location struct {
		URI   string `json:"uri"`
		Range Range  `json:"range"`
	}
	DocumentSymbol struct {
		Name           string           `json:"name"`
		Detail         string           `json:"detail,omitempty"`
		Kind           int              `json:"kind"`
		Range          Range            `json:"range"`
		SelectionRange Range            `json:"selectionRange"`
		Children       []DocumentSymbol `json:"children,omitempty"`
		// What a flat SymbolInformation answer has instead.
		Location      *Location `json:"location,omitempty"`
		ContainerName string    `json:"containerName,omitempty"`
	}
	Diagnostic struct {
		Range    Range           `json:"range"`
		Severity int             `json:"severity,omitempty"`
		Code     json.RawMessage `json:"code,omitempty"`
		Source   string          `json:"source,omitempty"`
		Message  string          `json:"message"`
	}
	TextEdit struct {
		Range   Range  `json:"range"`
		NewText string `json:"newText"`
	}
	WorkspaceEdit struct {
		Changes         map[string][]TextEdit `json:"changes,omitempty"`
		DocumentChanges []struct {
			TextDocument struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
			Edits []TextEdit `json:"edits"`
			Kind  string     `json:"kind,omitempty"`
		} `json:"documentChanges,omitempty"`
	}
)

// Server is one language server running for one project root.
type Server struct {
	Lang Lang
	Root string

	cmd  *exec.Cmd
	conn *conn
	caps map[string]json.RawMessage

	mu    sync.Mutex
	open  map[string]*doc // by URI
	diags map[string]diagnostics
	wake  chan struct{}
	used  time.Time

	exited chan struct{}

	scanned time.Time
	mtimes  map[string]time.Time

	// The work the server says it's doing ($/progress), and when a file was last opened and a
	// piece of work last began.
	busy                 map[string]bool
	lastOpen, lastBegins time.Time
}

type doc struct {
	version int
	sum     [32]byte
}

type diagnostics struct {
	list []Diagnostic
	at   time.Time
}

// Start runs l's server for root and initializes it.
func Start(ctx context.Context, l Lang, root string) (*Server, error) {
	argv, err := l.find(root)
	if err != nil {
		return nil, err
	}
	s := &Server{Lang: l, Root: root, open: map[string]*doc{}, diags: map[string]diagnostics{}, wake: make(chan struct{}), used: time.Now(), exited: make(chan struct{})}
	s.cmd = exec.Command(argv[0], argv[1:]...)
	s.cmd.Dir = root
	stdin, err := s.cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := s.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := s.cmd.Start(); err != nil {
		return nil, err
	}
	s.conn = &conn{w: stdin, notify: s.onNotify, request: s.onRequest}
	go s.conn.read(stdout)
	go func() {
		_ = s.cmd.Wait()
		close(s.exited)
	}()

	rootURI := fileURI(root)
	var init struct {
		Capabilities map[string]json.RawMessage `json:"capabilities"`
	}
	params := map[string]any{
		"processId": os.Getpid(), "rootUri": rootURI, "rootPath": root,
		"workspaceFolders": []map[string]string{{"uri": rootURI, "name": filepath.Base(root)}},
		"capabilities": map[string]any{
			"textDocument": map[string]any{
				"documentSymbol":     map[string]any{"hierarchicalDocumentSymbolSupport": true},
				"publishDiagnostics": map[string]any{"versionSupport": true},
				"rename":             map[string]any{"prepareSupport": false},
				"synchronization":    map[string]any{"didSave": true},
			},
			"workspace": map[string]any{"workspaceFolders": true, "configuration": true, "workspaceEdit": map[string]any{"documentChanges": true},
				"didChangeWatchedFiles": map[string]any{"dynamicRegistration": false}, "symbol": map[string]any{}},
		},
	}
	if l.Init != nil {
		if opts := l.Init(root, argv[0]); opts != nil {
			params["initializationOptions"] = opts
		}
	}
	err = s.conn.call(ctx, "initialize", params, &init)
	if err != nil {
		s.Stop()
		return nil, fmt.Errorf("%s didn't start: %v", filepath.Base(argv[0]), err)
	}
	s.caps = init.Capabilities
	_ = s.conn.notifyServer("initialized", map[string]any{})
	return s, nil
}

func (s *Server) onNotify(method string, params json.RawMessage) {
	if method == "$/progress" {
		var p struct {
			Token json.RawMessage `json:"token"`
			Value struct {
				Kind string `json:"kind"`
			} `json:"value"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		s.mu.Lock()
		if s.busy == nil {
			s.busy = map[string]bool{}
		}
		switch p.Value.Kind {
		case "begin":
			s.busy[string(p.Token)] = true
			s.lastBegins = time.Now()
		case "end":
			delete(s.busy, string(p.Token))
		}
		close(s.wake)
		s.wake = make(chan struct{})
		s.mu.Unlock()
		return
	}
	if method != "textDocument/publishDiagnostics" {
		return
	}
	var p struct {
		URI         string       `json:"uri"`
		Diagnostics []Diagnostic `json:"diagnostics"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	s.mu.Lock()
	s.diags[p.URI] = diagnostics{list: p.Diagnostics, at: time.Now()}
	close(s.wake)
	s.wake = make(chan struct{})
	s.mu.Unlock()
}

func (s *Server) onRequest(method string, params json.RawMessage) (any, *rpcError) {
	switch method {
	case "workspace/configuration":
		var p struct {
			Items []json.RawMessage `json:"items"`
		}
		_ = json.Unmarshal(params, &p)
		return make([]any, len(p.Items)), nil
	case "workspace/workspaceFolders":
		return []map[string]string{{"uri": fileURI(s.Root), "name": filepath.Base(s.Root)}}, nil
	case "workspace/applyEdit":
		return map[string]any{"applied": false}, nil
	case "window/workDoneProgress/create", "client/registerCapability", "client/unregisterCapability", "window/showMessageRequest", "window/showDocument":
		return nil, nil
	}
	return nil, &rpcError{Code: -32601, Message: "method not found"}
}

// Stop shuts the server down, and kills it if it won't go.
func (s *Server) Stop() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if s.conn.call(ctx, "shutdown", nil, nil) == nil {
		_ = s.conn.notifyServer("exit", nil)
	}
	select {
	case <-s.exited:
	case <-ctx.Done():
		_ = s.cmd.Process.Kill()
		<-s.exited
	}
}

// Idle is how long since the server was last asked anything.
func (s *Server) Idle() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Since(s.used)
}

// sync tells the server what file holds now: open it, or say what changed. It's the file's text,
// and whether the server hadn't seen it as it is.
func (s *Server) sync(file string) (string, bool, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return "", false, err
	}
	uri := fileURI(file)
	sum := sha256.Sum256(b)
	s.mu.Lock()
	s.used = time.Now()
	d := s.open[uri]
	if d != nil && d.sum == sum {
		s.mu.Unlock()
		return string(b), false, nil
	}
	if d == nil {
		d = &doc{}
		s.open[uri] = d
	}
	d.version++
	d.sum = sum
	version := d.version
	s.mu.Unlock()
	if version == 1 {
		s.mu.Lock()
		s.lastOpen = time.Now()
		s.mu.Unlock()
		langID := s.Lang.Exts[strings.ToLower(filepath.Ext(file))]
		err = s.conn.notifyServer("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": langID, "version": version, "text": string(b)}})
	} else {
		err = s.conn.notifyServer("textDocument/didChange", map[string]any{"textDocument": map[string]any{"uri": uri, "version": version}, "contentChanges": []map[string]string{{"text": string(b)}}})
	}
	return string(b), true, err
}

// settle waits, up to a while, for the server to finish the work it's doing (loading a project
// after a file opens, say), so a question about the whole project gets the whole answer. After a
// file opens it gives the server a moment to begin some.
func (s *Server) settle(ctx context.Context) {
	const grace, most = time.Second, 30 * time.Second
	deadline := time.Now().Add(most)
	for {
		s.mu.Lock()
		idle := len(s.busy) == 0
		waitBegin := s.lastBegins.Before(s.lastOpen) && time.Since(s.lastOpen) < grace
		wake := s.wake
		s.mu.Unlock()
		if (idle && !waitBegin) || time.Now().After(deadline) {
			return
		}
		select {
		case <-wake:
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
			return
		}
	}
}

// version is the version of uri the server has, 0 if it isn't open.
func (s *Server) version(uri string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.open[uri]; d != nil {
		return d.version
	}
	return 0
}

// changed tells the server files changed on disk (after the tools wrote them).
func (s *Server) changed(files []string) {
	var changes []map[string]any
	for _, f := range files {
		changes = append(changes, map[string]any{"uri": fileURI(f), "type": 2})
		s.mu.Lock()
		_, isOpen := s.open[fileURI(f)]
		s.mu.Unlock()
		if isOpen {
			_, _, _ = s.sync(f)
		}
	}
	_ = s.conn.notifyServer("workspace/didChangeWatchedFiles", map[string]any{"changes": changes})
}

// refresh tells the server about the project's files that changed on disk since it last looked:
// agents change them with their own tools, and the server is told nothing of that otherwise. It
// looks at most once a second.
func (s *Server) refresh() {
	s.mu.Lock()
	if time.Since(s.scanned) < time.Second {
		// Too soon to look at every file, but the open ones are quick to check.
		open := make([]string, 0, len(s.open))
		for uri := range s.open {
			open = append(open, uriPath(uri))
		}
		s.mu.Unlock()
		for _, f := range open {
			_, _, _ = s.sync(f)
		}
		return
	}
	s.scanned = time.Now()
	old := s.mtimes
	s.mu.Unlock()
	cur := scan(s.Root, s.Lang)
	s.mu.Lock()
	s.mtimes = cur
	s.mu.Unlock()
	if old == nil {
		return
	}
	var changes []map[string]any
	var changed []string
	for f, at := range cur {
		if was, ok := old[f]; !ok {
			changes = append(changes, map[string]any{"uri": fileURI(f), "type": 1})
		} else if !was.Equal(at) {
			changes = append(changes, map[string]any{"uri": fileURI(f), "type": 2})
			changed = append(changed, f)
		}
	}
	for f := range old {
		if _, ok := cur[f]; !ok {
			changes = append(changes, map[string]any{"uri": fileURI(f), "type": 3})
		}
	}
	if len(changes) == 0 {
		return
	}
	for _, f := range changed {
		s.mu.Lock()
		_, isOpen := s.open[fileURI(f)]
		s.mu.Unlock()
		if isOpen {
			_, _, _ = s.sync(f)
		}
	}
	_ = s.conn.notifyServer("workspace/didChangeWatchedFiles", map[string]any{"changes": changes})
}

// scan is the modification times of root's files that l's server reads, as far as 50,000 entries.
func scan(root string, l Lang) map[string]time.Time {
	out := map[string]time.Time{}
	n := 0
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if n++; err != nil || n > 50000 {
			if d != nil && d.IsDir() && p != root {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if p != root && (skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		_, ok := l.Exts[strings.ToLower(filepath.Ext(p))]
		if ok || slices.Contains(l.Markers, d.Name()) {
			if info, err := d.Info(); err == nil {
				out[p] = info.ModTime()
			}
		}
		return nil
	})
	return out
}

// Symbols is a file's symbols, nested.
func (s *Server) Symbols(ctx context.Context, file string) ([]DocumentSymbol, error) {
	s.refresh()
	if _, _, err := s.sync(file); err != nil {
		return nil, err
	}
	var out []DocumentSymbol
	err := s.conn.call(ctx, "textDocument/documentSymbol", map[string]any{"textDocument": map[string]string{"uri": fileURI(file)}}, &out)
	return out, err
}

// WorkspaceSymbols is the server's search of the whole project for a name.
func (s *Server) WorkspaceSymbols(ctx context.Context, query string) ([]DocumentSymbol, error) {
	s.refresh()
	s.settle(ctx)
	var out []DocumentSymbol
	err := s.conn.call(ctx, "workspace/symbol", map[string]string{"query": query}, &out)
	return out, err
}

func (s *Server) at(file string, p Position) map[string]any {
	return map[string]any{"textDocument": map[string]string{"uri": fileURI(file)}, "position": p}
}

// References is where the symbol at p in file is used, without its declaration.
func (s *Server) References(ctx context.Context, file string, p Position) ([]Location, error) {
	s.refresh()
	if _, _, err := s.sync(file); err != nil {
		return nil, err
	}
	s.settle(ctx)
	params := s.at(file, p)
	params["context"] = map[string]bool{"includeDeclaration": false}
	var out []Location
	err := s.conn.call(ctx, "textDocument/references", params, &out)
	return out, err
}

// Rename is the edit that renames the symbol at p in file.
func (s *Server) Rename(ctx context.Context, file string, p Position, name string) (WorkspaceEdit, error) {
	var out WorkspaceEdit
	s.refresh()
	if _, _, err := s.sync(file); err != nil {
		return out, err
	}
	s.settle(ctx)
	params := s.at(file, p)
	params["newName"] = name
	err := s.conn.call(ctx, "textDocument/rename", params, &out)
	return out, err
}

// Diagnostics is what the server finds wrong in a file: asked for, when it answers that, or else
// what it last sent, waiting up to wait for it to send some after the file changed.
func (s *Server) Diagnostics(ctx context.Context, file string, wait time.Duration) ([]Diagnostic, error) {
	uri := fileURI(file)
	before, was := time.Now(), s.version(uri)
	s.refresh()
	if _, _, err := s.sync(file); err != nil {
		return nil, err
	}
	fresh := s.version(uri) != was
	if _, ok := s.caps["diagnosticProvider"]; ok {
		var rep struct {
			Kind  string       `json:"kind"`
			Items []Diagnostic `json:"items"`
		}
		if err := s.conn.call(ctx, "textDocument/diagnostic", map[string]any{"textDocument": map[string]string{"uri": uri}}, &rep); err == nil && rep.Kind == "full" {
			return rep.Items, nil
		}
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		s.mu.Lock()
		d, ok := s.diags[uri]
		wake := s.wake
		s.mu.Unlock()
		if ok && (!fresh || !d.at.Before(before)) {
			return d.list, nil
		}
		select {
		case <-wake:
		case <-deadline.C:
			return d.list, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func fileURI(path string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
}

// uriPath is the file a file:// URI names.
func uriPath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return uri
	}
	return filepath.FromSlash(u.Path)
}
