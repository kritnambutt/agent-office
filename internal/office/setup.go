package office

// `agent-office setup` (src/server/setup.ts): where projects are cloned, signing the GitHub CLI in,
// and picking the first repositories to clone as floors. In a terminal it walks you through it;
// given --projects / --project / --local it does just that and asks nothing.

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/kritnambutt/agent-office/internal/config"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

// shown is how many repositories a list shows; typing a word narrows it down.
const shown = 12

// codeFolders are where people keep their code in their home folder: the first one there is the suggestion.
var codeFolders = []string{"Workspace", "workspace", "Developer", "code", "Code", "projects", "Projects", "repos", "src", "dev", "git", "GitHub", "github"}

const setupHelp = `agent-office setup — pick where projects are cloned and which ones are floors

Usage:
  agent-office setup [--projects <dir>] [--project <owner/repo>]... [--local <dir>]... [--home <dir>]

In a terminal it walks you through it: the workspace folder new projects are cloned
into, checkouts already on this machine to use as they are, signing the GitHub CLI
in, and picking repositories to clone as floors. Given --projects, --project or
--local it does just that and asks nothing, for scripts.

The office asks nothing as it starts: with no floors yet it opens on its elevator,
which does the same. Run this while the office is stopped; while it runs, use its
elevator and ⚙️ Settings.

Options:
      --home <dir>        The office to set up (default ~/agent-office, env AGENT_OFFICE_HOME)
      --projects <dir>    Clone new projects into <dir>/<owner>/<repo> from now on
      --project <repo>    Clone this repository (owner/name or a GitHub URL) as a floor.
                          Repeat it for more than one
      --local <dir>       Make the git checkout already in <dir> a floor, as it is:
                          nothing is cloned or moved. Repeat it for more than one
  -h, --help              Show this help
`

// Interactive says someone's at a terminal to answer questions.
func Interactive() bool {
	return term.IsTerminal(1) && term.IsTerminal(0) && os.Getenv("CI") == ""
}

type setup struct {
	b   *Building
	in  *bufio.Reader
	out io.Writer
}

