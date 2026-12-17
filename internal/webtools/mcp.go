package webtools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/hive-deck/internal/chrome"
)

// Instructions tell an agent how to use the tools well.
const Instructions = "Search the web with search, then read the results that matter with fetch (a YouTube video comes back as its " +
	"description and captions). To save pictures, videos or sound into the project, use download: a video page goes through yt-dlp, " +
	"an Instagram/Pinterest/X/Reddit post through gallery-dl, a direct file link as it is, and kind: images saves a page's pictures. " +
	"fetch with media: true lists a page's pictures and videos so you can pick. Long downloads keep going in the background: check " +
	"them with downloads. Only download what the person may use, and say where each file came from."

type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func prop(typ, desc string) map[string]any { return map[string]any{"type": typ, "description": desc} }

func schema(required []string, props map[string]any) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

var tools = []tool{
	{"search", "Search the web (DuckDuckGo): titles, links and snippets.", schema([]string{"query"}, map[string]any{
		"query":  prop("string", "What to search for."),
		"max":    prop("integer", "How many results, up to 20 (8 by default)."),
		"region": prop("string", "Results for a country and language, such as th-th, us-en or jp-jp."),
	})},
	{"fetch", "Read a web page as text. A YouTube video gives its details and captions.", schema([]string{"url"}, map[string]any{
		"url":   prop("string", "The page's address."),
		"start": prop("integer", "Where to start in the text, to read on past the first part."),
		"chars": prop("integer", fmt.Sprintf("How much text to give back (%d by default).", TextChars)),
		"media": prop("boolean", "Also list the pictures, videos and sound on the page."),
	})},
	{"download", "Download a picture, video, sound, file or gallery into the project.", schema([]string{"url"}, map[string]any{
		"url":      prop("string", "A video page, a post, a gallery, a page (with kind images) or a file's own address."),
		"kind":     map[string]any{"type": "string", "enum": []string{"auto", "file", "video", "audio", "images"}, "description": "auto (the default) works it out; audio saves a video's sound as mp3; images saves a post's, gallery's or page's pictures."},
		"dir":      prop("string", "Folder to save into, relative to the project (downloads by default)."),
		"name":     prop("string", "File name for a single file."),
		"quality":  prop("string", "A video's highest height: 1080 (the default), 720, 480 or best."),
		"max":      prop("integer", "Most items from a gallery, playlist or page (20 by default)."),
		"playlist": prop("boolean", "Download the whole playlist or channel, not just the one video."),
	})},
	{"downloads", "The downloads started in this session: done, still going, or failed, and the files.", schema(nil, map[string]any{})},
}

// args are every tool's arguments.
type args struct {
	Query  string `json:"query"`
	Max    int    `json:"max"`
	Region string `json:"region"`
	URL    string `json:"url"`
	Start  int    `json:"start"`
	Chars  int    `json:"chars"`
	Media  bool   `json:"media"`
	// The browser's.
	Ref    int      `json:"ref"`
	X      *float64 `json:"x"`
	Y      *float64 `json:"y"`
	Count  int      `json:"count"`
	Text   string   `json:"text"`
	Clear  bool     `json:"clear"`
	Submit bool     `json:"submit"`
	Keys   string   `json:"keys"`
	Pages  float64  `json:"pages"`
	Request
}

// part is one part of a tool's answer: text, or a picture.
type part struct {
	Text  string
	Image []byte
	Mime  string
}

// job is a download, which may outlast the call that started it.
type job struct {
	n     int
	url   string
	done  chan struct{}
	files []string
	err   error
	start time.Time
}

func (j *job) String() string {
	select {
	case <-j.done:
	default:
		return fmt.Sprintf("%d. %s: still downloading (%s so far)", j.n, j.url, time.Since(j.start).Round(time.Second))
	}
	if j.err != nil {
		s := fmt.Sprintf("%d. %s: failed: %v", j.n, j.url, j.err)
		if len(j.files) > 0 {
			s += "\n   saved before that:\n   " + strings.Join(j.files, "\n   ")
		}
		return s
	}
	return fmt.Sprintf("%d. %s: saved %d file(s):\n   %s", j.n, j.url, len(j.files), strings.Join(j.files, "\n   "))
}

