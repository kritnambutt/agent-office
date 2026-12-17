// Package videogen is `office-video`: agents make a video clip from words (and a picture to start
// from) with whichever video generator the person picked, the same command whatever is behind it.
// Wan 2.2 on this Mac comes built in (installed from Settings › Marketplace); anything else plugs in
// as a command in <office data>/video.json, so a paid service or another model can be added
// without changing the office:
//
//	{
//	  "use": "wan22-5b",
//	  "generators": [
//	    {"id": "my-veo", "title": "Veo through my own key",
//	     "command": ["/usr/local/bin/veo-clip", "--prompt", "{prompt}", "--image", "{image}", "--out", "{out}"]}
//	  ]
//	}
//
// A command's arguments may use {prompt}, {negative}, {image}, {out}, {width}, {height}, {seconds},
// {frames}, {seed} and {steps}; an argument whose only placeholder is empty is left out, along with
// the flag before it.
package videogen

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Request is one clip.
type Request struct {
	Prompt   string
	Negative string
	Image    string // a picture to start from, "" for none
	Out      string // the .mp4 to write
	Width    int
	Height   int
	Seconds  float64
	Seed     int // -1 for random
	Quality  string
}

// Generator makes clips.
type Generator struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Why     string   `json:"why,omitempty"`
	Command []string `json:"command,omitempty"`
	// Local ones run on this computer; the rest may cost money, which the person chose.
	Local bool `json:"local,omitempty"`
	// FPS is the frames a second it makes (for {frames}); 24 when 0.
	FPS int `json:"fps,omitempty"`
	// Ready is "" when it can run, or what's missing.
	Ready string `json:"-"`
}

// Env is where the office keeps things.
type Env struct {
	DataDir string
	Home    string
	// Look finds a command; exec.LookPath, then ~/.local/bin, when nil.
	Look func(string) string
}

func (e Env) look(name string) string {
	if e.Look != nil {
		return e.Look(name)
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	p := filepath.Join(e.Home, ".local", "bin", name)
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		return p
	}
	return ""
}

// WanModel is where Setup puts Wan 2.2 TI2V-5B's weights (internal/deps).
func WanModel(dataDir string) string {
	return filepath.Join(dataDir, "models", "wan2.2-ti2v-5b-mlx-q8")
}

// WanCommand is mlx-video's Wan generator, as uv installs it.
const WanCommand = "mlx_video.wan_2.generate"

// builtin is the generators that come with the office.
func builtin(e Env) []Generator {
	wan := Generator{
		ID: "wan22-5b", Title: "Wan 2.2 5B on this Mac", Local: true, FPS: 24,
		Why: "Text or a picture to 720p video, no sound, free. A 3-second clip takes several minutes on an M4 Pro.",
		Command: []string{e.look(WanCommand), "--model-dir", WanModel(e.DataDir), "--prompt", "{prompt}", "--negative-prompt", "{negative}",
			"--image", "{image}", "--width", "{width}", "--height", "{height}", "--num-frames", "{frames}", "--steps", "{steps}",
			"--seed", "{seed}", "--output-path", "{out}"},
	}
	switch {
	case wan.Command[0] == "":
		wan.Ready = "mlx-video isn't installed: Settings › Marketplace › Video generation"
	case !fileThere(filepath.Join(WanModel(e.DataDir), "model.safetensors")):
		wan.Ready = "Wan 2.2's weights aren't downloaded: Settings › Marketplace › Video generation"
	}
	return []Generator{wan}
}

func fileThere(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// Config is video.json.
type Config struct {
	Use        string      `json:"use,omitempty"`
	Generators []Generator `json:"generators,omitempty"`
}

func configPath(dataDir string) string { return filepath.Join(dataDir, "video.json") }

// ReadConfig reads video.json; none is an empty one.
func ReadConfig(dataDir string) (Config, error) {
	var c Config
	b, err := os.ReadFile(configPath(dataDir))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%s: %w", configPath(dataDir), err)
	}
	return c, nil
}

