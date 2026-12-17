package httpapi

// The replay page's 🧠 Agents tab: each worker's profile off its event log (internal/agentstats),
// what it's on now, its tokens over time and the tools it used, and a floor's workers side by side.

import (
	"strings"

	"github.com/kritnambutt/agent-office/internal/agentstats"
	"github.com/kritnambutt/agent-office/internal/events"
)

// maxProfiled is how many of a floor's logs, the latest first, the side-by-side view reads.
const maxProfiled = 40

// profilesRoute is GET /api/profiles/<floor> (its workers side by side) and
// /api/profiles/<floor>/<worker> (one worker's profile).
var profilesRoute = Route{Method: "GET", Prefix: "/api/profiles/", Handle: func(o *Office, r *Request) {
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.Path, "/api/profiles/"), "/"), "/")
	var j *Journal
	for _, k := range o.journals() {
		if k.Floor == parts[0] && k.Store != nil {
			j = &k
			break
		}
	}
	if j == nil || len(parts) > 2 {
		Send(r.W, 404, map[string]string{"error": "Not found"})
		return
	}
	live := func(w string) bool { _, ok := j.Live[w]; return ok }
	if len(parts) == 2 {
		p, ok := profile(j.Store, parts[1])
		if !ok {
			Send(r.W, 404, map[string]string{"error": "No log for that worker"})
			return
		}
		if name, ok := j.Live[p.Worker]; ok && name != "" {
			p.Name = name
		}
		Send(r.W, 200, map[string]any{"profile": p, "live": live(p.Worker)})
		return
	}
	var ps []agentstats.Profile
	for _, l := range j.Store.List() {
		if len(ps) == maxProfiled {
			break
		}
		if p, ok := profile(j.Store, l.Worker); ok {
			if name, ok := j.Live[p.Worker]; ok && name != "" {
				p.Name = name
			}
			ps = append(ps, p)
		}
	}
	Send(r.W, 200, agentstats.Gather(ps, live))
}}

func profile(store *events.Store, worker string) (agentstats.Profile, bool) {
	if !store.Has(worker) {
		return agentstats.Profile{}, false
	}
	page, err := store.Read(worker, 0, 0, 0, 0)
	if err != nil {
		return agentstats.Profile{}, false
	}
	return agentstats.Fold(worker, page.Events), true
}
