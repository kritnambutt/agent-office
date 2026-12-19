package office

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// fakeGhClone puts a gh on PATH that knows Acme/App and clones it as a checkout with a commit.
func fakeGhClone(t *testing.T) {
	bin := t.TempDir()
	script := `#!/bin/sh
case "$1 $2" in
"repo view") echo '{"nameWithOwner":"Acme/App","isEmpty":false}' ;;
"repo clone")
  echo "Cloning into '$4'..." >&2
  git init -q -b main "$4" && git -C "$4" remote add origin https://github.com/Acme/App.git &&
  git -C "$4" -c user.name=t -c user.email=t@t commit -q --allow-empty -m First ;;
*) echo "unknown $*" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestAddCloneAndRemove(t *testing.T) {
	fakeGhClone(t)
	data, projects := t.TempDir(), t.TempDir()
	b := newBuilding(data, projects)
	var heard atomic.Int32
	def, why := b.add("https://github.com/acme/app", "ada", func(d FloorDef) {
		heard.Add(1)
		if len(b.pending()) != 1 || b.pending()[0].ID != "app" {
			t.Errorf("pending while cloning: %+v", b.pending())
		}
	}, "acct1")
	if why != "" {
		t.Fatal(why)
	}
	if heard.Load() != 1 || def.Repo != "Acme/App" || def.Dir != filepath.Join(projects, "Acme", "App") || def.Data != filepath.Join(data, "floors", "app") {
		t.Fatalf("def: %+v", def)
	}
	if len(b.pending()) != 0 || len(b.list()) != 1 {
		t.Fatalf("after: pending %v list %v", b.pending(), b.list())
	}
	if _, err := os.Stat(filepath.Join(data, "cloning.json")); err == nil {
		t.Fatal("cloning.json left behind")
	}
	if _, why := b.add("acme/APP", "bob", func(FloorDef) {}, ""); why != "acme/APP already has a floor" {
		t.Fatalf("twice: %q", why)
	}
	// Taken off, it's back where it was when added again: the clone is there already.
	if _, why := b.remove("app", "ada"); why != "" {
		t.Fatal(why)
	}
	makeFloorData(def.Data, def.Dir, def.Repo)
	again, why := b.add("Acme/App", "ada", func(FloorDef) {}, "")
	if why != "" || again.Data != def.Data {
		t.Fatalf("again: %+v %q", again, why)
	}
	if got := newBuilding(data, projects).list(); len(got) != 1 || got[0].Repo != "Acme/App" {
		t.Fatalf("saved: %+v", got)
	}
}

func TestCloneInTheWay(t *testing.T) {
	fakeGhClone(t)
	data, projects := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(projects, "Acme", "App", "stuff"), 0o755)
	b := newBuilding(data, projects)
	if _, why := b.add("acme/app", "ada", func(FloorDef) {}, ""); !strings.HasSuffix(why, "isn't a checkout of Acme/App — move it out of the way first") {
		t.Fatalf("why: %q", why)
	}
	if len(b.list()) != 0 || len(b.pending()) != 0 {
		t.Fatal("a floor came of it")
	}
}

func TestAddPlainFolder(t *testing.T) {
	home := t.TempDir()
	plain := filepath.Join(home, "notes")
	if err := os.MkdirAll(filepath.Join(plain, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Any folder is a project: one without git is used as it is.
	if dir, err := localCheckoutDir(plain, home); err != nil || dir != plain {
		t.Fatalf("plain folder: %q %v", dir, err)
	}
	if _, err := localCheckoutDir("~/notes", home); err != nil {
		t.Fatalf("~/notes: %v", err)
	}
	// The home folder and the top of the disk hold everything else.
	for _, at := range []string{home, "~", "/"} {
		if _, err := localCheckoutDir(at, home); err == nil || !strings.Contains(err.Error(), "pick a project's own folder") {
			t.Errorf("%s: %v", at, err)
		}
	}
	// A folder inside a checkout isn't a project of its own.
	repo := filepath.Join(home, "app")
	if err := os.MkdirAll(filepath.Join(repo, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if dir, err := localCheckoutDir(repo, home); err != nil || dir != repo {
		t.Fatalf("checkout: %q %v", dir, err)
	}
	if _, err := localCheckoutDir(filepath.Join(repo, "web"), home); err == nil || !strings.Contains(err.Error(), "inside the checkout") {
		t.Fatalf("inside a checkout: %v", err)
	}
}
