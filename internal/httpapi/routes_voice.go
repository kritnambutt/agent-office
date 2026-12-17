package httpapi

import (
	"io"
	"net/http"

	"github.com/kritnambutt/hive-deck/internal/accounts"
	"github.com/kritnambutt/hive-deck/internal/voice"
)

// voiceRoute is the ears (internal/voice): dictation turned into text on this computer.
//
//	GET  /api/voice/status   whether it can hear, and how far the model's download is
//	POST /api/voice/setup    downloads the model (whoever runs the office)
//	POST /api/voice/warm     starts whisper-server ahead of the first phrase
//	POST /api/voice/hear     one phrase, as a 16 kHz mono WAV, back as text
var voiceRoute = Route{Prefix: "/api/voice/", Handle: func(o *Office, r *Request) {
	if o.Voice == nil {
		Send(r.W, 404, map[string]string{"error": "This office has no ears"})
		return
	}
	switch r.R.Method + " " + r.Path {
	case "GET /api/voice/status":
		Send(r.W, 200, o.Voice.Status())
	case "POST /api/voice/setup":
		if a := r.Session; a != nil && a.Account != nil && a.Account.Role != accounts.RoleAdmin {
			Send(r.W, 403, map[string]string{"error": "Only whoever runs the office can download the speech model"})
			return
		}
		Send(r.W, 200, o.Voice.Setup())
	case "POST /api/voice/warm":
		o.Voice.Warm()
		Send(r.W, 200, map[string]bool{"ok": true})
	case "POST /api/voice/hear":
		wav, err := io.ReadAll(http.MaxBytesReader(r.W, r.R.Body, voice.MaxClip))
		if err != nil {
			Send(r.W, 413, map[string]string{"error": "A phrase is at most 30 seconds"})
			return
		}
		heard, err := o.Voice.Hear(r.R.Context(), wav)
		if err != nil {
			Send(r.W, 503, map[string]string{"error": err.Error()})
			return
		}
		Send(r.W, 200, heard)
	default:
		Send(r.W, 404, map[string]string{"error": "Not found"})
	}
}}
