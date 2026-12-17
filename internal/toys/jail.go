package toys

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// MaxPrisoners is how many prisoners are kept by name: the ones from before them are only a
// count, bones on the heap.
const MaxPrisoners = 200

// Jail is a floor's dungeon: every worker sent home on a map that keeps them, first to last
// (src/server/jail.ts). Saved in jail.json. The office's lock guards it.
type Jail struct {
	prisoners []protocol.Prisoner
	bones     float64
	file      string
	now       func() time.Time
}

func OpenJail(dataDir string, now func() time.Time) *Jail {
	if now == nil {
		now = time.Now
	}
	j := &Jail{prisoners: []protocol.Prisoner{}, file: filepath.Join(dataDir, "jail.json"), now: now}
	j.load()
	return j
}

func (j *Jail) State() protocol.JailState {
	return protocol.JailState{Prisoners: append([]protocol.Prisoner{}, j.prisoners...), Bones: j.bones}
}

// Add locks w up, as of now.
func (j *Jail) Add(w protocol.WorkerInfo, workedMs *float64) protocol.JailState {
	kept := j.prisoners[:0:0]
	for _, p := range j.prisoners {
		if p.Id != w.Id {
			kept = append(kept, p)
		}
	}
	p := protocol.Prisoner{Id: w.Id, Name: w.Name, Color: w.Color, At: ms(j.now())}
	if workedMs != nil && *workedMs > 0 {
		p.WorkedMs = workedMs
	}
	j.prisoners = append(kept, p)
	if over := len(j.prisoners) - MaxPrisoners; over > 0 {
		j.prisoners = append([]protocol.Prisoner{}, j.prisoners[over:]...)
		j.bones += float64(over)
	}
	j.save()
	return j.State()
}

func (j *Jail) load() {
	b, err := os.ReadFile(j.file)
	if err != nil {
		return
	}
	var s struct {
		Prisoners []map[string]any `json:"prisoners"`
		Bones     any              `json:"bones"`
	}
	if json.Unmarshal(b, &s) != nil {
		// A broken file just means an empty dungeon.
		return
	}
	var ok []protocol.Prisoner
	for _, p := range s.Prisoners {
		id, a := p["id"].(string)
		name, b := p["name"].(string)
		color, c := p["color"].(string)
		at, d := p["at"].(float64)
		if !a || !b || !c || !d {
			continue
		}
		q := protocol.Prisoner{Id: cut(id, 64), Name: cut(name, 64), Color: cut(color, 32), At: at}
		if w, isNum := p["workedMs"].(float64); isNum && w > 0 {
			q.WorkedMs = &w
		}
		ok = append(ok, q)
	}
	if len(ok) > MaxPrisoners {
		ok = ok[len(ok)-MaxPrisoners:]
	}
	if ok != nil {
		j.prisoners = ok
	}
	if n, isNum := s.Bones.(float64); isNum && n > 0 && n == math.Trunc(n) {
		j.bones = n
	}
}

func (j *Jail) save() {
	b, _ := json.MarshalIndent(struct {
		Prisoners []protocol.Prisoner `json:"prisoners"`
		Bones     float64             `json:"bones"`
	}{j.prisoners, j.bones}, "", "  ")
	_ = os.WriteFile(j.file, b, 0o600)
}
