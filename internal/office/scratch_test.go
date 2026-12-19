package office

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScratchFloorIsMadeOnceAndKept(t *testing.T) {
	data, home := t.TempDir(), t.TempDir()
	b := newBuilding(data, t.TempDir())
	def, made, why := b.scratch("ada", home)
	if why != "" || !made {
		t.Fatalf("first: made %v why %q", made, why)
	}
	want := filepath.Join(home, "hive-deck-scratch")
	if !def.Scratch || def.Name != "No project" || def.ID != "no-project" || def.Dir != want || def.Repo != "" {
		t.Fatalf("def: %+v", def)
	}
	if st, err := os.Stat(want); err != nil || !st.IsDir() {
		t.Fatalf("scratch folder: %v", err)
	}
	// Asked again, it's the same floor; deleted by hand, its folder comes back.
	if err := os.RemoveAll(want); err != nil {
		t.Fatal(err)
	}
	again, made, why := b.scratch("bob", home)
	if why != "" || made || again.ID != def.ID || len(b.list()) != 1 {
		t.Fatalf("second: %+v made %v why %q list %v", again, made, why, b.list())
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("not made again: %v", err)
	}
	// It's kept: a new office over the same data folder still knows it as the scratch floor.
	if list := newBuilding(data, t.TempDir()).list(); len(list) != 1 || !list[0].Scratch {
		t.Fatalf("reloaded: %+v", list)
	}
}
