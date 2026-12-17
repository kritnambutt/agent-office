package agentstats

import (
	"cmp"
	"slices"
	"strings"
)

// Row is one worker beside the others on its floor.
type Row struct {
	Worker    string  `json:"worker"`
	Name      string  `json:"name,omitempty"`
	Provider  string  `json:"provider,omitempty"`
	Live      bool    `json:"live"`
	Last      int64   `json:"last"`
	Doing     string  `json:"doing,omitempty"`
	Tokens    float64 `json:"tokens"`
	Cost      float64 `json:"cost"`
	Context   float64 `json:"context"`
	ToolCalls int     `json:"toolCalls"`
	ToolFails int     `json:"toolFails"`
	Turns     Turns   `json:"turns"`
	Compacts  int     `json:"compacts"`
}

// Floor is a floor's workers side by side, and the tools they all used.
type Floor struct {
	Workers []Row  `json:"workers"`
	Tools   []Tool `json:"tools"`
	// Failing are the tools that failed most, as a share of their calls (at least 3 calls).
	Failing []Tool `json:"failing"`
}

// RowOf is a profile as one row of its floor.
func RowOf(p Profile, live bool) Row {
	r := Row{Worker: p.Worker, Name: p.Name, Provider: p.Provider, Live: live, Last: p.Last, Doing: p.Doing, Tokens: p.Total.Tokens(), Cost: p.Total.Cost, Context: p.Context, Turns: p.Turns, Compacts: len(p.Compacts)}
	for _, t := range p.Tools {
		r.ToolCalls += t.Calls
		r.ToolFails += t.Fails
	}
	return r
}

// Gather sets a floor's profiles side by side; live says which workers are at work now.
func Gather(ps []Profile, live func(string) bool) Floor {
	f := Floor{Workers: []Row{}, Tools: []Tool{}, Failing: []Tool{}}
	all := map[string]*Tool{}
	for _, p := range ps {
		f.Workers = append(f.Workers, RowOf(p, live(p.Worker)))
		for _, t := range p.Tools {
			a := tool(all, t.Name)
			a.Calls += t.Calls
			a.Fails += t.Fails
			a.TotalMs += t.TotalMs
			a.MaxMs = max(a.MaxMs, t.MaxMs)
		}
	}
	slices.SortFunc(f.Workers, func(a, b Row) int { return cmp.Or(cmp.Compare(b.Last, a.Last), strings.Compare(a.Worker, b.Worker)) })
	for _, t := range all {
		f.Tools = append(f.Tools, *t)
		if t.Calls >= 3 && t.Fails > 0 {
			f.Failing = append(f.Failing, *t)
		}
	}
	slices.SortFunc(f.Tools, func(a, b Tool) int { return cmp.Or(cmp.Compare(b.Calls, a.Calls), strings.Compare(a.Name, b.Name)) })
	slices.SortFunc(f.Failing, func(a, b Tool) int {
		return cmp.Or(cmp.Compare(float64(b.Fails)/float64(b.Calls), float64(a.Fails)/float64(a.Calls)), strings.Compare(a.Name, b.Name))
	})
	if len(f.Tools) > 20 {
		f.Tools = f.Tools[:20]
	}
	if len(f.Failing) > 8 {
		f.Failing = f.Failing[:8]
	}
	return f
}