// SetupCommand is `agent-office setup …`: the exit code.
func SetupCommand(args []string, cwd string, env config.Env, out, errOut io.Writer) int {
	home, projects := "", ""
	var repos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		value := func() (string, bool) {
			i++
			if i >= len(args) || strings.HasPrefix(args[i], "-") {
				fmt.Fprintf(errOut, "agent-office setup: %s needs a value\n", a)
				return "", false
			}
			return args[i], true
		}
		var ok = true
		var v string
		switch a {
		case "-h", "--help":
			fmt.Fprint(out, setupHelp)
			return 0
		case "--home":
			if v, ok = value(); ok {
				home, _ = filepath.Abs(v)
			}
		case "--projects":
			projects, ok = value()
		case "--project":
			if v, ok = value(); ok {
				repos = append(repos, v)
			}
		case "--local":
			if v, ok = value(); ok {
				abs, _ := filepath.Abs(v)
				repos = append(repos, abs)
			}
		default:
			fmt.Fprintf(errOut, "agent-office setup: unknown option %s\n\n%s", a, setupHelp)
			return 2
		}
		if !ok {
			return 2
		}
	}

	// The same office `agent-office` would start from here (see config.Load).
	dir, inProject := home, false
	if dir == "" {
		dir = config.OfficeHome(env)
		if func() bool { v, _ := env("AGENT_OFFICE_HOME"); return v == "" }() && cwd != dir && exists(filepath.Join(cwd, ".agent-office", "config.json")) {
			dir, inProject = cwd, true
		}
	}
	dataDir := filepath.Join(dir, ".agent-office")
	_ = os.MkdirAll(dataDir, 0o700)
	if officeRunning(dataDir) {
		fmt.Fprintf(errOut, "agent-office setup: the office in %s is running. Add projects from its elevator, and pick the workspace folder in ⚙️ Settings.\n", tildify(dir))
		return 1
	}
	projectsDefault := dir
	if inProject {
		h, _ := os.UserHomeDir()
		projectsDefault = filepath.Join(h, "agent-office")
	}
	b := newBuilding(dataDir, projectsDefault)
	b.terminal = true
	s := &setup{b: b, in: bufio.NewReader(os.Stdin), out: out}

	if projects != "" || len(repos) > 0 || !Interactive() {
		if projects == "" && len(repos) == 0 {
			fmt.Fprintln(errOut, "agent-office setup: nothing to do without a terminal to ask in. Pass --projects <dir>, --project <owner/repo> and/or --local <dir>.")
			return 2
		}
		code := 0
		if projects != "" {
			if err := b.setProjectsDir(projects, "agent-office setup"); err != "" {
				fmt.Fprintf(errOut, "agent-office setup: --projects: %s\n", err)
				return 1
			}
			fmt.Fprintf(out, "  📁 New projects are cloned into %s/<owner>/<repo>\n", b.projectsDirState().Dir)
		}
		for _, repo := range repos {
			if !s.addFloor(repo, "agent-office setup") {
				code = 1
			}
		}
		return code
	}

	// Ctrl+C quits at any question.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	go func() {
		<-sig
		fmt.Fprintln(out)
		os.Exit(130)
	}()
	floors := b.list()
	if len(floors) > 0 {
		names := []string{}
		for _, f := range floors {
			names = append(names, f.Name)
		}
		fmt.Fprintf(out, "\n  🏢 The office in %s has %d floor%s: %s.\n", tildify(dir), len(floors), plural(len(floors)), strings.Join(names, ", "))
	} else {
		fmt.Fprintf(out, "\n  🏢 The office in %s has no floors yet: every project is a floor of the building.\n", tildify(dir))
	}
	s.pickFolder()
	s.pickLocal()
	login := s.githubLogin(dataDir)
	if login == "" {
		fmt.Fprintln(out, "\n  Add projects from the elevator in the office once gh is ready (or run `agent-office setup` again).")
		return 0
	}
	s.pickProjects(login)
	return 0
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// ask is one question, answered with a line: "" when skipped with Enter or Ctrl+D.
func (s *setup) ask(question string) string {
	fmt.Fprint(s.out, question)
	line, err := s.in.ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(s.out)
	}
	return strings.TrimSpace(line)
}

func (s *setup) pickFolder() {
	now := s.b.projectsDirState()
	suggestion := now.Dir
	if !now.Custom {
		suggestion = tildify(suggestedFolder(s.b.projectsDir()))
	}
	fmt.Fprintln(s.out, "\n  📁 Where should the office clone your projects? Each one goes in <folder>/<owner>/<repo>.")
	for {
		answer := s.ask("     Folder [" + suggestion + "]: ")
		if answer == "" {
			answer = suggestion
		}
		err := s.b.setProjectsDir(answer, whoAmI())
		if err == "" {
			break
		}
		fmt.Fprintln(s.out, "     ✗ "+err)
	}
	fmt.Fprintf(s.out, "     ✓ %s/<owner>/<repo> (admins can change it in ⚙️ Settings)\n", s.b.projectsDirState().Dir)
}

// pickLocal makes checkouts already on this machine floors as they are: nothing cloned or moved.
func (s *setup) pickLocal() {
	fmt.Fprintln(s.out, "\n  📂 Projects already on this machine can be floors as they are, wherever they are:\n     nothing is cloned or moved, and the office keeps its own files out of them.")
	for {
		answer := s.ask("     A project's folder (like ~/code/my-app), one at a time. Enter goes on: ")
		if answer == "" {
			return
		}
		if !isLocalPath(answer) {
			fmt.Fprintln(s.out, "     ✗ Type the whole path, starting with ~/ or /")
		} else {
			s.addFloor(answer, whoAmI())
		}
	}
}

// suggestedFolder is where to suggest cloning projects: a code folder already in the home folder,
// else fallback.
func suggestedFolder(fallback string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return fallback
	}
	for _, name := range codeFolders {
		// The exact name: a case-insensitive file system answers for any case.
		entries, _ := os.ReadDir(home)
		if !slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == name }) {
			continue
		}
		if st, err := os.Stat(filepath.Join(home, name)); err == nil && st.IsDir() {
			return filepath.Join(home, name)
		}
	}
	return fallback
}

