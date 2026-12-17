package artifacts

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Command is `office-artifact`, run from a worker's terminal: it talks to the office's hook server
// (/office/artifacts) as that worker.
type Command struct {
	Args   []string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	Getenv func(string) string
	// Client is the HTTP client; nil for one with a timeout.
	Client *http.Client
}

const usageText = `office-artifact: pages you make for the people watching (a plan, a report, a demo).

  office-artifact publish <file.html|file.md> [--title "…"] [--id <id>]
      Publishes the file and prints its link. --id replaces an artifact you published before
      (keep its id and update it, rather than making a new one each time). "-" reads stdin
      (then say --kind html or --kind markdown).
  office-artifact list
      Every artifact in the office: id, title, who made it, when.
  office-artifact get <id>
      Prints an artifact's file, to change it and publish it again with --id.

An HTML artifact is ONE self-contained file: inline its CSS and JS (or load them from a CDN), and
put pictures in as data: URLs or links. It runs sandboxed: no cookies, no localStorage.
`

// Main runs the command and returns its exit code.
func Main(c Command) int {
	if c.Client == nil {
		c.Client = &http.Client{Timeout: 60 * time.Second}
	}
	if len(c.Args) == 0 || c.Args[0] == "help" || c.Args[0] == "--help" || c.Args[0] == "-h" {
		fmt.Fprint(c.Stdout, usageText)
		return 0
	}
	base, worker, token := strings.TrimRight(c.Getenv("AGENT_OFFICE_HOOK_URL"), "/"), c.Getenv("AGENT_OFFICE_WORKER_ID"), c.Getenv("AGENT_OFFICE_HOOK_TOKEN")
	if base == "" || worker == "" || token == "" {
		fmt.Fprintln(c.Stderr, "office-artifact only works inside Hive Deck, from a worker's terminal (AGENT_OFFICE_HOOK_URL, AGENT_OFFICE_WORKER_ID and AGENT_OFFICE_HOOK_TOKEN aren't set).")
		return 1
	}
	call := func(method, path string, body []byte) ([]byte, error) {
		req, err := http.NewRequest(method, base+"/office/artifacts"+path+"?worker="+url.QueryEscape(worker), bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := c.Client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("couldn't reach the office: %w", err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(res.Body, MaxSize+1<<20))
		if res.StatusCode != http.StatusOK {
			var e struct{ Error string }
			if json.Unmarshal(b, &e) == nil && e.Error != "" {
				return nil, errors.New(e.Error)
			}
			return nil, fmt.Errorf("the office answered %s", res.Status)
		}
		return b, nil
	}
	fail := func(err error) int {
		fmt.Fprintln(c.Stderr, "office-artifact:", err)
		return 1
	}
	switch c.Args[0] {
	case "publish":
		fs := flag.NewFlagSet("publish", flag.ContinueOnError)
		fs.SetOutput(c.Stderr)
		title := fs.String("title", "", "the artifact's title")
		id := fs.String("id", "", "replace this artifact")
		kind := fs.String("kind", "", "html or markdown (for stdin)")
		file, rest := splitFile(c.Args[1:])
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if file == "" && fs.NArg() > 0 {
			file = fs.Arg(0)
		}
		if file == "" {
			fmt.Fprint(c.Stderr, "office-artifact publish needs a file: office-artifact publish plan.html --title \"…\"\n")
			return 2
		}
		var body []byte
		var err error
		if file == "-" {
			body, err = io.ReadAll(io.LimitReader(c.Stdin, MaxSize+1))
		} else {
			body, err = os.ReadFile(file)
			if *kind == "" {
				*kind = KindOf(file)
			}
		}
		if err != nil {
			return fail(err)
		}
		if *kind == "md" {
			*kind = Markdown
		}
		if *kind != HTML && *kind != Markdown {
			return fail(errors.New("publish an .html or .md file (or say --kind html / --kind markdown)"))
		}
		if *title == "" {
			*title = TitleOf(*kind, body)
		}
		if *title == "" && file != "-" {
			*title = strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
		}
		req, _ := json.Marshal(map[string]string{"id": *id, "title": *title, "kind": *kind, "content": string(body)})
		b, err := call("POST", "", req)
		if err != nil {
			return fail(err)
		}
		var out struct {
			Artifact Artifact `json:"artifact"`
			URL      string   `json:"url"`
		}
		_ = json.Unmarshal(b, &out)
		verb := "Published"
		if out.Artifact.Version > 1 {
			verb = fmt.Sprintf("Updated (version %d)", out.Artifact.Version)
		}
		fmt.Fprintf(c.Stdout, "%s %q, id %s\n%s\nPeople see it in the harness under Artifacts. To change it, publish again with --id %s.\n", verb, out.Artifact.Title, out.Artifact.ID, out.URL, out.Artifact.ID)
		return 0
	case "list":
		b, err := call("GET", "", nil)
		if err != nil {
			return fail(err)
		}
		var out struct {
			Items []Artifact `json:"items"`
		}
		_ = json.Unmarshal(b, &out)
		if len(out.Items) == 0 {
			fmt.Fprintln(c.Stdout, "No artifacts yet.")
		}
		for _, a := range out.Items {
			by := a.By
			if by == "" {
				by = "someone"
			}
			share := ""
			if a.Public != "" {
				share = ", public"
			}
			fmt.Fprintf(c.Stdout, "%s  %s  (%s, %s by %s%s)\n", a.ID, a.Title, a.Kind, time.UnixMilli(a.Updated).Format("2006-01-02 15:04"), by, share)
		}
		return 0
	case "get":
		if len(c.Args) < 2 {
			fmt.Fprintln(c.Stderr, "office-artifact get <id>")
			return 2
		}
		b, err := call("GET", "/"+url.PathEscape(c.Args[1]), nil)
		if err != nil {
			return fail(err)
		}
		_, _ = c.Stdout.Write(b)
		return 0
	}
	fmt.Fprint(c.Stderr, usageText)
	return 2
}

// splitFile takes the file out of publish's arguments, wherever it is among the flags.
func splitFile(args []string) (string, []string) {
	var rest []string
	file := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case strings.HasPrefix(a, "-") && a != "-":
			rest = append(rest, a)
			if !strings.Contains(a, "=") && i+1 < len(args) {
				rest = append(rest, args[i+1])
				i++
			}
		case file == "":
			file = a
		default:
			rest = append(rest, a)
		}
	}
	return file, rest
}

var (
	htmlTitle = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	mdHeading = regexp.MustCompile(`(?m)^#\s+(.+?)\s*#*\s*$`)
)

// TitleOf is the title a file gives itself: an HTML page's <title>, a Markdown file's first # heading.
func TitleOf(kind string, body []byte) string {
	if kind == Markdown {
		if m := mdHeading.FindSubmatch(body); m != nil {
			return strings.TrimSpace(string(m[1]))
		}
		return ""
	}
	if m := htmlTitle.FindSubmatch(body); m != nil {
		return strings.TrimSpace(html.UnescapeString(string(m[1])))
	}
	return ""
}
