// Package voice is the office's ears: speech to text on this computer with whisper.cpp, which works
// out the language by itself (Thai, English, or both in one sentence). The office runs
// whisper.cpp's own server (`whisper-server`, from `brew install whisper-cpp`) on loopback when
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

// Model is the whisper.cpp model the office downloads: large-v3-turbo, quantized. It's the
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
	// Downloading the model: how far, 0..1.
	Downloading bool    `json:"downloading"`
	Progress    float64 `json:"progress"`
	// Running is whether the server is up now.
	Running bool `json:"running"`
	// Error is what went wrong last, for the person to read.
	Error string `json:"error,omitempty"`
	// Install is how to get whisper-server, when there's none.
	Install string `json:"install,omitempty"`
}

// Heard is one phrase as text.
type Heard struct {
	Text string `json:"text"`
	// Language is whisper's name for the language it heard, such as "thai" or "english".
	Language string `json:"language,omitempty"`
}

// Ears runs whisper-server for the office.
type Ears struct {
	// Dir keeps the model (<data>/voice).
	Dir string
	// Env reads the environment; os.Getenv when nil.
	Env func(string) string
	// LookPath finds a command; exec.LookPath when nil.
	LookPath func(string) (string, error)
	// Client downloads the model and talks to the server; http.DefaultClient when nil.
	Client *http.Client

	mu          sync.Mutex
	downloading bool
	progress    float64
	lastErr     string
	cmd         *exec.Cmd
	base        string // http://127.0.0.1:port/secret: every path the server answers is under it
	exited      chan struct{}
	idle        *time.Timer
	starting    chan struct{}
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
	// Homebrew's, for an office started from somewhere without it on the PATH (the desktop app).
	for _, p := range []string{"/opt/homebrew/bin/whisper-server", "/usr/local/bin/whisper-server"} {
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
	e.mu.Lock()
	defer e.mu.Unlock()
	s := Status{Server: e.server(), Model: e.model(), Downloading: e.downloading, Progress: e.progress, Running: e.cmd != nil, Error: e.lastErr}
	s.Ready = s.Server != "" && s.Model != ""
	if s.Server == "" {
		s.Install = "brew install whisper-cpp"
	}
	return s
}

// Setup downloads the model, in the background; Status follows it.
func (e *Ears) Setup() Status {
	e.mu.Lock()
	if e.downloading || e.model() != "" || strings.TrimSpace(e.env(ModelEnv)) != "" {
		e.mu.Unlock()
		return e.Status()
	}
	e.downloading, e.progress, e.lastErr = true, 0, ""
	e.mu.Unlock()
	go func() {
		err := e.download()
		e.mu.Lock()
		e.downloading = false
		if err != nil {
			e.lastErr = "Couldn't download the speech model: " + err.Error()
		}
		e.mu.Unlock()
	}()
	return e.Status()
}

func (e *Ears) download() error {
	if err := os.MkdirAll(e.Dir, 0o700); err != nil {
		return err
	}
	resp, err := e.client().Get(ModelURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s answered %s", ModelURL, resp.Status)
	}
	tmp, err := os.CreateTemp(e.Dir, Model+".*.part")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	total := resp.ContentLength
	var got int64
	buf := make([]byte, 1<<20)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := tmp.Write(buf[:n]); err != nil {
				tmp.Close()
				return err
			}
			got += int64(n)
			if total > 0 {
				e.mu.Lock()
				e.progress = float64(got) / float64(total)
				e.mu.Unlock()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			tmp.Close()
			return rerr
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if got < minModel || (total > 0 && got != total) {
		return fmt.Errorf("the download stopped at %d MB", got>>20)
	}
	return os.Rename(tmp.Name(), filepath.Join(e.Dir, Model))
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
		return "", errors.New("whisper-server isn't installed: run `brew install whisper-cpp`, then try again")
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

// Close stops the server, as the office closes.
func (e *Ears) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.stopLocked()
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

// Hear turns one phrase (a WAV) into text.
func (e *Ears) Hear(ctx context.Context, wav []byte) (Heard, error) {
	if len(wav) < 44 || string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return Heard{}, errors.New("that isn't a WAV")
	}
	base, err := e.start(ctx)
	if err != nil {
		return Heard{}, err
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "phrase.wav")
	_, _ = fw.Write(wav)
	_ = mw.WriteField("response_format", "verbose_json")
	_ = mw.WriteField("temperature", "0")
	_ = mw.Close()
	req, _ := http.NewRequestWithContext(ctx, "POST", base+"/inference", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := e.client().Do(req)
	if err != nil {
		return Heard{}, fmt.Errorf("whisper-server didn't answer: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return Heard{}, fmt.Errorf("whisper-server answered %s: %s", resp.Status, strings.TrimSpace(string(raw)))
	}
	var out Heard
	if err := json.Unmarshal(raw, &out); err != nil {
		return Heard{}, fmt.Errorf("whisper-server's answer: %w", err)
	}
	out.Text = Clean(out.Text)
	return out, nil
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
