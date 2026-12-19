package voice

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeLlama answers as llama-server does: /health, and a chat completion that fixes ทะสอบ, or,
// for a question, answers it (which the ears must throw away).
func fakeLlama(args []string) {
	var port, key string
	for i := 0; i < len(args)-1; i++ {
		switch args[i] {
		case "--port":
			port = args[i+1]
		case "--api-key":
			key = args[i+1]
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"status":"ok"}`) })
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			http.Error(w, "no key", 401)
			return
		}
		var in struct {
			Messages []struct{ Role, Content string }
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		said := in.Messages[len(in.Messages)-1].Content
		answer := strings.ReplaceAll(said, "ทะสอบ", "ทดสอบ")
		if strings.HasSuffix(said, "ไหม") {
			answer = "ได้ครับ นี่คือคำตอบยาวๆ ที่ไม่ได้ถูกถามให้เขียน แต่โมเดลก็ตอบมา"
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": answer}}}})
	})
	_ = http.ListenAndServe("127.0.0.1:"+port, mux)
}

func TestTidyFixesMisheardWords(t *testing.T) {
	exe, _ := os.Executable()
	dir := t.TempDir()
	model := filepath.Join(dir, "model.bin")
	llm := filepath.Join(dir, "llm.gguf")
	os.WriteFile(model, []byte("ggml"), 0o600)
	os.WriteFile(llm, []byte("gguf"), 0o600)
	t.Setenv("FAKE_WHISPER", "1")
	e := newEars(t, map[string]string{ServerEnv: exe, ModelEnv: model, LanguagesEnv: "th"})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Not set up: what Whisper heard, and why it wasn't fixed.
	if st := e.Status().Tidy; st.Ready {
		t.Errorf("tidy ready with nothing set up: %+v", st)
	}
	heard, err := e.Hear(ctx, wav(12000), "", true)
	if err != nil || heard.Text != "ทะสอบ" || !strings.Contains(heard.TidyError, "Settings › Setup") {
		t.Errorf("heard %+v, %v", heard, err)
	}

	e = newEars(t, map[string]string{ServerEnv: exe, ModelEnv: model, LanguagesEnv: "th", TidyServerEnv: fakeLlamaBin(t, exe), TidyModelEnv: llm})
	if st := e.Status().Tidy; !st.Ready {
		t.Fatalf("tidy status %+v", st)
	}
	heard, err = e.Hear(ctx, wav(12000), "", true)
	if err != nil || heard.Text != "ทดสอบ" || heard.Heard != "ทะสอบ" || heard.TidyError != "" {
		t.Errorf("heard %+v, %v", heard, err)
	}
	if !e.TidyStatus().Running {
		t.Error("llama-server isn't running after a phrase")
	}
	// Without asking, no fix.
	if heard, _ = e.Hear(ctx, wav(12000), "", false); heard.Text != "ทะสอบ" {
		t.Errorf("heard %+v", heard)
	}
	// An answer instead of a fix is thrown away.
	if got, err := e.Tidy(ctx, "ช่วยทำให้หน่อยได้ไหม"); err != nil || got != "ช่วยทำให้หน่อยได้ไหม" {
		t.Errorf("tidied to %q, %v", got, err)
	}
	e.Close()
	if e.TidyStatus().Running {
		t.Error("still running after Close")
	}
}

// fakeLlamaBin is a script that runs this test binary as llama-server.
func fakeLlamaBin(t *testing.T, exe string) string {
	p := filepath.Join(t.TempDir(), "llama-server")
	os.WriteFile(p, []byte("#!/bin/sh\nFAKE_LLAMA=1 exec \""+exe+"\" \"$@\"\n"), 0o700)
	return p
}

func TestFixedKeepsOnlySmallFixes(t *testing.T) {
	for _, c := range []struct{ text, answer, want string }{
		{"ทะสอบ ทะสอบ 1 2 3", "ทดสอบ ทดสอบ 1 2 3", "ทดสอบ ทดสอบ 1 2 3"},
		{"ทะสอบ", "\"ทดสอบ\"", "ทดสอบ"},
		{"ทะสอบ", "<think>hmm</think>\nทดสอบ", "ทดสอบ"},
		{"เปิด pull request ให้หน่อย", "เปิด pull request ให้หน่อย", "เปิด pull request ให้หน่อย"},
		{"เปิด pull request ให้หน่อย", "", "เปิด pull request ให้หน่อย"},
		{"วันนี้อากาศเป็นยังไง", "วันนี้อากาศดีมาก มีแดดและลมพัดเย็นสบายทั้งวัน", "วันนี้อากาศเป็นยังไง"},
		{"open the file", "Open the file.", "Open the file."},
		{"open the file", "เปิดไฟล์", "open the file"},
	} {
		if got := Fixed(c.text, c.answer); got != c.want {
			t.Errorf("Fixed(%q, %q) = %q, want %q", c.text, c.answer, got, c.want)
		}
	}
}
