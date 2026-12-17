package deps

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTheBuiltInCatalogIsWhole(t *testing.T) {
	m := New(&Env{})
	c := builtin()
	if len(c.Presets) == 0 {
		t.Fatal("no presets")
	}
	inPreset := map[string]bool{}
	for _, p := range c.Presets {
		if p.Title == "" || p.Why == "" || len(p.Items) == 0 {
			t.Errorf("preset %s is missing something", p.ID)
		}
		for _, it := range p.Items {
			inPreset[it.Need] = true
			if needByID(m, it.Need) == nil {
				t.Errorf("preset %s has %s, which isn't a need", p.ID, it.Need)
			}
		}
	}
	for _, n := range m.Needs {
		if n.Pack != "" && !inPreset[n.ID] {
			t.Errorf("%s is only for presets, but none has it", n.ID)
		}
	}
}

func needByID(m *Manager, id string) *Need {
	for i := range m.Needs {
		if m.Needs[i].ID == id {
			return &m.Needs[i]
		}
	}
	return nil
}

func TestTheCatalogRefusesWhatCouldGoAnywhere(t *testing.T) {
	bad := []string{
		`{"skills":[{"id":"x","plugin":"p","repo":"https://evil.example/a/b","paths":["skills/x"]}]}`,
		`{"skills":[{"id":"x","plugin":"p","repo":"https://github.com/a/b","paths":["../x"]}]}`,
		`{"skills":[{"id":"x","plugin":"../p","repo":"https://github.com/a/b","paths":["skills/x"]}]}`,
		`{"skills":[{"id":"x","plugin":"p","repo":"https://github.com/a/b","paths":[]}]}`,
		`{"servers":[{"id":"s","name":"n","plugin":"p"}]}`,
		`{"servers":[{"id":"s","name":"n","plugin":"p","url":"http://plain.example"}]}`,
		`{"presets":[{"id":"Bad Name"}]}`,
	}
	for _, b := range bad {
		if _, err := ParseCatalog([]byte(b)); err == nil {
			t.Errorf("took %s", b)
		}
	}
}

func TestSetupLeavesOutWhatOnlyPresetsHave(t *testing.T) {
	m := New(&Env{LookPath: func(string) (string, error) { return "", errors.New("no") }})
	for _, it := range m.List() {
		if it.Kind == KindSkill || it.Kind == KindMCP || it.ID == "blender" {
			t.Errorf("Setup lists %s", it.ID)
		}
	}
	mk := m.Market()
	if len(mk.Presets) == 0 || len(mk.Skills) == 0 || len(mk.Servers) == 0 {
		t.Fatalf("market %+v", mk)
	}
}

func TestAPresetInstallsWhatsTickedAndRemovesItsOwn(t *testing.T) {
	f := &fake{have: map[string]bool{}}
	data := t.TempDir()
	tool, skill := f.need("tool"), f.need("extra")
	tool.Pack, skill.Pack = "pack", "pack"
	server := Need{ID: "srv", Title: "srv", Feature: "MCP servers", Kind: KindMCP, Pack: "pack", After: []string{"tool"},
		Check: checkServer("pack", "srv"), Remove: removeServer("pack", "srv"),
		Install: installServer("pack", "srv", CatalogServer{Command: "thing", Args: []string{"mcp"}, Env: map[string]string{"A": "1"}}.spec)}
	m := &Manager{
		Env:     &Env{DataDir: data, LookPath: func(n string) (string, error) { return "/opt/bin/" + n, nil }},
		Needs:   []Need{tool, skill, server},
		Catalog: &Catalog{Presets: []Preset{{ID: "pack", Title: "Pack", Items: []PresetItem{{Need: "tool"}, {Need: "srv"}, {Need: "extra", Off: true}}}}},
	}
	if err := m.Install("pack"); err != nil {
		t.Fatal(err)
	}
	wait(t, m)
	if got := strings.Join(f.ran, ","); got != "tool" {
		t.Errorf("ran %s", got)
	}
	b, err := os.ReadFile(filepath.Join(data, "custom", "plugins", "pack", "mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	var mcp struct {
		MCPServers map[string]struct {
			Command string
			Args    []string
			Env     map[string]string
		}
	}
	if err := json.Unmarshal(b, &mcp); err != nil || mcp.MCPServers["srv"].Command != "/opt/bin/thing" || mcp.MCPServers["srv"].Env["A"] != "1" {
		t.Errorf("mcp.json %s", b)
	}
	if _, err := os.Stat(filepath.Join(data, "custom", "plugins", "pack", "plugin.json")); err != nil {
		t.Error("no plugin.json")
	}
	v := m.Market().Presets[0]
	for _, it := range v.Items {
		if it.ID == "extra" && it.Picked {
			t.Error("extra starts ticked")
		}
		if it.ID == "srv" && (!it.Found.OK || !it.CanRemove) {
			t.Errorf("srv %+v", it)
		}
	}
	if err := m.Remove("pack"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(data, "custom", "plugins", "pack")); !os.IsNotExist(err) {
		t.Error("the empty plugin is still there")
	}
	if !f.have["tool"] {
		t.Error("removed the tool")
	}
}

func TestSkillsComeFromTheirFoldersOnly(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	repo := t.TempDir()
	for _, f := range []string{"skills/a/SKILL.md", "skills/a/scripts/run.mjs", "skills/b/SKILL.md", "big/blob.bin"} {
		p := filepath.Join(repo, f)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte("---\nname: x\n---\n"), 0o644)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "x"}} {
		if out, err := exec.Command(git, append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %s", err, out)
		}
	}
	data := t.TempDir()
	e := &Env{DataDir: data}
	j := &Job{}
	if err := installSkills("pack", "file://"+repo, []string{"skills/a"})(context.Background(), e, j); err != nil {
		t.Fatalf("%v %v", err, j.lines)
	}
	if f := checkSkills("pack", []string{"skills/a"})(e); !f.OK {
		t.Fatalf("%+v", f)
	}
	dir := filepath.Join(data, "custom", "plugins", "pack", "skills")
	if _, err := os.Stat(filepath.Join(dir, "a", "scripts", "run.mjs")); err != nil {
		t.Error("left out the skill's own files")
	}
	if _, err := os.Stat(filepath.Join(dir, "b")); err == nil {
		t.Error("took a skill it wasn't asked for")
	}
	if err := removeSkills("pack", []string{"skills/a"})(e); err != nil {
		t.Fatal(err)
	}
	if f := checkSkills("pack", []string{"skills/a"})(e); f.OK {
		t.Error("still there")
	}
}

func TestAPresetForAnotherSystemIsntOffered(t *testing.T) {
	for goos, want := range map[string]bool{"darwin": true, "linux": false} {
		m := New(&Env{LookPath: func(string) (string, error) { return "", errors.New("no") }})
		m.GOOS = goos
		has := slices.ContainsFunc(m.Market().Presets, func(p PresetView) bool { return p.ID == "video-generation" })
		if has != want {
			t.Errorf("on %s video generation is offered: %v", goos, has)
		}
	}
}
