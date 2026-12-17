package changes

import (
	"encoding/json"
	"github.com/kritnambutt/agent-office/internal/collate"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

type step struct {
	Write   []string        `json:"write"`
	Rm      *string         `json:"rm"`
	Git     []string        `json:"git"`
	State   bool            `json:"state"`
	Diff    *string         `json:"diff"`
	File    *string         `json:"file"`
	Side    string          `json:"side"`
	Commit  *string         `json:"commit"`
	Discard json.RawMessage `json:"discard"`
	PR      *string         `json:"pr"`
	Result  json.RawMessage `json:"result"`
	Toasts  []string        `json:"toasts"`
}

type scenario struct {
	Name         string `json:"name"`
	Base         string `json:"base"`
	WorktreeBase string `json:"worktreeBase"`
	Empty        bool   `json:"empty"`
	Steps        []step `json:"steps"`
}

func gitEnv(t *testing.T) {
	for k, v := range map[string]string{
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@t", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@t",
		"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1",
	} {
		t.Setenv(k, v)
	}
}

func mustGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// repo is a checkout with a committed picture, one to delete and a README (none with empty).
func repo(t *testing.T, empty bool) string {
	dir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "init", "-q", "-b", "main")
	if !empty {
		os.WriteFile(filepath.Join(dir, "assets", "logo.png"), []byte("old picture"), 0o644)
		os.WriteFile(filepath.Join(dir, "assets", "gone.gif"), []byte("deleted picture"), 0o644)
		os.WriteFile(filepath.Join(dir, "README.md"), []byte("# demo\n"), 0o644)
		mustGit(t, dir, "add", ".")
		mustGit(t, dir, "commit", "-qm", "init")
	}
	return dir
}

func same(t *testing.T, what string, got any, want json.RawMessage) {
	t.Helper()
	g, _ := json.Marshal(got)
	var a, b any
	json.Unmarshal(g, &a)
	json.Unmarshal(want, &b)
	if !reflect.DeepEqual(a, b) {
		t.Errorf("%s:\n got %s\nwant %s", what, g, want)
	}
}

func TestMatchesNode(t *testing.T) {
	gitEnv(t)
	raw, err := os.ReadFile("testdata/node.json")
	if err != nil {
		t.Fatal(err)
	}
	var scenarios []scenario
	if err := json.Unmarshal(raw, &scenarios); err != nil {
		t.Fatal(err)
	}
	for _, sc := range scenarios {
		t.Run(sc.Name, func(t *testing.T) {
			dir := repo(t, sc.Empty)
			target := &Target{Name: "Worker 1", Cwd: dir, Rel: "wt", WorktreeBase: sc.WorktreeBase}
			var mu sync.Mutex
			var toasts []string
			c := New(dir, sc.Base, func(id string) *Target {
				if id == "w1" {
					return target
				}
				return nil
			}, func(branch string) *PR {
				if branch == "has-pr" {
					return &PR{Number: 7, Url: "https://github.com/o/r/pull/7"}
				}
				return nil
			}, Events{
				State:         func(protocol.ChangesState, []string) {},
				Toast:         func(text, _ string) { mu.Lock(); toasts = append(toasts, text); mu.Unlock() },
				RefreshGitHub: func() {},
			})
			defer c.Stop()
			for i, s := range sc.Steps {
				mu.Lock()
				toasts = nil
				mu.Unlock()
				var got any
				switch {
				case s.Write != nil:
					p := filepath.Join(dir, s.Write[0])
					os.MkdirAll(filepath.Dir(p), 0o755)
					os.WriteFile(p, []byte(s.Write[1]), 0o644)
				case s.Rm != nil:
					os.Remove(filepath.Join(dir, *s.Rm))
				case s.Git != nil:
					mustGit(t, dir, s.Git...)
				case s.State:
					st := c.compute("w1", target)
					st.At = 0
					for i := range st.Files {
						if st.Files[i].Sig != "" {
							st.Files[i].Sig = "sig"
						}
					}
					got = st
				case s.Diff != nil:
					diff, truncated, why := c.Diff("w1", *s.Diff)
					if why != "" {
						got = why
					} else {
						got = map[string]any{"diff": diff, "truncated": truncated}
					}
				case s.File != nil:
					img := c.File("w1", *s.File, s.Side)
					if img.Error != "" {
						got = map[string]any{"status": img.Status, "error": img.Error}
					} else {
						got = map[string]any{"type": img.Type, "body": string(img.Body)}
					}
				case s.Commit != nil:
					got = orNull(c.Commit("w1", *s.Commit, "Ada", nil))
				case s.Discard != nil:
					var file *string
					json.Unmarshal(s.Discard, &file)
					// Discarding one file looks it up in the last list the window was sent.
					c.Watch("w1", "c1")
					waitForList(t, c)
					got = orNull(c.Discard("w1", file, "Ada"))
					c.Unwatch("w1", "c1")
				case s.PR != nil:
					got = orNull(c.PullRequest("w1", *s.PR, "body", "Ada", nil))
				}
				if s.Result == nil {
					continue
				}
				same(t, "step "+string(rune('0'+i)), got, s.Result)
				mu.Lock()
				if !reflect.DeepEqual(toasts, s.Toasts) && !(len(toasts) == 0 && len(s.Toasts) == 0) {
					t.Errorf("step %d toasts: got %q, want %q", i, toasts, s.Toasts)
				}
				mu.Unlock()
			}
		})
	}
}

