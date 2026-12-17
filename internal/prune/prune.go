// Package prune is `agent-office prune` (src/server/prune.ts): it removes the worktrees and
// office/* branches that no worker of the office uses any more, keeping and listing anything that
// holds work.
package prune

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kritnambutt/agent-office/internal/worktrees"
)

var help = `agent-office prune — remove leftover worker worktrees and branches

Usage:
  agent-office prune [dir] [options]

Removes the worktrees under ` + worktrees.Dir + `/ (or, for a floor that keeps its
data in the office's folder, under ~/agent-office/.agent-office/floors/<floor>/worktrees/)
and the office/* branches that no worker of the office in [dir] (default: current
directory) uses any more.
Anything with uncommitted changes, or with commits that no remote has, is kept
and listed, so nothing is lost by accident. A worker across several projects has
worktrees of them in its own floor's workspace: they're kept while the office
there still lists it, and pruning each project clears them out after.

Options:
  -n, --dry-run   Show what would be removed and change nothing
  -f, --force     Remove leftovers even when they hold work
  -h, --help      Show this help
`

// workspaceFiles are the briefs the office writes in a workspace across repositories.
var workspaceFiles = []string{"AGENTS.md", "CLAUDE.md"}

type savedWorker struct {
	Name     string `json:"name"`
	Worktree *struct {
		Path, Branch, Made string
	} `json:"worktree"`
	Repos []struct {
		Path, Branch string
	} `json:"repos"`
}

// savedWorkers are the workers an office keeps in a floor's data folder.
func savedWorkers(dataDir string) []savedWorker {
	var out []savedWorker
	b, err := os.ReadFile(filepath.Join(dataDir, "workers.json"))
	if err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

// dataDirOf is where the floor for dir keeps its data: its own .agent-office, or the office's folder.
func dataDirOf(dir, officeHome string) string {
	var defs []struct {
		Dir  string `json:"dir"`
		Data string `json:"data"`
	}
	if b, err := os.ReadFile(filepath.Join(officeHome, ".agent-office", "floors.json")); err == nil && json.Unmarshal(b, &defs) == nil {
		for _, d := range defs {
			a, _ := filepath.Abs(d.Dir)
			if a == dir && filepath.IsAbs(d.Data) {
				return d.Data
			}
		}
	}
	return filepath.Join(dir, ".agent-office")
}

// workspaceLeft is what's left in a workspace folder: "empty" when it's only the brief, or the
// folders in it that are still git worktrees.
func workspaceLeft(abs string) (empty bool, trees []string, ok bool) {
	entries, err := os.ReadDir(abs)
	if err != nil {
		return false, nil, false
	}
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(abs, e.Name(), ".git")); err == nil {
			trees = append(trees, e.Name())
		}
	}
	if len(trees) > 0 {
		return false, trees, true
	}
	for _, e := range entries {
		if !slices.Contains(workspaceFiles, e.Name()) || !e.Type().IsRegular() {
			return false, nil, false
		}
	}
	return true, nil, true
}

func name(n string) string {
	if n == "" {
		return "a worker"
	}
	return n
}

