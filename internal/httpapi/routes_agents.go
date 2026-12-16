package httpapi

import (
	"strings"

	"github.com/kritnambutt/agent-office/internal/providers"
)

// modelsRoute is GET /api/agents/<provider>/models: the models the hire dialog offers for the
// providers whose CLI lists them (src/server/http/routes/agents.ts).
var modelsRoute = Route{Method: "GET", Prefix: "/api/agents/", Handle: func(o *Office, r *Request) {
	parts := strings.Split(strings.TrimPrefix(r.Path, "/api/agents/"), "/")
	var catalogue *providers.Catalogue
	if len(parts) == 2 && parts[1] == "models" {
		catalogue = o.Models[parts[0]]
	}
	if catalogue == nil {
		Send(r.W, 404, map[string]string{"error": "Not found"})
		return
	}
	models, err := catalogue.Get()
	if err != nil {
		m, _ := providers.MetaOf(parts[0])
		Send(r.W, 502, map[string]string{"error": "Could not load " + m.Name + " models"})
		return
	}
	if models == nil {
		models = []providers.ModelOption{}
	}
	Send(r.W, 200, map[string][]providers.ModelOption{"models": models})
}}
