package httpapi

// What the workers spent, off the event log: per worker, per model and per route (the CLI they run
// on) over a stretch of time, beside the office's ledger (usage.json), which has kept every day's
// total since before there was a log; and what squeeze and the code tools spared them
// (internal/savings), with the shell commands that went into their context uncut. New in the Go
// office.

import (
	"cmp"
	"slices"

	"github.com/kritnambutt/agent-office/internal/events"
	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/savings"
)

// LedgerView is the office's ledger as the spend route shows it.
type LedgerView struct {
	State protocol.UsageState
	Days  map[string]protocol.Usage
}

// SpendDay is one day of the ledger.
type SpendDay struct {
	Day string `json:"day"`
	protocol.Usage
}

// SpendWorker is what one worker spent in the stretch asked for.
type SpendWorker struct {
	Floor     string         `json:"floor"`
	FloorName string         `json:"floorName"`
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Provider  string         `json:"provider,omitempty"`
	Live      bool           `json:"live"`
	Total     events.Tally   `json:"total"`
	Models    []events.Tally `json:"models"`
}

// SpendRoute is what the workers on one route (claude, codex, opencode, antigravity…) spent.
type SpendRoute struct {
	Route   string       `json:"route"`
	Workers int          `json:"workers"`
	Total   events.Tally `json:"total"`
}

// SpendLedger is the ledger: its state and the days it keeps, the latest last.
type SpendLedger struct {
	protocol.UsageState
	Days []SpendDay `json:"days"`
}

// Spend is the answer to /api/spend.
type Spend struct {
	Since   int64          `json:"since,omitempty"`
	Until   int64          `json:"until,omitempty"`
	Total   events.Tally   `json:"total"`
	Models  []events.Tally `json:"models"`
	Routes  []SpendRoute   `json:"routes"`
	Workers []SpendWorker  `json:"workers"`
	Ledger  *SpendLedger   `json:"ledger,omitempty"`
	// Saved is what squeeze and the code tools spared the workers in the stretch.
	Saved savings.Report `json:"saved"`
}

// spendRoute is GET /api/spend?since=<ms>&until=<ms>: what every worker with a log spent then
// (all its log without them), per model, the most costly first, and the ledger.
var spendRoute = Route{Method: "GET", Paths: []string{"/api/spend"}, Handle: func(o *Office, r *Request) {
	if o.Journals == nil {
		Send(r.W, 404, map[string]string{"error": "Not found"})
		return
	}
	q := r.URL.Query()
	Send(r.W, 200, o.spend(num(q.Get("since")), num(q.Get("until"))))
}}

func (o *Office) spend(since, until int64) Spend {
	out := Spend{Since: since, Until: until, Models: []events.Tally{}, Routes: []SpendRoute{}, Workers: []SpendWorker{}, Saved: savings.Sum(nil)}
	byModel := map[string]*events.Tally{}
	byRoute := map[string]*SpendRoute{}
	names := map[string]string{}
	journals := o.journals()
	for _, f := range o.replayFloors() {
		var store *events.Store
		saved := ""
		for _, j := range journals {
			if j.Floor == f.ID {
				store, saved = j.Store, j.Savings
			}
		}
		if store == nil {
			continue
		}
		report := savings.Sum(savings.Read(saved, since, until))
		for _, w := range f.Workers {
			names[w.ID] = w.Name
			if page, err := store.Read(w.ID, 0, since, until, 0); err == nil {
				report.Slipped = savings.JoinSlips(report.Slipped, savings.Slipped(page.Events))
			}
		}
		out.Saved = out.Saved.Merge(report)
		for _, w := range f.Workers {
			models, err := store.Spent(w.ID, since, until)
			if err != nil || len(models) == 0 {
				continue
			}
			sw := SpendWorker{Floor: f.ID, FloorName: f.Name, ID: w.ID, Name: w.Name, Provider: w.Provider, Live: w.Live, Models: models}
			for _, m := range models {
				sw.Total.Add(m)
				t := byModel[m.Model]
				if t == nil {
					t = &events.Tally{Model: m.Model}
					byModel[m.Model] = t
				}
				t.Add(m)
			}
			out.Total.Add(sw.Total)
			out.Workers = append(out.Workers, sw)
			route := cmp.Or(w.Provider, "unknown")
			if byRoute[route] == nil {
				byRoute[route] = &SpendRoute{Route: route}
			}
			byRoute[route].Workers++
			byRoute[route].Total.Add(sw.Total)
		}
	}
	for _, t := range byModel {
		out.Models = append(out.Models, *t)
	}
	costly := func(a, b events.Tally) int {
		if c := cmp.Compare(b.Cost, a.Cost); c != 0 {
			return c
		}
		return cmp.Compare(b.Tokens(), a.Tokens())
	}
	slices.SortStableFunc(out.Models, func(a, b events.Tally) int {
		if c := costly(a, b); c != 0 {
			return c
		}
		return cmp.Compare(a.Model, b.Model)
	})
	slices.SortStableFunc(out.Workers, func(a, b SpendWorker) int { return costly(a.Total, b.Total) })
	for _, r := range byRoute {
		out.Routes = append(out.Routes, *r)
	}
	slices.SortStableFunc(out.Routes, func(a, b SpendRoute) int { return cmp.Or(costly(a.Total, b.Total), cmp.Compare(a.Route, b.Route)) })
	for i, l := range out.Saved.Workers {
		out.Saved.Workers[i].Name = names[l.Key]
	}
	if o.Ledger != nil {
		v := o.Ledger()
		l := &SpendLedger{UsageState: v.State, Days: []SpendDay{}}
		for day, u := range v.Days {
			l.Days = append(l.Days, SpendDay{Day: day, Usage: u})
		}
		slices.SortFunc(l.Days, func(a, b SpendDay) int { return cmp.Compare(a.Day, b.Day) })
		out.Ledger = l
	}
	return out
}
