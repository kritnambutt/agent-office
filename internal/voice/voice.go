// Package voice is the office's ears: speech to text on this computer with whisper.cpp, which works
// out the language by itself (Thai, English, or both in one sentence), from the languages this
// computer is set up for (langs.go). The office runs
// whisper.cpp's own server (`whisper-server`, which the Setup window builds: internal/deps) on loopback when
// someone first dictates, and stops it after a while of quiet to give the memory back. The page
// records the microphone, cuts it into phrases where you pause, and sends each one here as a WAV
// (src/client/ui/ears.ts).
//
// This is how Opensky (github.com/saadkamal/opensky, MIT) listens: a bundled whisper-server on
// 127.0.0.1, a random port and a secret path (every path it answers is under it, /load too), warmed up before the first phrase.
package voice

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Model is the whisper.cpp model the Setup window downloads (internal/deps): large-v3-turbo, quantized. It's the
// smallest that hears Thai well, and fast on Apple silicon.
const Model = "ggml-large-v3-turbo-q5_0.bin"

// ModelURL is where it comes from: whisper.cpp's own models on Hugging Face.
const ModelURL = "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/" + Model

// ModelEnv names a model file to use instead (any ggml whisper model, such as a smaller one).
const ModelEnv = "AGENT_OFFICE_WHISPER_MODEL"

// ServerEnv names the whisper-server binary, when it isn't on the PATH.
const ServerEnv = "AGENT_OFFICE_WHISPER_SERVER"

// minModel is the size under which a download is taken for a broken one.
const minModel = 30 << 20

// IdleAfter is how long the server stays up with nothing to hear.
const IdleAfter = 10 * time.Minute

// MaxClip is the most audio one phrase can be: 30 s of 16 kHz 16-bit mono, and its header.
const MaxClip = 30*16000*2 + 1024

// Status is what the page shows about the ears.
type Status struct {
	// Ready is true when a phrase can be heard now or after the server starts.
	Ready bool `json:"ready"`
	// Server is the whisper-server it found, "" when none.
	Server string `json:"server"`
	// Model is the model file, "" until there is one.
	Model string `json:"model"`
	// Running is whether the server is up now.
	Running bool `json:"running"`
	// Error is what went wrong last, for the person to read.
	Error string `json:"error,omitempty"`
	// Languages is what it listens for, as Whisper's codes ("th", "en"); none means any of Whisper's.
	Languages []string `json:"languages,omitempty"`
	// Tidy is the step that fixes misheard words (tidy.go).
	Tidy TidyStatus `json:"tidy"`
}

// Heard is one phrase as text.
type Heard struct {
	Text string `json:"text"`
	// Language is whisper's name for the language it heard, such as "thai" or "english".
	Language string `json:"language,omitempty"`
	// Heard is what Whisper wrote, when the tidying step changed it.
	Heard string `json:"heard,omitempty"`
	// TidyError is why the tidying step couldn't fix it, when it was asked to.
	TidyError string `json:"tidyError,omitempty"`
}

// Ears runs whisper-server for the office.
type Ears struct {
	// Dir keeps the model (<data>/voice).
	Dir string
	// Env reads the environment; os.Getenv when nil.
	Env func(string) string
	// LookPath finds a command; exec.LookPath when nil.
	LookPath func(string) (string, error)
	// Client talks to the server; http.DefaultClient when nil.
	Client *http.Client
	// Spoken is the languages this computer is set up for (langs.go); the Mac's settings when nil.
	Spoken func() []string

	mu       sync.Mutex
	lastErr  string
	cmd      *exec.Cmd
	base     string // http://127.0.0.1:port/secret: every path the server answers is under it
	exited   chan struct{}
	idle     *time.Timer
	starting chan struct{}
	langs    []string
	langsSet bool
	tidy     tidier
}

// New is the ears for an office whose data is in dataDir.
func New(dataDir string) *Ears { return &Ears{Dir: filepath.Join(dataDir, "voice")} }

func (e *Ears) env(k string) string {
	if e.Env != nil {
		return e.Env(k)
	}
	return os.Getenv(k)
}

func (e *Ears) client() *http.Client {
	if e.Client != nil {
		return e.Client
	}
	return http.DefaultClient
}

// languages is what it listens for (langs.go), read from the computer once; e.mu is held.
func (e *Ears) languages() []string {
	if !e.langsSet {
		spoken := e.Spoken
		if spoken == nil {
			spoken = macLanguages()
		}
		e.langs, e.langsSet = SpokenLanguages(e.env, spoken), true
	}
	return e.langs
}