// All is every generator: the office's own, then video.json's (one of the same id replaces it).
func All(e Env) ([]Generator, Config, error) {
	c, err := ReadConfig(e.DataDir)
	out := builtin(e)
	for _, g := range c.Generators {
		if g.ID == "" || len(g.Command) == 0 {
			continue
		}
		if g.Title == "" {
			g.Title = g.ID
		}
		if !strings.Contains(g.Command[0], "/") {
			if p := e.look(g.Command[0]); p != "" {
				g.Command = append([]string{p}, g.Command[1:]...)
			} else {
				g.Ready = g.Command[0] + " isn't installed"
			}
		} else if !fileThere(g.Command[0]) {
			g.Ready = g.Command[0] + " isn't there"
		}
		if i := slices.IndexFunc(out, func(b Generator) bool { return b.ID == g.ID }); i >= 0 {
			out[i] = g
		} else {
			out = append(out, g)
		}
	}
	return out, c, err
}

// Pick is the generator to use: the one video.json names, else the first one that's ready.
func Pick(e Env, id string) (Generator, error) {
	all, c, err := All(e)
	if err != nil {
		return Generator{}, err
	}
	if id == "" {
		id = c.Use
	}
	if id != "" {
		i := slices.IndexFunc(all, func(g Generator) bool { return g.ID == id })
		if i < 0 {
			return Generator{}, fmt.Errorf("there's no video generator called %s (office-video list)", id)
		}
		return all[i], nil
	}
	for _, g := range all {
		if g.Ready == "" {
			return g, nil
		}
	}
	return all[0], nil
}

// Use makes id the generator agents get.
func Use(e Env, id string) error {
	all, c, err := All(e)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(all, func(g Generator) bool { return g.ID == id }) {
		return fmt.Errorf("there's no video generator called %s", id)
	}
	c.Use = id
	b, _ := json.MarshalIndent(c, "", "  ")
	if err := os.MkdirAll(e.DataDir, 0o700); err != nil {
		return err
	}
	tmp := configPath(e.DataDir) + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, configPath(e.DataDir))
}

// steps are the denoising steps for a quality: fewer is faster and rougher.
var steps = map[string]int{"draft": 10, "normal": 20, "best": 40}

// Args is the command for a request, its placeholders filled.
func (g Generator) Args(r Request) ([]string, error) {
	fps := g.FPS
	if fps == 0 {
		fps = 24
	}
	// Frames come in 4n+1 (Wan's rule, harmless elsewhere).
	frames := int(r.Seconds*float64(fps)/4+0.5)*4 + 1
	q := r.Quality
	if q == "" {
		q = "normal"
	}
	n, ok := steps[q]
	if !ok {
		return nil, fmt.Errorf("quality is draft, normal or best, not %s", q)
	}
	seed := ""
	if r.Seed >= 0 {
		seed = strconv.Itoa(r.Seed)
	}
	vals := map[string]string{
		"prompt": r.Prompt, "negative": r.Negative, "image": r.Image, "out": r.Out, "width": strconv.Itoa(r.Width),
		"height": strconv.Itoa(r.Height), "seconds": strconv.FormatFloat(r.Seconds, 'f', -1, 64), "frames": strconv.Itoa(frames),
		"seed": seed, "steps": strconv.Itoa(n),
	}
	var out []string
	for i, a := range g.Command {
		filled, empty := fill(a, vals)
		if empty {
			// Leave the flag before it out too: "--image" with nothing after it.
			if len(out) > 0 && i > 0 && strings.HasPrefix(g.Command[i-1], "-") {
				out = out[:len(out)-1]
			}
			continue
		}
		out = append(out, filled)
	}
	return out, nil
}

// fill puts the values in; empty is when the argument was only a placeholder whose value is "".
func fill(a string, vals map[string]string) (string, bool) {
	if strings.HasPrefix(a, "{") && strings.HasSuffix(a, "}") {
		if v, ok := vals[a[1:len(a)-1]]; ok {
			return v, v == ""
		}
	}
	for k, v := range vals {
		a = strings.ReplaceAll(a, "{"+k+"}", v)
	}
	return a, false
}

// Generate makes the clip, showing what the generator prints.
func Generate(ctx context.Context, g Generator, r Request, stdout, stderr io.Writer) error {
	if g.Ready != "" {
		return errors.New(g.Ready)
	}
	args, err := g.Args(r)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.Out), 0o755); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s failed: %w", g.Title, err)
	}
	if !fileThere(r.Out) {
		return fmt.Errorf("%s finished but wrote no %s", g.Title, r.Out)
	}
	return nil
}
