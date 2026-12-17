package office

// The web servers workers start, for the 🌐 Services board, service tunnels and `agent-office
// tunnel` (createLateServices in src/server/office/services.ts): one scan covers every floor; each
// floor's board lists its own workers' servers.

import (
	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/services"
)

// openServices starts the scan, once the floors are open.
func (o *Office) openServices() {
	o.services = services.New(func() []services.Owner {
		o.mu.Lock()
		floors := append([]*Floor(nil), o.floors...)
		o.mu.Unlock()
		var out []services.Owner
		for _, f := range floors {
			for _, w := range f.workers.Owners() {
				out = append(out, services.Owner{WorkerID: w.WorkerID, Pid: w.Pid, Agent: w.Agent, Cwd: w.Cwd, Root: w.Root})
			}
		}
		return out
	}, func(items []protocol.ServiceInfo) {
		o.mu.Lock()
		for _, c := range o.clients {
			o.sendTo(c, protocol.ServicesMsg{T: "services", State: o.servicesState(o.floorOf(c), items)})
		}
		o.mu.Unlock()
		ports := make([]int, len(items))
		for i, s := range items {
			ports[i] = int(s.Port)
		}
		o.tailnet.Sync(ports)
	})
	o.http.Services = o.services.Lookup
	o.http.Forwards = o.forwards
	o.services.Start()
	o.tailnet.Start(func() []int {
		var ports []int
		for _, s := range o.services.List() {
			ports = append(ports, int(s.Port))
		}
		return ports
	})
}

// servicesState is floor f's board (nil: the lobby's, which has none); o.mu is held.
func (o *Office) servicesState(f *Floor, items []protocol.ServiceInfo) protocol.ServicesState {
	s := protocol.ServicesState{Items: []protocol.ServiceInfo{}, Port: float64(o.cfg.Port)}
	if f != nil {
		for _, it := range items {
			if _, ok := f.workers.Get(it.WorkerId); ok {
				s.Items = append(s.Items, it)
			}
		}
	}
	if o.cfg.DeployScript != "" {
		d := o.cfg.DeployScript
		s.Deploy = &d
	}
	if ssh := o.team.SSH(); ssh != "" {
		s.Ssh = &ssh
	}
	if o.cfg.Tailnet != "" {
		t := o.cfg.Tailnet
		s.Tailnet = &t
	}
	return s
}

// forward is a worker's web server, as `agent-office tunnel` shows it in its terminal.
type forward struct {
	Port    float64 `json:"port"`
	Title   string  `json:"title"`
	Command string  `json:"command"`
	Worker  *string `json:"worker,omitzero"`
	Floor   *string `json:"floor,omitzero"`
}

// forwards is every floor's servers: a port is the machine's, whichever floor its worker sits on.
func (o *Office) forwards() any {
	items := o.services.List()
	o.mu.Lock()
	defer o.mu.Unlock()
	out := []forward{}
	for _, s := range items {
		fw := forward{Port: s.Port, Title: s.Command, Command: s.Command}
		if s.Title != nil && *s.Title != "" {
			fw.Title = *s.Title
		}
		if f := o.workerFloor(s.WorkerId); f != nil {
			w, _ := f.workers.Get(s.WorkerId)
			name, floor := w.Name, f.def.Name
			fw.Worker, fw.Floor = &name, &floor
		}
		out = append(out, fw)
	}
	return struct {
		Port  int       `json:"port"`
		Items []forward `json:"items"`
	}{o.cfg.Port, out}
}
