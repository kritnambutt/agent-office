package deps

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/kritnambutt/hive-deck/internal/phone"
	"github.com/kritnambutt/hive-deck/internal/tscli"
	"github.com/kritnambutt/hive-deck/internal/voice"
)

// The features the needs are for, in the order the Setup window shows them.
const (
	ForTools     = "Installing tools"
	ForDictation = "Dictation"
	ForDownloads = "Downloads"
	ForPhone     = "Phone and public links"
	ForHands     = "Computer use"
)

// All is every need, on every system. A feature that needs something new adds it here.
func All() []Need {
	return []Need{
		{
			ID: "homebrew", Title: "Homebrew", Feature: ForTools, Kind: KindTool, OS: []string{"darwin"},
			Why:       "The Mac's package manager, which installs the rest. Its installer asks for your password, so it opens in Terminal.",
			Check:     func(e *Env) Found { return look(e, "brew") },
			Open:      openBrewInstaller,
			OpenLabel: "Install in Terminal",
		},
		{
			ID: "whisper-server", Title: "Whisper", Feature: ForDictation, Kind: KindTool, After: []string{"homebrew"},
			Why:   "Turns your voice into text on this computer, and works out the language by itself (Thai, English, or both).",
			Size:  "built here, about 2 minutes",
			Check: checkWhisper, Install: installWhisper,
		},
		{
			ID: "whisper-model", Title: "Whisper's speech model", Feature: ForDictation, Kind: KindModel,
			Why:   "large-v3-turbo, the smallest model that hears Thai well. Downloaded once; a stopped download picks up where it left off.",
			Size:  "550 MB",
			Check: checkModel, Install: installModel,
		},
		{
			ID: "llama-server", Title: "llama.cpp", Feature: ForDictation, Kind: KindTool, Optional: true, After: []string{"homebrew"},
			Why:   "Runs the small model that fixes words Whisper misheard, on this computer. Only for the 🎤 ⌄ menu's Fix misheard words.",
			Size:  "about 30 MB, with Homebrew",
			Check: checkLlama, Install: brewOnly("llama.cpp", "build llama.cpp, then set AGENT_OFFICE_LLAMA_SERVER"),
		},
		{
			ID: "tidy-model", Title: "Typhoon 2.5 (4B)", Feature: ForDictation, Kind: KindModel, Optional: true,
			Why:   "SCB 10X's Thai and English model (Apache 2.0) that fixes misheard words, such as ทะสอบ for ทดสอบ. Takes about 3 GB of memory while you dictate.",
			Size:  "2.5 GB",
			Check: checkTidyModel, Install: installTidyModel,
		},
		{
			ID: "yt-dlp", Title: "yt-dlp", Feature: ForDownloads, Kind: KindTool,
			Why:   "Lets agents download videos and sound from YouTube and a thousand other sites, and read their captions.",
			Size:  "about 35 MB",
			Check: func(e *Env) Found { return look(e, "yt-dlp") }, Install: installYtDlp,
		},
		{
			ID: "ffmpeg", Title: "ffmpeg", Feature: ForDownloads, Kind: KindTool, After: []string{"homebrew"},
			Why:   "Joins a video's picture and sound into one file, so downloads come in their best quality.",
			Size:  "about 100 MB with what it needs",
			Check: func(e *Env) Found { return look(e, "ffmpeg") }, Install: brewOnly("ffmpeg", "sudo apt install ffmpeg"),
		},
		{
			ID: "gallery-dl", Title: "gallery-dl", Feature: ForDownloads, Kind: KindTool,
			Why:   "Lets agents download pictures from Instagram, Pinterest, X, Reddit and many more.",
			Size:  "about 10 MB",
			Check: func(e *Env) Found { return look(e, "gallery-dl") }, Install: installGalleryDl,
		},
		{
			ID: "tailscale", Title: "Tailscale", Feature: ForPhone, Kind: KindApp, Optional: true,
			Why:       "Opens Hive Deck on your phone, and gives artifacts a public link, without opening your computer to the internet. Free for personal use.",
			Check:     checkTailscale,
			Open:      openTailscale,
			OpenLabel: "Open Tailscale",
		},
		{
			ID: "accessibility", Title: "Accessibility", Feature: ForHands, Kind: KindPermission, Optional: true, OS: []string{"darwin"},
			Why:       "Lets agents click and type for you, when you turn computer use on.",
			Check:     checkAccess(accessibility),
			Open:      askAccess(accessibility),
			OpenLabel: "Allow",
		},
		{
			ID: "screen-recording", Title: "Screen Recording", Feature: ForHands, Kind: KindPermission, Optional: true, OS: []string{"darwin"},
			Why:       "Lets agents see other apps' windows, when you turn computer use on.",
			Check:     checkAccess(screenRecording),
			Open:      askAccess(screenRecording),
			OpenLabel: "Allow",
		},
	}
}

func look(e *Env, name string) Found {
	if p := e.Look(name); p != "" {
		return Found{OK: true, Where: p}
	}
	return Found{Note: "Not installed"}
}

// ---- Homebrew -----------------------------------------------------------------------------------

// brewScript is Homebrew's own installer, as brew.sh gives it.
const brewScript = `/bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"`

func openBrewInstaller(e *Env) error {
	quoted := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(brewScript)
	return exec.Command("osascript", "-e", `tell application "Terminal" to activate`, "-e", `tell application "Terminal" to do script "`+quoted+`"`).Start()
}

