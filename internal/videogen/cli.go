package videogen

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Main is `office-video` (agent-office office-video):
//
//	office-video list                       the generators, which one is used, and what each is missing
//	office-video use <id>                   use that one from now on
//	office-video generate --prompt "…" [--image start.png] [--out clip.mp4] [--seconds 3]
//	                      [--size 1280x704] [--quality draft|normal|best] [--seed n] [--with <id>]
func Main(argv []string, dataDir string, stdout, stderr io.Writer) int {
	home, _ := os.UserHomeDir()
	e := Env{DataDir: dataDir, Home: home}
	if len(argv) == 0 {
		argv = []string{"list"}
	}
	switch argv[0] {
	case "list":
		g, err := Pick(e, "")
		all, _, aerr := All(e)
		if aerr != nil {
			fmt.Fprintln(stderr, "office-video:", aerr)
			return 1
		}
		for _, x := range all {
			mark := "  "
			if err == nil && x.ID == g.ID {
				mark = "→ "
			}
			state := "ready"
			if x.Ready != "" {
				state = x.Ready
			}
			where := "this computer"
			if !x.Local {
				where = "elsewhere"
			}
			fmt.Fprintf(stdout, "%s%-12s %s (%s): %s\n", mark, x.ID, x.Title, where, state)
		}
		return 0
	case "use":
		if len(argv) != 2 {
			fmt.Fprintln(stderr, "usage: office-video use <id>")
			return 2
		}
		if err := Use(e, argv[1]); err != nil {
			fmt.Fprintln(stderr, "office-video:", err)
			return 1
		}
		fmt.Fprintln(stdout, "Using", argv[1])
		return 0
	case "generate":
		return generate(e, argv[1:], stdout, stderr)
	}
	fmt.Fprintln(stderr, "usage: office-video [list | use <id> | generate --prompt \"…\" …]")
	return 2
}

func generate(e Env, argv []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("office-video generate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	prompt := fs.String("prompt", "", "what happens in the clip")
	negative := fs.String("negative", "", "what to keep out")
	image := fs.String("image", "", "a picture to start from")
	out := fs.String("out", "", "the .mp4 to write (default: ./clip-<time>.mp4)")
	seconds := fs.Float64("seconds", 3.4, "how long, at most 5")
	size := fs.String("size", "1280x704", "WIDTHxHEIGHT, each a multiple of 32 (704x1280 stands up)")
	quality := fs.String("quality", "normal", "draft (fast, rough), normal or best (slow)")
	seed := fs.Int("seed", -1, "the same seed and words give the same clip")
	with := fs.String("with", "", "a generator other than the one in use")
	if err := fs.Parse(argv); err != nil {
		return 2
	}
	if strings.TrimSpace(*prompt) == "" {
		fmt.Fprintln(stderr, "office-video: --prompt says what happens in the clip")
		return 2
	}
	w, h, ok := parseSize(*size)
	if !ok {
		fmt.Fprintln(stderr, "office-video: --size is WIDTHxHEIGHT, each a multiple of 32, such as 1280x704")
		return 2
	}
	if *seconds <= 0 || *seconds > 5 {
		fmt.Fprintln(stderr, "office-video: --seconds is more than 0 and at most 5: make longer videos from several clips")
		return 2
	}
	if *image != "" {
		abs, err := filepath.Abs(*image)
		if err != nil || !fileThere(abs) {
			fmt.Fprintln(stderr, "office-video: there's no picture at", *image)
			return 2
		}
		*image = abs
	}
	if *out == "" {
		*out = "clip-" + time.Now().Format("20060102-150405") + ".mp4"
	}
	path, _ := filepath.Abs(*out)
	g, err := Pick(e, *with)
	if err != nil {
		fmt.Fprintln(stderr, "office-video:", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	fmt.Fprintf(stderr, "Making a %gs clip with %s…\n", *seconds, g.Title)
	start := time.Now()
	req := Request{Prompt: *prompt, Negative: *negative, Image: *image, Out: path, Width: w, Height: h, Seconds: *seconds, Seed: *seed, Quality: *quality}
	if err := Generate(ctx, g, req, stderr, stderr); err != nil {
		fmt.Fprintln(stderr, "office-video:", err)
		return 1
	}
	fmt.Fprintf(stdout, "%s (%s, %s)\n", path, g.ID, time.Since(start).Round(time.Second))
	return 0
}

func parseSize(s string) (int, int, bool) {
	a, b, ok := strings.Cut(strings.ToLower(s), "x")
	if !ok {
		return 0, 0, false
	}
	w, err1 := strconv.Atoi(a)
	h, err2 := strconv.Atoi(b)
	if err1 != nil || err2 != nil || w < 256 || h < 256 || w > 1920 || h > 1920 || w%32 != 0 || h%32 != 0 {
		return 0, 0, false
	}
	return w, h, true
}