var ghSignedOut = regexp.MustCompile(`(?i)auth login|not logged in|authentication|bad credentials|HTTP 401`)

// githubLogin is who gh is signed in to GitHub as, after offering to sign it in: "" when there's
// no GitHub to use.
func (s *setup) githubLogin(cwd string) string {
	for tried := false; ; tried = true {
		cmd := exec.Command("gh", "api", "user", "--jq", ".login")
		cmd.Dir = cwd
		var stderr strings.Builder
		cmd.Stderr = &stderr
		outb, err := cmd.Output()
		if login := strings.TrimSpace(string(outb)); err == nil && login != "" {
			fmt.Fprintf(s.out, "\n  🐙 Signed in to GitHub as %s\n", login)
			return login
		}
		if errors.Is(err, exec.ErrNotFound) {
			how := "sudo apt install gh"
			switch runtime.GOOS {
			case "darwin":
				how = "brew install gh"
			case "windows":
				how = "winget install GitHub.cli"
			}
			fmt.Fprintf(s.out, "\n  🐙 The office clones projects with the GitHub CLI (gh), which isn't installed.\n     Install it (%s, or see https://cli.github.com), then run `gh auth login`.\n", how)
			return ""
		}
		why := strings.TrimSpace(stderr.String())
		if why == "" && err != nil {
			why = err.Error()
		}
		if !ghSignedOut.MatchString(why) || tried {
			lines := strings.Split(why, "\n")
			last := "gh failed"
			for i := len(lines) - 1; i >= 0; i-- {
				if lines[i] != "" {
					last = lines[i]
					break
				}
			}
			fmt.Fprintf(s.out, "\n  🐙 Couldn't reach GitHub with gh: %s\n", last)
			return ""
		}
		fmt.Fprintln(s.out, "\n  🐙 The office clones projects with the GitHub CLI (gh), and it isn't signed in.")
		if a := s.ask("     Sign in to GitHub now? [Y/n] "); strings.HasPrefix(strings.ToLower(a), "n") {
			return ""
		}
		login := exec.Command("gh", "auth", "login")
		login.Stdin, login.Stdout, login.Stderr = os.Stdin, os.Stdout, os.Stderr
		_ = login.Run()
	}
}

var number = regexp.MustCompile(`^\d+$`)

func (s *setup) pickProjects(login string) {
	fmt.Fprint(s.out, "     Asking GitHub for your repositories…")
	repos, err := s.b.repoChoices(false)
	fmt.Fprint(s.out, "\r\x1b[2K")
	if err != nil {
		fmt.Fprintf(s.out, "     ✗ Couldn't list your repositories: %s\n", err.Error())
	}
	list := repos[:min(len(repos), shown)]
	if len(list) > 0 {
		more := ""
		if len(repos) > shown {
			more = fmt.Sprintf(" (%d of %d; type a word to search)", shown, len(repos))
		}
		fmt.Fprintf(s.out, "\n  🛗 Your repositories, most recently pushed first%s:\n\n", more)
		s.printRepos(list)
	} else if len(repos) == 0 {
		fmt.Fprintln(s.out, "\n  🛗 No repositories to list. Type owner/name to clone any repository you can see.")
	}
	added := 0
	for {
		q := "\n  Pick a number, type owner/name or a word to search. Enter skips: "
		if added > 0 {
			q = "\n  Add another? A number, owner/name or a word to search. Enter opens the office: "
		}
		answer := s.ask(q)
		if answer == "" {
			return
		}
		pick := ""
		if number.MatchString(answer) {
			n, _ := strconv.Atoi(answer)
			if n < 1 || n > len(list) {
				fmt.Fprintf(s.out, "     ✗ There's no %s in the list\n", answer)
				continue
			}
			pick = list[n-1].Name
		} else if isLocalPath(answer) {
			pick = answer
		} else {
			pick = normalizeRepo(answer)
		}
		if pick == "" {
			q := strings.ToLower(answer)
			var matches []protocol.RepoChoice
			for _, r := range repos {
				desc := ""
				if r.Description != nil {
					desc = *r.Description
				}
				if strings.Contains(strings.ToLower(r.Name), q) || strings.Contains(strings.ToLower(desc), q) {
					matches = append(matches, r)
				}
			}
			if len(matches) == 0 {
				fmt.Fprintf(s.out, "     Nothing matches “%s”. Type owner/name to clone any repository.\n", answer)
				continue
			}
			list = matches[:min(len(matches), shown)]
			what := "ies match"
			if len(matches) == 1 {
				what = "y matches"
			}
			first := ""
			if len(matches) > shown {
				first = fmt.Sprintf(" (the first %d here)", shown)
			}
			fmt.Fprintf(s.out, "\n     %d repositor%s “%s”%s:\n\n", len(matches), what, answer, first)
			s.printRepos(list)
			continue
		}
		if s.addFloor(pick, login) {
			added++
		}
	}
}