// server is the whisper-server binary, or "".
func (e *Ears) server() string {
	if p := strings.TrimSpace(e.env(ServerEnv)); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
		return ""
	}
	look := e.LookPath
	if look == nil {
		look = exec.LookPath
	}
	if p, err := look("whisper-server"); err == nil {
		return p
	}
	// The one the Setup window builds (internal/deps), and Homebrew's, for an office started from
	// somewhere without them on the PATH (the desktop app).
	home, _ := os.UserHomeDir()
	for _, p := range []string{filepath.Join(home, ".local", "bin", "whisper-server"), "/opt/homebrew/bin/whisper-server", "/usr/local/bin/whisper-server"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

// model is the model file, or "" while there's none.
func (e *Ears) model() string {
	if p := strings.TrimSpace(e.env(ModelEnv)); p != "" {
		if _, err := os.Stat(p); err == nil {
			return p
		}
		return ""
	}
	p := filepath.Join(e.Dir, Model)
	if st, err := os.Stat(p); err == nil && st.Size() >= minModel {
		return p
	}
	return ""
}

// Status is where the ears are now.
func (e *Ears) Status() Status {
	tidy := e.TidyStatus()
	e.mu.Lock()
	defer e.mu.Unlock()
	s := Status{Server: e.server(), Model: e.model(), Running: e.cmd != nil, Error: e.lastErr, Languages: e.languages(), Tidy: tidy}
	s.Ready = s.Server != "" && s.Model != ""
	return s
}

// start brings the server up (once), and waits until it has loaded the model.
func (e *Ears) start(ctx context.Context) (string, error) {
	e.mu.Lock()
	if e.cmd != nil && e.starting == nil {
		base := e.base
		e.touch()
		e.mu.Unlock()
		return base, nil
	}
	if wait := e.starting; wait != nil {
		e.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		return e.start(ctx)
	}
	server, model := e.server(), e.model()
	if server == "" {
		e.mu.Unlock()
		return "", errors.New("whisper-server isn't installed: install Whisper in Settings › Setup, then try again")
	}
	if model == "" {
		e.mu.Unlock()
		return "", errors.New("the speech model isn't downloaded yet")
	}
	port, err := freePort()
	if err != nil {
		e.mu.Unlock()
		return "", err
	}
	secret := make([]byte, 16)
	_, _ = rand.Read(secret)
	path := "/" + hex.EncodeToString(secret)
	cmd := exec.Command(server, "-m", model, "--host", "127.0.0.1", "--port", strconv.Itoa(port), "-l", "auto", "--request-path", path, "-nt")
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		e.mu.Unlock()
		return "", fmt.Errorf("couldn't start whisper-server: %w", err)
	}
	exited := make(chan struct{})
	ready := make(chan struct{})
	root := "http://127.0.0.1:" + strconv.Itoa(port) + path
	e.cmd, e.base, e.exited, e.starting = cmd, root, exited, ready
	e.mu.Unlock()
	go func() {
		_ = cmd.Wait()
		close(exited)
		e.mu.Lock()
		if e.cmd == cmd {
			e.cmd = nil
		}
		e.mu.Unlock()
	}()

	err = e.waitUp(ctx, root, exited)
	e.mu.Lock()
	e.starting = nil
	close(ready)
	if err != nil {
		e.lastErr = err.Error()
		e.stopLocked()
		e.mu.Unlock()
		return "", err
	}
	e.lastErr = ""
	e.touch()
	base := e.base
	e.mu.Unlock()
	return base, nil
}

// waitUp waits for the server to answer, which it does once the model is loaded.
func (e *Ears) waitUp(ctx context.Context, root string, exited <-chan struct{}) error {
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-exited:
			return errors.New("whisper-server stopped as it started: check the model file")
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
		req, _ := http.NewRequestWithContext(ctx, "GET", root+"/health", nil)
		if resp, err := e.client().Do(req); err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return nil
			}
		}
	}
	return errors.New("whisper-server took too long to load the model")
}

// touch puts off the idle stop; e.mu is held.
func (e *Ears) touch() {
	if e.idle != nil {
		e.idle.Stop()
	}
	e.idle = time.AfterFunc(IdleAfter, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.stopLocked()
	})
}

func (e *Ears) stopLocked() {
	if e.idle != nil {
		e.idle.Stop()
		e.idle = nil
	}
	if e.cmd != nil && e.cmd.Process != nil {
		_ = e.cmd.Process.Kill()
	}
	e.cmd = nil
}

// Close stops the servers, as the office closes.
func (e *Ears) Close() {
	e.mu.Lock()
	e.stopLocked()
	e.mu.Unlock()
	e.tidy.mu.Lock()
	e.stopTidyLocked()
	e.tidy.mu.Unlock()
}

// Warm starts the server ahead of the first phrase, so it doesn't wait on the model loading.
func (e *Ears) Warm() {
	if !e.Status().Ready {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_, _ = e.start(ctx)
	}()
}

// Hear turns one phrase (a WAV) into text, in one of the languages it listens for: when Whisper
// guesses another, it hears the phrase again in the likeliest of those. before is what was said
// just ahead of it, which helps Whisper with a short phrase ("" for none). With tidy, the small
// model then fixes the words Whisper misheard (tidy.go).
func (e *Ears) Hear(ctx context.Context, wav []byte, before string, tidy bool) (Heard, error) {
	out, err := e.hear(ctx, wav, before)
	if err != nil || !tidy || out.Text == "" {
		return out, err
	}
	fixed, terr := e.Tidy(ctx, out.Text)
	if terr != nil {
		out.TidyError = terr.Error()
	}
	if fixed != out.Text {
		out.Heard, out.Text = out.Text, fixed
	}
	return out, nil
}