// brewOnly installs a formula with Homebrew, the one way there is; elsewhere says how.
func brewOnly(formula, otherwise string) func(context.Context, *Env, *Job) error {
	return func(ctx context.Context, e *Env, j *Job) error {
		if e.Brew() == "" {
			if runtime.GOOS == "darwin" {
				return errors.New("install Homebrew first")
			}
			return fmt.Errorf("install it with your system's packages: %s", otherwise)
		}
		return e.BrewInstall(ctx, j, formula)
	}
}

// ---- Downloads ----------------------------------------------------------------------------------

// ytDlpRelease is where yt-dlp's own builds are: one file, nothing else needed.
const ytDlpRelease = "https://github.com/yt-dlp/yt-dlp/releases/latest/download/"

func ytDlpAsset() string {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "darwin/arm64", "darwin/amd64":
		return "yt-dlp_macos"
	case "linux/amd64":
		return "yt-dlp_linux"
	case "linux/arm64":
		return "yt-dlp_linux_aarch64"
	}
	return ""
}

func installYtDlp(ctx context.Context, e *Env, j *Job) error {
	if e.Brew() != "" {
		return e.BrewInstall(ctx, j, "yt-dlp")
	}
	asset := ytDlpAsset()
	if asset == "" {
		return fmt.Errorf("yt-dlp has no ready-made build for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	j.Step("Reading yt-dlp's checksums")
	sum, err := releaseSum(ctx, e, ytDlpRelease+"SHA2-256SUMS", asset)
	if err != nil {
		return err
	}
	j.Step("Downloading yt-dlp")
	dest := filepath.Join(e.BinDir(), "yt-dlp")
	if err := e.Download(ctx, j, ytDlpRelease+asset, dest, sum); err != nil {
		return err
	}
	return os.Chmod(dest, 0o755)
}

// releaseSum is a file's SHA-256 from a release's list of them ("<sum>  <name>" lines).
func releaseSum(ctx context.Context, e *Env, url, name string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", err
	}
	resp, err := e.client().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("%s answered %s", url, resp.Status)
	}
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			return f[0], nil
		}
	}
	return "", fmt.Errorf("%s has no checksum for %s", url, name)
}

func installGalleryDl(ctx context.Context, e *Env, j *Job) error {
	if e.Brew() != "" {
		return e.BrewInstall(ctx, j, "gallery-dl")
	}
	if uv := e.Look("uv"); uv != "" {
		j.Step("uv tool install gallery-dl")
		return e.Run(ctx, j, "", uv, "tool", "install", "gallery-dl")
	}
	if pipx := e.Look("pipx"); pipx != "" {
		j.Step("pipx install gallery-dl")
		return e.Run(ctx, j, "", pipx, "install", "gallery-dl")
	}
	return errors.New("installing gallery-dl takes Homebrew, uv or pipx, and none is here")
}

// ---- Dictation ----------------------------------------------------------------------------------

func checkModel(e *Env) Found {
	if e.Ears == nil {
		return Found{Note: "This office keeps no data"}
	}
	if st := e.Ears.Status(); st.Model != "" {
		return Found{OK: true, Where: st.Model}
	}
	return Found{Note: "Not downloaded"}
}

func installModel(ctx context.Context, e *Env, j *Job) error {
	if e.Ears == nil {
		return errors.New("this office keeps no data to put it in")
	}
	j.Step("Downloading " + voice.Model)
	return e.Download(ctx, j, voice.ModelURL, filepath.Join(e.Ears.Dir, voice.Model), "")
}

func checkLlama(e *Env) Found {
	if e.Ears == nil {
		return Found{Note: "This office keeps no data"}
	}
	if st := e.Ears.TidyStatus(); st.Server != "" {
		return Found{OK: true, Where: st.Server}
	}
	return Found{Note: "Not installed"}
}

func checkTidyModel(e *Env) Found {
	if e.Ears == nil {
		return Found{Note: "This office keeps no data"}
	}
	if st := e.Ears.TidyStatus(); st.Model != "" {
		return Found{OK: true, Where: st.Model}
	}
	return Found{Note: "Not downloaded"}
}

func installTidyModel(ctx context.Context, e *Env, j *Job) error {
	if e.Ears == nil {
		return errors.New("this office keeps no data to put it in")
	}
	j.Step("Downloading " + voice.TidyModel)
	return e.Download(ctx, j, voice.TidyModelURL, filepath.Join(e.Ears.Dir, voice.TidyModel), voice.TidyModelSum)
}

// ---- Tailscale ----------------------------------------------------------------------------------

func checkTailscale(e *Env) Found {
	bin := phone.Find()
	if bin == "" {
		return Found{Note: "Not installed"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	// tscli runs the Mac app's binary as the command line: started plainly from the desktop app,
	// it answers as the app instead ("The Tailscale GUI failed to start") and Setup said not connected.
	out, _ := tscli.Command(ctx, bin, "status", "--json").Output()
	var st struct{ BackendState string }
	_ = json.Unmarshal(out, &st)
	if st.BackendState == "Running" {
		return Found{OK: true, Where: "Connected"}
	}
	return Found{Where: bin, Note: "Installed, but not signed in or connected"}
}

func openTailscale(e *Env) error {
	if phone.Find() == "" {
		if runtime.GOOS == "darwin" {
			return e.open("https://tailscale.com/download/mac")
		}
		return e.open("https://tailscale.com/download")
	}
	if runtime.GOOS == "darwin" {
		return exec.Command("/usr/bin/open", "-a", "Tailscale").Start()
	}
	return errors.New("run `sudo tailscale up` to sign in")
}