// Do runs one tool and returns its answer.
func (t *Tools) Do(ctx context.Context, name string, a args) (string, error) {
	switch name {
	case "search":
		results, err := t.Search(ctx, a.Query, a.Region, a.Max)
		if err != nil {
			return "", err
		}
		return formatResults(a.Query, results), nil
	case "fetch":
		page, err := t.Fetch(ctx, a.URL, a.Media)
		if err != nil {
			return "", err
		}
		return formatPage(page, a.Start, a.Chars), nil
	case "download":
		a.Request.URL = a.URL
		if a.Request.Max == 0 {
			a.Request.Max = a.Max
		}
		t.mu.Lock()
		j := &job{n: len(t.jobs) + 1, url: a.URL, done: make(chan struct{}), start: time.Now()}
		t.jobs = append(t.jobs, j)
		t.mu.Unlock()
		go func() {
			// Not the call's context: a download goes on after the call answers.
			j.files, j.err = t.Download(context.Background(), a.Request)
			close(j.done)
		}()
		wait := t.Wait
		if wait <= 0 {
			wait = 45 * time.Second
		}
		select {
		case <-j.done:
			if j.err != nil && len(j.files) == 0 {
				return "", j.err
			}
			return j.String(), nil
		case <-time.After(wait):
			return fmt.Sprintf("Still downloading %s (download %d). It goes on in the background: check it with downloads.", a.URL, j.n), nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	case "downloads":
		t.mu.Lock()
		jobs := append([]*job(nil), t.jobs...)
		t.mu.Unlock()
		if len(jobs) == 0 {
			return "No downloads yet in this session.", nil
		}
		lines := make([]string, len(jobs))
		for i, j := range jobs {
			lines[i] = j.String()
		}
		return strings.Join(lines, "\n"), nil
	}
	return "", fmt.Errorf("unknown tool %q", name)
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// HandleMCP answers one JSON-RPC message; "" for a notification. With on false it lists no tools.
func HandleMCP(raw []byte, on bool, t *Tools) string {
	var m struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if json.Unmarshal(raw, &m) != nil || m.Method == "" {
		return `{"jsonrpc":"2.0","id":null,"error":{"code":-32600,"message":"Invalid request"}}`
	}
	if len(m.ID) == 0 {
		return ""
	}
	reply := func(result any, err *rpcError) string {
		out := map[string]any{"jsonrpc": "2.0", "id": m.ID}
		if err != nil {
			out["error"] = err
		} else {
			out["result"] = result
		}
		b, _ := json.Marshal(out)
		return string(b)
	}
	var list []tool
	instructions := ""
	if on {
		list, instructions = slices.Clone(tools), Instructions
	}
	if t.Browser != nil {
		list, instructions = append(list, browserTools...), strings.TrimSpace(instructions+BrowserInstructions)
	}
	if list == nil {
		list = []tool{}
	}
	switch m.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(m.Params, &p)
		if p.ProtocolVersion == "" {
			p.ProtocolVersion = "2025-06-18"
		}
		return reply(map[string]any{"protocolVersion": p.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo": map[string]string{"name": MCPName, "title": "Hive Deck web tools", "version": "1.0.0"}, "instructions": instructions}, nil)
	case "ping":
		return reply(map[string]any{}, nil)
	case "tools/list":
		return reply(map[string]any{"tools": list}, nil)
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal(m.Params, &p)
		known := false
		for _, tl := range list {
			known = known || tl.Name == p.Name
		}
		if !known {
			return reply(nil, &rpcError{Code: -32602, Message: "Unknown tool: " + p.Name})
		}
		var a args
		if len(p.Arguments) > 0 {
			if err := json.Unmarshal(p.Arguments, &a); err != nil {
				return reply(result([]part{{Text: "Bad arguments: " + err.Error()}}, true), nil)
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var parts []part
		var err error
		if strings.HasPrefix(p.Name, "browser_") {
			parts, err = t.browserTool(ctx, p.Name, a)
		} else {
			var out string
			out, err = t.Do(ctx, p.Name, a)
			parts = []part{{Text: out}}
		}
		if err != nil {
			return reply(result([]part{{Text: err.Error()}}, true), nil)
		}
		return reply(result(parts, false), nil)
	}
	return reply(nil, &rpcError{Code: -32601, Message: "Method not found: " + m.Method})
}

func result(parts []part, isError bool) map[string]any {
	content := []map[string]string{}
	for _, p := range parts {
		if p.Image != nil {
			content = append(content, map[string]string{"type": "image", "data": base64.StdEncoding.EncodeToString(p.Image), "mimeType": p.Mime})
		} else if p.Text != "" {
			content = append(content, map[string]string{"type": "text", "text": p.Text})
		}
	}
	out := map[string]any{"content": content}
	if isError {
		out["isError"] = true
	}
	return out
}

// ServeMCP serves MCP on stdio, a JSON-RPC message per line each way, until in closes. Calls run
// side by side: a search needn't wait for a slow page.
func ServeMCP(in io.Reader, out io.Writer, on bool, t *Tools) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		line := bytes.Clone(bytes.TrimSpace(sc.Bytes()))
		if len(line) == 0 {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r := HandleMCP(line, on, t); r != "" {
				mu.Lock()
				_, _ = io.WriteString(out, r+"\n")
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
}

// Main is `agent-office office-web`:
//
//	office-web on | off | status         turn the tools on or off for new sessions on this machine
//	office-web cookies <browser> | off   the browser downloads take cookies from (signed-in sites)
//	office-web mcp                       serve the tools to an agent over MCP (what workers run)
//	office-web do <tool> [json]          run one tool, for trying it out
func Main(argv []string, dataDir string, stdin io.Reader, stdout, stderr io.Writer, env func(string) string) int {
	cwd, _ := os.Getwd()
	t := &Tools{Dir: cwd, Cookies: env(CookiesEnv)}
	if env(BrowserEnv) == "on" {
		t.Browser = &Browser{DataDir: dataDir, Settings: chrome.Load(dataDir), Owner: env("AGENT_OFFICE_WORKER_ID")}
	}
	usage := func() int {
		fmt.Fprintln(stderr, "usage: office-web on | off | status | cookies <"+strings.Join(Browsers, "|")+"|off> | browser ... | mcp | do <tool> [json arguments]")
		return 2
	}
	if len(argv) == 0 {
		return usage()
	}
	switch argv[0] {
	case "mcp":
		ServeMCP(stdin, stdout, env(EnvVar) == "on", t)
		return 0
	case "on", "off":
		if err := SetEnabled(dataDir, argv[0] == "on"); err != nil {
			fmt.Fprintln(stderr, "office-web:", err)
			return 1
		}
		fmt.Fprintf(stdout, "Web tools are %s for new sessions.\n", argv[0])
		return 0
	case "cookies":
		if len(argv) < 2 {
			return usage()
		}
		if err := SetCookies(dataDir, argv[1]); err != nil {
			fmt.Fprintln(stderr, "office-web:", err)
			return 1
		}
		if c := Cookies(dataDir); c != "" {
			fmt.Fprintf(stdout, "Downloads use %s's cookies, for new sessions of the machine owner's workers.\n", c)
		} else {
			fmt.Fprintln(stdout, "Downloads use no browser's cookies.")
		}
		return 0
	case "browser":
		return browserCommand(argv[1:], dataDir, stdout, stderr)
	case "status":
		state := "off"
		if Enabled(dataDir) {
			state = "on"
		}
		cookies := Cookies(dataDir)
		if cookies == "" {
			cookies = "none"
		}
		fmt.Fprintf(stdout, "Web tools: %s\nCookies for downloads: %s\n", state, cookies)
		for _, name := range []string{"yt-dlp", "gallery-dl", "ffmpeg"} {
			where, err := t.look(name)
			if err != nil {
				where = "not installed (agent-office deps install " + name + ")"
			}
			fmt.Fprintf(stdout, "%s: %s\n", name, where)
		}
		return 0
	case "do":
		if len(argv) < 2 {
			return usage()
		}
		var a args
		if len(argv) > 2 {
			if err := json.Unmarshal([]byte(argv[2]), &a); err != nil {
				fmt.Fprintln(stderr, "office-web: bad arguments:", err)
				return 2
			}
		}
		t.Wait = 24 * time.Hour // from a terminal, wait for the download
		if strings.HasPrefix(argv[1], "browser_") {
			t.Browser = &Browser{DataDir: dataDir, Settings: chrome.Load(dataDir), Owner: "terminal"}
			parts, err := t.browserTool(context.Background(), argv[1], a)
			if err != nil {
				fmt.Fprintln(stderr, "office-web:", err)
				return 1
			}
			for _, p := range parts {
				if p.Image == nil {
					fmt.Fprintln(stdout, p.Text)
				} else if f, err := os.CreateTemp("", "office-web-*.jpg"); err == nil {
					f.Write(p.Image)
					f.Close()
					fmt.Fprintln(stdout, "Screenshot:", f.Name())
				}
			}
			return 0
		}
		out, err := t.Do(context.Background(), argv[1], a)
		if err != nil {
			fmt.Fprintln(stderr, "office-web:", err)
			return 1
		}
		fmt.Fprintln(stdout, out)
		return 0
	}
	return usage()
}