// addFloor clones repo as a new floor (or uses the checkout in it, for a folder), saying how it went.
func (s *setup) addFloor(repo, by string) bool {
	local := isLocalPath(repo)
	def, why := s.b.add(repo, by, func(def FloorDef) {
		if !local {
			name := def.Repo
			if name == "" {
				name = repo
			}
			fmt.Fprintf(s.out, "     ⏳ Cloning %s into %s…\n", name, tildify(def.Dir))
		}
	}, "")
	if why != "" {
		fmt.Fprintln(s.out, "     ✗ "+why)
		return false
	}
	n := slices.IndexFunc(s.b.list(), func(f FloorDef) bool { return f.ID == def.ID }) + 1
	name := def.Repo
	if name == "" {
		name = def.Name
	}
	where := ""
	if local {
		where = ", in " + tildify(def.Dir)
	}
	fmt.Fprintf(s.out, "     ✓ %s is floor %d%s\n", name, n, where)
	return true
}

func (s *setup) printRepos(list []protocol.RepoChoice) {
	width := 99
	if w, _, err := term.GetSize(1); err == nil && w > 0 {
		width = max(40, w-1)
	}
	nameWidth := 0
	for _, r := range list {
		nameWidth = max(nameWidth, len([]rune(r.Name)))
	}
	nameWidth = min(40, nameWidth)
	floors := s.b.list()
	for i, r := range list {
		var note string
		if slices.ContainsFunc(floors, func(f FloorDef) bool { return sameRepo(f.Repo, r.Name) }) {
			note = "(a floor already)"
		} else {
			parts := []string{}
			if r.Private {
				parts = append(parts, "private")
			}
			if r.Description != nil && *r.Description != "" {
				parts = append(parts, *r.Description)
			}
			note = strings.Join(parts, " · ")
		}
		line := strings.TrimRight(fmt.Sprintf("    %2d. %-*s  %s", i+1, nameWidth, r.Name, note), " ")
		if rs := []rune(line); len(rs) > width {
			line = string(rs[:width-1]) + "…"
		}
		fmt.Fprintln(s.out, line)
	}
}

func whoAmI() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return "agent-office setup"
}

// officeRunning says whether an office is running from this data folder: its hook server is
// listening where it said it would.
func officeRunning(dataDir string) bool {
	b, err := os.ReadFile(filepath.Join(dataDir, "hook-port"))
	port, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || port == 0 {
		return false
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 800*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// cloneHere clones repo to dest in this terminal: git shows its progress, and ssh or git can ask
// here. It says what went wrong, if anything.
func cloneHere(repo, dest string) string {
	cmd := exec.Command("gh", "repo", "clone", repo, dest)
	cmd.Dir = filepath.Dir(dest)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return ""
	case errors.Is(err, exec.ErrNotFound):
		return "The GitHub CLI (gh) isn't installed on this machine"
	case errors.As(err, &exit):
		if ws := exit.ProcessState.String(); strings.HasPrefix(ws, "signal: ") {
			return fmt.Sprintf("Couldn't clone %s: gh stopped (%s)", repo, strings.TrimPrefix(ws, "signal: "))
		}
		return fmt.Sprintf("Couldn't clone %s: gh failed (exit %d)", repo, exit.ExitCode())
	}
	return "Couldn't run gh: " + err.Error()
}
