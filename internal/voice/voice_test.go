package voice

import (
	"context"
	"encoding/binary"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestMain runs this test binary as a stand-in whisper-server when asked to.
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_LLAMA") == "1" {
		fakeLlama(os.Args[1:])
		return
	}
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
		f, head, err := r.FormFile("file")
		if err != nil || r.FormValue("response_format") != "verbose_json" || lang != "auto" {
			http.Error(w, "bad request", 400)
			return
		}
		f.Close()
		l, prompt := r.FormValue("language"), r.FormValue("prompt")
		if log := os.Getenv("FAKE_WHISPER_LOG"); log != "" {
			lf, _ := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
			fmt.Fprintf(lf, "%s detect=%s noprobs=%s prompt=%s\n", l, r.FormValue("detect_language"), r.FormValue("no_language_probabilities"), prompt)
			lf.Close()
		}
		probs := r.FormValue("no_language_probabilities") != "true"
		// A short phrase (half a second) is one Whisper takes for Indonesian when it guesses.
		short := head.Size < 44+16000*2
		said := func(language, text, likely string) {
			if probs {
				fmt.Fprintf(w, `{"language":%q,"text":%q,"language_probabilities":%s}`, language, text, likely)
			} else {
				fmt.Fprintf(w, `{"language":%q,"text":%q}`, language, text)
			}
		}
		indonesian := `{"id":0.41,"ms":0.22,"th":0.19,"ja":0.08,"en":0.05}`
		switch {
		case l == "th" && !strings.HasPrefix(prompt, prompts["th"]):
			http.Error(w, "no prompt for Thai", 400)
		case l == "th" && head.Size == 44+12000*2:
			// "ทดสอบ" said quickly sounds like "ทะสอบ", unless what came before says otherwise.
			if strings.Contains(prompt, "ทดสอบ") {
				said("thai", " ทดสอบ", "{}")
			} else {
				said("thai", " ทะสอบ", "{}")
			}
		case l == "th" && short:
			said("thai", " อยากได้ประมาณว่า", "{}")
		case l == "auto" && short:
			said("indonesian", " Aman banget.", indonesian)
		case l == "auto" || l == "th":
			said("thai", " เปิด Safari [BLANK_AUDIO] แล้วหา test\n", `{"th":0.92,"en":0.03}`)
		case l == "ja":
			said("japanese", " 日本語", "{}")
		default:
			http.Error(w, "unexpected language "+l, 400)
		}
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
	e.Spoken = func() []string { return nil }
	t.Cleanup(e.Close)
	return e
}