func (e *Ears) hear(ctx context.Context, wav []byte, before string) (Heard, error) {
	if len(wav) < 44 || string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return Heard{}, errors.New("that isn't a WAV")
	}
	base, err := e.start(ctx)
	if err != nil {
		return Heard{}, err
	}
	e.mu.Lock()
	langs := e.languages()
	e.mu.Unlock()
	before = lastRunes(Clean(before), maxBefore)
	if len(langs) == 1 {
		out, err := e.infer(ctx, base, wav, phrasing{lang: langs[0], before: before})
		out.Text = Clean(out.Text)
		return out, err
	}
	// Whisper's own guess first, without the likelihood of every language, which costs it a
	// second pass over the sound: it's only needed when the guess isn't one of the person's.
	out, err := e.infer(ctx, base, wav, phrasing{lang: "auto", before: before, noProbs: true})
	if err != nil {
		return Heard{}, err
	}
	if again := e.instead(ctx, base, wav, langs, out.Language); again != "" {
		if out, err = e.infer(ctx, base, wav, phrasing{lang: again, before: before}); err != nil {
			return Heard{}, err
		}
	}
	out.Text = Clean(out.Text)
	return out, nil
}

// maxBefore is how much of what came before goes with a phrase: Whisper keeps the end of a prompt
// that's too long, and a sentence or two is enough.
const maxBefore = 200

func lastRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[len(r)-n:])
}

// instead is the language to hear a phrase in again when Whisper's guess (its name, "thai") isn't
// one of langs, or "" when it is. With only English and one other, it's the other (English is
// the one Whisper rarely mistakes); else the likeliest of them, which takes asking Whisper.
func (e *Ears) instead(ctx context.Context, base string, wav []byte, langs []string, guessed string) string {
	if len(langs) == 0 {
		return ""
	}
	var others []string
	for _, code := range langs {
		if names[code] == guessed && guessed != "" {
			return ""
		}
		if code != "en" {
			others = append(others, code)
		}
	}
	if len(others) == 1 && len(langs) == 2 {
		return others[0]
	}
	probs, err := e.likelihoods(ctx, base, wav)
	if err != nil {
		return langs[0]
	}
	return pick(langs, probs)
}

// phrasing is how to ask for one phrase.
type phrasing struct {
	lang    string // "auto", or Whisper's code for the language
	before  string // what was said just ahead of it
	noProbs bool   // skip the likelihood of every language
	detect  bool   // only tell the language
}

// infer asks whisper-server for one phrase.
func (e *Ears) infer(ctx context.Context, base string, wav []byte, p phrasing) (Heard, error) {
	var out Heard
	err := e.post(ctx, base, wav, p, &out)
	return out, err
}

// likelihoods is how likely each language is for a phrase, by Whisper's code.
func (e *Ears) likelihoods(ctx context.Context, base string, wav []byte) (map[string]float64, error) {
	var out struct {
		Probs map[string]float64 `json:"language_probabilities"`
	}
	err := e.post(ctx, base, wav, phrasing{lang: "auto", detect: true}, &out)
	return out.Probs, err
}

func (e *Ears) post(ctx context.Context, base string, wav []byte, p phrasing, into any) error {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "phrase.wav")
	_, _ = fw.Write(wav)
	_ = mw.WriteField("response_format", "verbose_json")
	_ = mw.WriteField("temperature", "0")
	_ = mw.WriteField("language", p.lang)
	_ = mw.WriteField("prompt", strings.TrimSpace(prompts[p.lang]+" "+p.before))
	_ = mw.WriteField("no_language_probabilities", strconv.FormatBool(p.noProbs))
	_ = mw.WriteField("detect_language", strconv.FormatBool(p.detect))
	_ = mw.Close()
	req, _ := http.NewRequestWithContext(ctx, "POST", base+"/inference", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := e.client().Do(req)
	if err != nil {
		return fmt.Errorf("whisper-server didn't answer: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return fmt.Errorf("whisper-server answered %s: %s", resp.Status, strings.TrimSpace(string(raw)))
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("whisper-server's answer: %w", err)
	}
	return nil
}

// silences are what whisper writes for a phrase with no words in it.
var silences = []string{"[BLANK_AUDIO]", "[ Silence ]", "[silence]", "(silence)", "[MUSIC]", "[Music]", "(music)"}

// Clean is what was said: no timestamps' brackets, no silence markers, one line.
func Clean(text string) string {
	for _, s := range silences {
		text = strings.ReplaceAll(text, s, " ")
	}
	return strings.Join(strings.Fields(text), " ")
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}
