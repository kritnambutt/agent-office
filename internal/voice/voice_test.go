package voice

import (
	"context"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestMain runs this test binary as a stand-in whisper-server when asked to.
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_WHISPER") == "1" {
		fakeWhisper(os.Args[1:])
		return
	}
	os.Exit(m.Run())
}

// fakeWhisper answers as whisper-server does: /health, and /inference with a phrase in Thai.
func fakeWhisper(args []string) {
	var port, prefix, lang string
	for i := 0; i < len(args)-1; i++ {
		switch args[i] {
		case "--port":
			port = args[i+1]
		case "--request-path":
			prefix = args[i+1]
		case "-l":
			lang = args[i+1]
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc(prefix+"/health", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"status":"ok"}`) })
	mux.HandleFunc(prefix+"/inference", func(w http.ResponseWriter, r *http.Request) {
		f, _, err := r.FormFile("file")
		if err != nil || r.FormValue("response_format") != "verbose_json" || lang != "auto" {
			http.Error(w, "bad request", 400)
			return
		}
		f.Close()
		fmt.Fprint(w, `{"task":"transcribe","language":"thai","text":" เปิด Safari [BLANK_AUDIO] แล้วหา test\n"}`)
	})
	_ = http.ListenAndServe("127.0.0.1:"+port, mux)
}

func wav(samples int) []byte {
	b := make([]byte, 44+samples*2)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+samples*2))
	copy(b[8:], "WAVEfmt ")
	return b
}

func newEars(t *testing.T, env map[string]string) *Ears {
	t.Helper()
	e := New(t.TempDir())
	e.Env = func(k string) string { return env[k] }
	e.LookPath = func(string) (string, error) { return "", os.ErrNotExist }
	t.Cleanup(e.Close)
	return e
}

func TestStatusSaysWhatsMissing(t *testing.T) {
	e := newEars(t, map[string]string{ServerEnv: "/nowhere/whisper-server"})
	s := e.Status()
	if s.Ready || s.Server != "" || s.Model != "" || s.Install != "brew install whisper-cpp" {
		t.Errorf("status %+v", s)
	}
	if _, err := e.Hear(context.Background(), wav(10)); err == nil || !strings.Contains(err.Error(), "brew install whisper-cpp") {
		t.Errorf("hearing with no server: %v", err)
	}
	if _, err := e.Hear(context.Background(), []byte("not a wav")); err == nil {
		t.Error("heard something that isn't a WAV")
	}
}

func TestHearsAPhraseThroughWhisperServer(t *testing.T) {
	exe, _ := os.Executable()
	model := filepath.Join(t.TempDir(), "model.bin")
	os.WriteFile(model, []byte("ggml"), 0o600)
	t.Setenv("FAKE_WHISPER", "1")
	e := newEars(t, map[string]string{ServerEnv: exe, ModelEnv: model})
	if s := e.Status(); !s.Ready || s.Running {
		t.Fatalf("status %+v", s)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	heard, err := e.Hear(ctx, wav(16000))
	if err != nil {
		t.Fatal(err)
	}
	if heard.Text != "เปิด Safari แล้วหา test" || heard.Language != "thai" {
		t.Errorf("heard %+v", heard)
	}
	if !e.Status().Running {
		t.Error("the server isn't running after a phrase")
	}
	// Its paths are all under a secret, so other programs on the computer can't use it.
	resp, err := http.Get(strings.Split(e.base, "/")[0] + "//" + strings.Split(e.base, "/")[2] + "/health")
	if err == nil {
		resp.Body.Close()
		if resp.StatusCode == 200 {
			t.Error("health answers without the secret")
		}
	}
	e.Close()
	if e.Status().Running {
		t.Error("still running after Close")
	}
}

func TestSetupDownloadsTheModel(t *testing.T) {
	body := strings.Repeat("x", minModel+10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(body)))
		fmt.Fprint(w, body)
	}))
	defer srv.Close()
	e := newEars(t, map[string]string{})
	e.Client = srv.Client()
	e.Client.Transport = rewrite{srv.URL, http.DefaultTransport}
	if s := e.Setup(); !s.Downloading {
		t.Fatalf("setup %+v", s)
	}
	deadline := time.Now().Add(10 * time.Second)
	for e.Status().Downloading && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	s := e.Status()
	if s.Model != filepath.Join(e.Dir, Model) || s.Error != "" || s.Progress != 1 {
		t.Errorf("after the download %+v", s)
	}
}

// rewrite sends every request to the test server.
type rewrite struct {
	to   string
	next http.RoundTripper
}

func (r rewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	u := *req.URL
	u.Scheme, u.Host = "http", strings.TrimPrefix(r.to, "http://")
	req = req.Clone(req.Context())
	req.URL = &u
	req.Host = u.Host
	return r.next.RoundTrip(req)
}

func TestCleanTakesOutSilence(t *testing.T) {
	for in, want := range map[string]string{
		" [BLANK_AUDIO]\n": "",
		"hello   world\n":  "hello world",
		"[ Silence ] สวัสดี [MUSIC] ครับ": "สวัสดี ครับ",
	} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q", in, want)
		}
	}
}
