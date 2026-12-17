package office

// The dog on every floor (src/server/ws/handlers/dog.ts); internal/dog decides what it does.

import (
	"strings"

	"github.com/kritnambutt/agent-office/internal/dog"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

func init() {
	handle(map[string]handler{
		"dog.pet": func(o *Office, c *Client, _ Msg) {
			if f := o.floorOf(c); f != nil {
				f.dog.Pet(c.peer)
			}
		},
		"dog.name":  dogName,
		"dog.breed": dogBreed,
		"dog.coat":  dogCoat,
	})
}

// openDog gives floor f its dog. Before its workers, so it hears about the ones who wake up needing input.
func (o *Office) openDog(f *Floor, dataDir string) {
	f.dog = dog.New(f.id, dataDir, dog.Env{
		Workers: func() []protocol.WorkerInfo {
			if f.workers == nil {
				return nil
			}
			return f.workers.List()
		},
		People: func() []protocol.PeerInfo {
			var on []protocol.PeerInfo
			for _, c := range o.clients {
				if o.floorOf(c) == f {
					on = append(on, c.peer)
				}
			}
			return on
		},
		Send: func(s protocol.DogState) { o.toFloor(f, protocol.DogMsg{T: "dog", Dog: s}, false) },
		Wing: func() int { return f.plan.wing() },
		Run: func(fn func()) {
			o.mu.Lock()
			defer o.mu.Unlock()
			fn()
		},
	})
}

func dogName(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	f := o.here(c)
	if f == nil {
		return
	}
	name := f.dog.Rename(str(msg["name"], 200))
	o.toastFloor(f, "🐶 "+who+" named the dog "+name, "info")
}

func dogBreed(o *Office, c *Client, msg Msg) {
	f := o.here(c)
	if f == nil || !f.dog.SetBreed(msg["breed"]) {
		return
	}
	o.toastFloor(f, "🐶 "+c.peer.Name+" made "+f.dog.Name()+" a "+dog.BreedName[f.dog.Breed()], "info")
}

func dogCoat(o *Office, c *Client, msg Msg) {
	f := o.here(c)
	if f == nil || !f.dog.SetCoat(msg["coat"]) {
		return
	}
	coat, _ := msg["coat"].(float64)
	o.toastFloor(f, "🐶 "+c.peer.Name+" gave "+f.dog.Name()+" a "+strings.ToLower(dog.CoatNames[int(coat)])+" coat", "info")
}
