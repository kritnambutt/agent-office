package videogen

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func env(t *testing.T) Env {
	return Env{DataDir: t.TempDir(), Home: t.TempDir(), Look: func(n string) string { return "/bin/" + n }}
}

func TestWanGetsItsFlagsAndLeavesOutWhatsEmpty(t *testing.T) {
	g := builtin(env(t))[0]
	args, err := g.Args(Request{Prompt: "a cat on a roof", Out: "/tmp/c.mp4", Width: 1280, Height: 704, Seconds: 3.4, Seed: -1, Quality: "draft"})
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(args, " ")
	for _, want := range []string{"/bin/" + WanCommand, "--prompt a cat on a roof", "--num-frames 81", "--steps 10", "--width 1280", "--height 704", "--output-path /tmp/c.mp4"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q isn't in %s", want, got)
		}
	}
	for _, gone := range []string{"--image", "--seed", "--negative-prompt"} {
		if strings.Contains(got, gone) {
			t.Errorf("%s is there with nothing after it: %s", gone, got)
		}
	}
	args, _ = g.Args(Request{Prompt: "p", Image: "/a.png", Out: "o.mp4", Width: 704, Height: 1280, Seconds: 1, Seed: 7})
	if got := strings.Join(args, " "); !strings.Contains(got, "--image /a.png") || !strings.Contains(got, "--seed 7") || !strings.Contains(got, "--num-frames 25") || !strings.Contains(got, "--steps 20") {
		t.Errorf("args %s", got)
	}
	if _, err := g.Args(Request{Quality: "ultra", Seconds: 1}); err == nil {
		t.Error("took a quality there isn't")
	}
}

func TestFramesAreFourNPlusOne(t *testing.T) {
	for _, s := range []float64{0.5, 1, 2.2, 3.4, 5} {
		args, _ := (Generator{Command: []string{"x", "{frames}"}, FPS: 24}).Args(Request{Seconds: s})
		var n int
		if _, err := fmt.Sscan(args[1], &n); err != nil || n%4 != 1 {
			t.Errorf("%gs gives %s frames", s, args[1])
		}
	}
}

func TestAGeneratorPlugsInAndIsPicked(t *testing.T) {
	e := env(t)
	if g, _ := Pick(e, ""); g.ID != "wan22-5b" || g.Ready == "" {
		t.Fatalf("picked %+v, which can't be ready without weights", g)
	}
	cfg := `{"generators":[{"id":"mine","title":"Mine","command":["clip","--text","{prompt}","--to","{out}"]}]}`
	if err := os.WriteFile(filepath.Join(e.DataDir, "video.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	// Nothing is ready to start with but mine, so it's the one.
	if g, _ := Pick(e, ""); g.ID != "mine" || g.Command[0] != "/bin/clip" {
		t.Errorf("picked %+v", g)
	}
	if err := Use(e, "wan22-5b"); err != nil {
		t.Fatal(err)
	}
	if g, _ := Pick(e, ""); g.ID != "wan22-5b" {
		t.Errorf("use didn't stick: %s", g.ID)
	}
	c, _ := ReadConfig(e.DataDir)
	if len(c.Generators) != 1 {
		t.Error("use lost the generators")
	}
	if err := Use(e, "nope"); err == nil {
		t.Error("used one there isn't")
	}
	if _, err := Pick(e, "nope"); err == nil {
		t.Error("picked one there isn't")
	}
}

func TestWanIsReadyOnceItsWeightsAreThere(t *testing.T) {
	e := env(t)
	dir := WanModel(e.DataDir)
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "model.safetensors"), []byte("x"), 0o644)
	if g := builtin(e)[0]; g.Ready != "" {
		t.Errorf("not ready: %s", g.Ready)
	}
	e.Look = func(string) string { return "" }
	if g := builtin(e)[0]; !strings.Contains(g.Ready, "mlx-video") {
		t.Errorf("ready without mlx-video: %q", g.Ready)
	}
}

func TestTheCommandMakesAClip(t *testing.T) {
	e := env(t)
	out := filepath.Join(t.TempDir(), "clip.mp4")
	script := filepath.Join(t.TempDir(), "fake")
	// A generator that writes what it was asked into the clip.
	_ = os.WriteFile(script, []byte("#!/bin/sh\nwhile [ $# -gt 0 ]; do if [ \"$1\" = --to ]; then echo made > \"$2\"; fi; shift; done\n"), 0o755)
	cfg := `{"use":"fake","generators":[{"id":"fake","command":["` + script + `","--text","{prompt}","--to","{out}"]}]}`
	_ = os.WriteFile(filepath.Join(e.DataDir, "video.json"), []byte(cfg), 0o600)
	var so, se bytes.Buffer
	if code := Main([]string{"generate", "--prompt", "rain", "--out", out}, e.DataDir, &so, &se); code != 0 {
		t.Fatalf("exit %d: %s", code, se.String())
	}
	if b, _ := os.ReadFile(out); string(b) != "made\n" || !strings.Contains(so.String(), out) {
		t.Errorf("clip %q, said %q", b, so.String())
	}
	for _, bad := range [][]string{{"generate"}, {"generate", "--prompt", "x", "--seconds", "9"}, {"generate", "--prompt", "x", "--size", "1000x700"}} {
		if code := Main(bad, e.DataDir, &so, &se); code != 2 {
			t.Errorf("%v exits %d", bad, code)
		}
	}
	so.Reset()
	if Main([]string{"list"}, e.DataDir, &so, &se) != 0 || !strings.Contains(so.String(), "→ fake") {
		t.Errorf("list: %s", so.String())
	}
}