// Run is `agent-office prune`: 0 when done, 1 when the dir is not a git repository, 2 for a usage error.
func Run(args []string, cwd, officeHome string, out, errOut io.Writer) int {
	dir, dryRun, force := cwd, false, false
	for _, a := range args {
		switch {
		case a == "-h" || a == "--help":
			fmt.Fprint(out, help)
			return 0
		case a == "-n" || a == "--dry-run":
			dryRun = true
		case a == "-f" || a == "--force":
			force = true
		case len(a) > 0 && a[0] == '-':
			fmt.Fprintf(errOut, "agent-office prune: unknown option %s\n\n%s", a, help)
			return 2
		default:
			dir, _ = filepath.Abs(a)
		}
	}
	if _, err := os.Stat(dir); err != nil {
		fmt.Fprintf(errOut, "agent-office prune: directory not found: %s\n", dir)
		return 2
	}
	if exec.Command("git", "-C", dir, "rev-parse", "--git-dir").Run() != nil {
		fmt.Fprintf(errOut, "agent-office prune: not a git repository: %s\n", dir)
		return 1
	}

	// Workers the office still has, awake or asleep, keep theirs: send them home from the office instead.
	ownerOfBranch, ownerOfPath := map[string]string{}, map[string]string{}
	dataDir := dataDirOf(dir, officeHome)
	root, _ := filepath.EvalSymlinks(dir)
	for _, w := range savedWorkers(dataDir) {
		if w.Worktree == nil {
			continue
		}
		ownerOfBranch[w.Worktree.Branch] = name(w.Name)
		if w.Worktree.Made != "" {
			ownerOfBranch[w.Worktree.Made] = name(w.Name)
		}
		ownerOfPath[filepath.Clean(w.Worktree.Path)] = name(w.Name)
		// Across repositories: the workspace folder its worktrees are in is its too.
		if len(w.Repos) > 0 {
			ownerOfPath[filepath.Clean(filepath.Dir(w.Worktree.Path))] = name(w.Name)
		}
	}

	trees := worktrees.New(dir, dataDir)
	home, err := filepath.EvalSymlinks(trees.Home)
	if err != nil {
		home, _ = filepath.Abs(trees.Home)
	}
	listed, branches, strays, elsewhere, err := trees.List()
	if err != nil {
		fmt.Fprintf(errOut, "agent-office prune: %s\n", worktrees.GitError(err))
		return 1
	}
	emptied := []string{}
	removed, kept := 0, 0
	line := func(status, what, why string) { fmt.Fprintf(out, "  %-12s %-32s %s\n", status, what, why) }
	keep := func(what, why string) {
		kept++
		line("kept", what, why)
	}
	drop := func(what, why string, act func() string) {
		e := ""
		if !dryRun {
			e = act()
		}
		if e != "" {
			kept++
			line("failed", what, e)
			return
		}
		removed++
		status := "removed"
		if dryRun {
			status = "would remove"
		}
		line(status, what, why)
	}
	rmAll := func(rel string) func() string {
		return func() string {
			if err := os.RemoveAll(filepath.Join(root, rel)); err != nil {
				return err.Error()
			}
			return ""
		}
	}

	dry := ""
	if dryRun {
		dry = " (dry run)"
	}
	fmt.Fprintf(out, "\n  agent-office prune — %s%s\n\n", dir, dry)
	withWorktree := map[string]bool{}
	for _, wt := range listed {
		if wt.Branch != "" {
			withWorktree[wt.Branch] = true
		}
		ref := worktrees.Ref{Path: wt.Path, Branch: wt.Branch}
		label := wt.Branch
		if wt.Branch == "" {
			ref.Branch, label = wt.Head, wt.Path+" (detached)"
		}
		owner := ownerOfBranch[wt.Branch]
		if wt.Branch == "" || owner == "" {
			owner = ownerOfPath[filepath.Clean(wt.Path)]
		}
		if owner != "" {
			keep(label, owner+"'s — send "+owner+" home from the office to clean it up")
			continue
		}
		work := worktrees.DescribeWork(trees.Inspect(ref, ""))
		if work != "" && !force {
			keep(label, work+" — --force removes it anyway")
			continue
		}
		why := "clean, nothing unpushed"
		if work != "" {
			why = work + " (forced)"
		}
		cleanup := worktrees.All
		if wt.Branch == "" {
			cleanup = worktrees.Worktree
		}
		drop(label, why, func() string { return trees.Remove(ref, cleanup) })
		if filepath.Dir(filepath.Join(root, wt.Path)) != home {
			emptied = append(emptied, filepath.Dir(wt.Path))
		}
	}
	// This project's worktrees in another floor's workspace, made for a worker there across repositories.
	for _, branch := range sortedKeys(elsewhere) {
		abs := elsewhere[branch]
		withWorktree[branch] = true
		sep := string(filepath.Separator)
		office := ""
		if at := strings.LastIndex(abs, sep+"worktrees"+sep); at >= 0 {
			office = abs[:at]
		}
		if office == "" || (filepath.Base(office) != ".agent-office" && filepath.Base(filepath.Dir(office)) != "floors") {
			keep(branch, "checked out at "+abs)
			continue
		}
		owner := ""
		for _, w := range savedWorkers(office) {
			mine := w.Worktree != nil && w.Worktree.Branch == branch
			for _, r := range w.Repos {
				mine = mine || r.Branch == branch
			}
			if mine {
				owner = name(w.Name)
				break
			}
		}
		if owner != "" {
			keep(branch, owner+"'s, in "+abs+" — send "+owner+" home from the office there to clean it up")
			continue
		}
		rel, _ := filepath.Rel(dir, abs)
		ref := worktrees.Ref{Path: rel, Branch: branch}
		work := worktrees.DescribeWork(trees.Inspect(ref, ""))
		if work != "" && !force {
			keep(branch, work+", in "+abs+" — --force removes it anyway")
			continue
		}
		why := "clean, nothing unpushed"
		if work != "" {
			why = work + " (forced)"
		}
		drop(branch, why+", in "+abs, func() string { return trees.Remove(ref, worktrees.All) })
	}
	for _, branch := range branches {
		if withWorktree[branch] {
			continue
		}
		if owner := ownerOfBranch[branch]; owner != "" {
			keep(branch, owner+"'s — its worktree is gone, but the office still lists the worker")
			continue
		}
		ref := worktrees.Ref{Branch: branch}
		work := worktrees.DescribeWork(trees.Inspect(ref, ""))
		if work != "" && !force {
			keep(branch, work+" — --force removes it anyway")
			continue
		}
		why := "branch only, its worktree was already gone"
		if work != "" {
			why = work + " (forced); its worktree was already gone"
		}
		drop(branch, why, func() string { return trees.Remove(ref, worktrees.All) })
	}
	folders := slices.Clone(strays)
	for _, e := range emptied {
		if empty, _, _ := workspaceLeft(filepath.Join(root, e)); empty && !slices.Contains(folders, e) {
			folders = append(folders, e)
		}
	}
	for _, rel := range folders {
		if owner := ownerOfPath[filepath.Clean(rel)]; owner != "" {
			keep(rel, owner+"'s folder")
			continue
		}
		empty, left, _ := workspaceLeft(filepath.Join(root, rel))
		switch {
		case len(left) > 0:
			// Worktrees of other projects: pruning those projects takes them out, with their own checks.
			keep(rel, "a workspace with worktrees of other projects in it ("+strings.Join(left, ", ")+") — run agent-office prune in those projects")
		case empty:
			drop(rel, "an empty workspace", rmAll(rel))
		case !force:
			keep(rel, "a folder git does not list as a worktree — --force deletes it")
		default:
			drop(rel, "a folder git did not list as a worktree (forced)", rmAll(rel))
		}
	}
	if len(listed) == 0 && len(branches) == 0 && len(strays) == 0 && len(elsewhere) == 0 {
		where, _ := filepath.Rel(root, home)
		if where == "" || where == "." {
			where = home
		}
		fmt.Fprintf(out, "  nothing under %s/ and no office/* branches — all clean\n", where)
	}
	to := "removed"
	if dryRun {
		to = "to remove"
	}
	fmt.Fprintf(out, "\n  %d %s, %d kept.\n\n", removed, to, kept)
	return 0
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
