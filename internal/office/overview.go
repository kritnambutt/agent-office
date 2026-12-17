package office

// The building overview: every floor's workers, with what each has been through (internal/insight),
// for whoever has the overview open. They're told again, a moment after anything changes.

import (
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// overviewAfter is how long changes are gathered up before the watchers are told: workers change
// with every tool call.
const overviewAfter = 400 * time.Millisecond

func init() {
	handle(map[string]handler{
		"overview.watch": func(o *Office, c *Client, msg Msg) {
			c.overview = msg["on"] == true
			if c.overview {
				o.sendTo(c, protocol.OverviewMsg{T: "overview", Floors: o.overviewFloors()})
			}
		},
	})
}

func (o *Office) overviewFloors() []protocol.OverviewFloor {
	out := make([]protocol.OverviewFloor, 0, len(o.floors))
	for _, f := range o.floors {
		out = append(out, protocol.OverviewFloor{Floor: f.id, Workers: o.insight.View(f.workers.List())})
	}
	return out
}

// overviewChanged notes a worker's update (or, with gone, that it left), and the watchers hear in
// a moment. Called with the office's lock held.
func (o *Office) overviewChanged(info protocol.WorkerInfo, gone bool) {
	if gone {
		o.insight.OnWorkerGone(info.Id)
	} else {
		o.insight.OnWorker(info, nowMs())
	}
	if o.overviewTimer != nil {
		return
	}
	o.overviewTimer = time.AfterFunc(overviewAfter, func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.overviewTimer = nil
		var floors []protocol.OverviewFloor
		for _, c := range o.clients {
			if !c.overview {
				continue
			}
			if floors == nil {
				floors = o.overviewFloors()
			}
			o.sendTo(c, protocol.OverviewMsg{T: "overview", Floors: floors})
		}
	})
}
