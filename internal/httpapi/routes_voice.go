package httpapi

import (
	"io"
	"net/http"

	"github.com/kritnambutt/hive-deck/internal/voice"
)

// voiceRoute is the ears (internal/voice): dictation turned into text on this computer.
//
//	GET  /api/voice/status   whether it can hear (Settings › Setup installs what it needs: routes_deps.go)
//	POST /api/voice/warm     starts whisper-server ahead of the first phrase (?tidy=1: llama-server too)
//	POST /api/voice/hear     one phrase, as a 16 kHz mono WAV, back as text (?before= what was just said, ?tidy=1 to fix misheard words)
var voiceRoute = Route{Prefix: "/api/voice/", Handle: func(o *Office, r *Request) {
	if o.Voice == nil {
		Send(r.W, 404, map[string]string{"error": "This office has no ears"})
		return
	}
	switch r.R.Method + " " + r.Path {
	case "GET /api/voice/status":
		Send(r.W, 200, o.Voice.Status())
	case "POST /api/voice/warm":
		o.Voice.Warm()
		if r.R.URL.Query().Get("tidy") == "1" {
			o.Voice.WarmTidy()
		}
		Send(r.W, 200, map[string]bool{"ok": true})
	case "POST /api/voice/hear":
		wav, err := io.ReadAll(http.MaxBytesReader(r.W, r.R.Body, voice.MaxClip))
		if err != nil {
			Send(r.W, 413, map[string]string{"error": "A phrase is at most 30 seconds"})
			return
		}
		heard, err := o.Voice.Hear(r.R.Context(), wav, r.R.URL.Query().Get("before"), r.R.URL.Query().Get("tidy") == "1")
		if err != nil {
			Send(r.W, 503, map[string]string{"error": err.Error()})
			return
		}
		Send(r.W, 200, heard)
	default:
		Send(r.W, 404, map[string]string{"error": "Not found"})
	}
}}