func orNull(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func waitForList(t *testing.T, c *Changes) {
	t.Helper()
	for range 200 {
		c.mu.Lock()
		w := c.watches["w1"]
		ok := w != nil && w.last != nil
		c.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the window never got a list")
}

func TestImageType(t *testing.T) {
	for p, want := range map[string]string{"assets/showcase/hero.webp": "image/webp", "a/b/PHOTO.JPG": "image/jpeg", "x.jpeg": "image/jpeg", "icon.svg": "image/svg+xml", "favicon.ico": "image/x-icon"} {
		if got := ImageType(p); got != want {
			t.Errorf("%s: %q, want %q", p, got, want)
		}
	}
	for _, p := range []string{"README.md", "archive.zip", "png", ".png", "dir.png/file", "x.constructor", "x.__proto__", "x."} {
		if got := ImageType(p); got != "" {
			t.Errorf("%s: %q, want none", p, got)
		}
	}
}

func TestOutsideTheCheckoutIsRefused(t *testing.T) {
	gitEnv(t)
	dir := repo(t, false)
	root := filepath.Dir(dir)
	outside := filepath.Join(root, "outside")
	os.Mkdir(outside, 0o755)
	os.WriteFile(filepath.Join(outside, "secret.png"), []byte("secret"), 0o644)
	real, _ := filepath.EvalSymlinks(filepath.Join(dir, "assets", "logo.png"))
	if got := InsideCheckout(dir, "assets/logo.png"); got != real {
		t.Errorf("inside: %q, want %q", got, real)
	}
	for _, p := range []string{"../outside/secret.png", filepath.Join(outside, "secret.png"), "missing.png", "link/secret.png"} {
		if p == "link/secret.png" {
			os.Symlink(outside, filepath.Join(dir, "link"))
		}
		if got := InsideCheckout(dir, p); got != "" {
			t.Errorf("%s: %q, want none", p, got)
		}
	}
	// Even when the link itself is one of the worker's changes.
	c := New(dir, "main", func(string) *Target { return &Target{Name: "W", Cwd: dir} }, nil, Events{})
	if img := c.File("w1", "link/secret.png", "new"); img.Status != 404 {
		t.Errorf("through a link: %+v", img)
	}
}

func TestCollateOrdersAsLocaleCompare(t *testing.T) {
	got := []string{"z.txt", "B.txt", "a.txt", "_x.txt", "10.txt", "2.txt", "src/a_b.ts", "src/a.ts", "src/a-b.ts", "Z/y", "e.txt", "é.txt", "E.txt"}
	want := "_x.txt 10.txt 2.txt a.txt B.txt e.txt E.txt é.txt src/a_b.ts src/a-b.ts src/a.ts z.txt Z/y"
	for i := range got {
		for j := i + 1; j < len(got); j++ {
			if collate.Compare(got[j], got[i]) < 0 {
				got[i], got[j] = got[j], got[i]
			}
		}
	}
	if s := strings.Join(got, " "); s != want {
		t.Errorf("got  %s\nwant %s", s, want)
	}
}

func TestWatchersHearOfChangesAndActionsShowBusy(t *testing.T) {
	gitEnv(t)
	dir := repo(t, false)
	states := make(chan protocol.ChangesState, 16)
	c := New(dir, "main", func(string) *Target { return &Target{Name: "W", Cwd: dir} }, nil, Events{
		State:         func(s protocol.ChangesState, _ []string) { states <- s },
		Toast:         func(string, string) {},
		RefreshGitHub: func() {},
	})
	defer c.Stop()
	c.Watch("w1", "c1")
	if s := <-states; len(s.Files) != 0 {
		t.Fatalf("a clean checkout: %+v", s.Files)
	}
	os.WriteFile(filepath.Join(dir, "README.md"), []byte("changed\n"), 0o644)
	select {
	case s := <-states:
		if len(s.Files) != 1 || s.Files[0].Path != "README.md" {
			t.Fatalf("after an edit: %+v", s.Files)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no state after an edit")
	}
	if why := c.Commit("w1", "Edit", "Ada", nil); why != "" {
		t.Fatal(why)
	}
	sawBusy := false
	for {
		s := <-states
		if s.Busy != nil {
			sawBusy = true
			continue
		}
		if !sawBusy || len(s.Files) != 0 {
			t.Fatalf("after the commit: busy seen %v, %+v", sawBusy, s.Files)
		}
		break
	}
	c.UnwatchAll("c1")
	c.mu.Lock()
	n := len(c.watches)
	c.mu.Unlock()
	if n != 0 {
		t.Errorf("%d watches left", n)
	}
}