func TestStatusSaysWhatsMissing(t *testing.T) {
	e := newEars(t, map[string]string{ServerEnv: "/nowhere/whisper-server"})
	s := e.Status()
	if s.Ready || s.Server != "" || s.Model != "" {
		t.Errorf("status %+v", s)
	}
	if _, err := e.Hear(context.Background(), wav(10), "", false); err == nil || !strings.Contains(err.Error(), "Settings › Setup") {
		t.Errorf("hearing with no server: %v", err)
	}
	if _, err := e.Hear(context.Background(), []byte("not a wav"), "", false); err == nil {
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
	heard, err := e.Hear(ctx, wav(16000), "", false)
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

func TestHearsAgainInTheLanguagesItListensFor(t *testing.T) {
	exe, _ := os.Executable()
	model := filepath.Join(t.TempDir(), "model.bin")
	os.WriteFile(model, []byte("ggml"), 0o600)
	t.Setenv("FAKE_WHISPER", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	log := filepath.Join(t.TempDir(), "asked")
	t.Setenv("FAKE_WHISPER_LOG", log)
	asked := func() []string {
		b, _ := os.ReadFile(log)
		os.Remove(log)
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}

	// A Mac with a Thai keyboard: Whisper's guess of Indonesian is heard again in Thai, straight
	// away, as Thai is the only one besides English.
	e := newEars(t, map[string]string{ServerEnv: exe, ModelEnv: model})
	e.Spoken = func() []string { return []string{"th"} }
	if got := e.Status().Languages; strings.Join(got, ",") != "th,en" {
		t.Errorf("listens for %v", got)
	}
	heard, err := e.Hear(ctx, wav(8000), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if heard.Text != "อยากได้ประมาณว่า" || heard.Language != "thai" {
		t.Errorf("heard %+v", heard)
	}
	if got := asked(); len(got) != 2 || got[0] != "auto detect=false noprobs=true prompt=" || !strings.HasPrefix(got[1], "th detect=false noprobs=false prompt=สวัสดี") {
		t.Errorf("asked whisper-server %q", got)
	}
	// A guess that's one of them stands, in one pass.
	if heard, err = e.Hear(ctx, wav(16000), "", false); err != nil || heard.Text != "เปิด Safari แล้วหา test" {
		t.Errorf("heard %+v, %v", heard, err)
	}
	if got := asked(); len(got) != 1 {
		t.Errorf("asked whisper-server %q", got)
	}

	// What was said before goes with the phrase, and helps it with a word it would mishear.
	e = newEars(t, map[string]string{ServerEnv: exe, ModelEnv: model, LanguagesEnv: "th"})
	if heard, err = e.Hear(ctx, wav(12000), "", false); err != nil || heard.Text != "ทะสอบ" {
		t.Errorf("heard %+v, %v", heard, err)
	}
	if heard, err = e.Hear(ctx, wav(12000), "ทดสอบ ทดสอบ", false); err != nil || heard.Text != "ทดสอบ" {
		t.Errorf("heard %+v, %v", heard, err)
	}
	if got := asked(); len(got) != 2 || !strings.HasSuffix(got[1], " ทดสอบ ทดสอบ") {
		t.Errorf("asked whisper-server %q", got)
	}

	// With more than one besides English, it asks Whisper which of them is likeliest.
	e = newEars(t, map[string]string{ServerEnv: exe, ModelEnv: model, LanguagesEnv: "ja,th,en"})
	if heard, err = e.Hear(ctx, wav(8000), "", false); err != nil || heard.Text != "อยากได้ประมาณว่า" {
		t.Errorf("heard %+v, %v", heard, err)
	}
	if got := asked(); len(got) != 3 || got[1] != "auto detect=true noprobs=false prompt=" {
		t.Errorf("asked whisper-server %q", got)
	}

	// With every language allowed, Whisper's guess stands, wrong as it is.
	e = newEars(t, map[string]string{ServerEnv: exe, ModelEnv: model, LanguagesEnv: "auto"})
	e.Spoken = func() []string { return []string{"th"} }
	if heard, err = e.Hear(ctx, wav(8000), "", false); err != nil || heard.Text != "Aman banget." {
		t.Errorf("heard %+v, %v", heard, err)
	}

	// One language set: no guessing at all.
	e = newEars(t, map[string]string{ServerEnv: exe, ModelEnv: model, LanguagesEnv: "th"})
	if heard, err = e.Hear(ctx, wav(8000), "", false); err != nil || heard.Text != "อยากได้ประมาณว่า" {
		t.Errorf("heard %+v, %v", heard, err)
	}
}

func TestSpokenOnAMac(t *testing.T) {
	read := func(args ...string) string {
		switch args[len(args)-1] {
		case "AppleLanguages":
			return "(\n    \"en-TH\",\n    \"zh-Hans-TH\",\n    ja\n)\n"
		case "AppleEnabledInputSources":
			return `(
        {
        InputSourceKind = "Keyboard Layout";
        "KeyboardLayout ID" = 252;
        "KeyboardLayout Name" = ABC;
    },
        {
        InputSourceKind = "Keyboard Layout";
        "KeyboardLayout ID" = "-26628";
        "KeyboardLayout Name" = "Thai - Pattachote";
    },
        {
        "Bundle ID" = "com.apple.inputmethod.Korean";
        "Input Mode" = "com.apple.inputmethod.Korean.2SetKorean";
        InputSourceKind = "Input Mode";
    }
)`
		}
		return ""
	}
	got := spokenOnMac(read)
	if strings.Join(got, ",") != "en,zh,ja,th,ko,ko" {
		t.Errorf("spoken %v", got)
	}
	none := func(string) string { return "" }
	if got := SpokenLanguages(none, func() []string { return got }); strings.Join(got, ",") != "en,zh,ja,th,ko" {
		t.Errorf("languages %v", got)
	}
	if got := SpokenLanguages(none, func() []string { return []string{"th"} }); strings.Join(got, ",") != "th,en" {
		t.Errorf("languages %v", got)
	}
	if got := SpokenLanguages(none, nil); got != nil {
		t.Errorf("off a Mac: %v", got)
	}
	if got := SpokenLanguages(func(string) string { return "TH, en" }, nil); strings.Join(got, ",") != "th,en" {
		t.Errorf("from the setting: %v", got)
	}
}

func TestPick(t *testing.T) {
	probs := map[string]float64{"id": 0.41, "th": 0.19, "en": 0.05}
	for _, c := range []struct {
		langs []string
		want  string
	}{{[]string{"th", "en"}, "th"}, {[]string{"en", "th"}, "th"}, {[]string{"id", "th"}, ""}, {[]string{"fr"}, "fr"}, {nil, ""}} {
		if got := pick(c.langs, probs); got != c.want {
			t.Errorf("pick(%v) = %q, want %q", c.langs, got, c.want)
		}
	}
	if got := pick([]string{"th"}, nil); got != "" {
		t.Errorf("with no likelihoods: %q", got)
	}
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
