package office

// Sessions with no project, as Claude Code's desktop app has "Don't work in a project": they work in
// a scratch folder of the office's, ~/hive-deck-scratch, which is a floor like any other (named "No
// project", and marked so the harness shows it as no project). It's made the first time someone asks
// for it, and anyone can: the folder is the office's own, never one they name.

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"

	"github.com/kritnambutt/hive-deck/internal/protocol"
)

func init() {
	handle(map[string]handler{"floor.scratch": floorScratch})
}

// scratchName is the scratch floor's name, as the elevator and the harness show it.
const scratchName = "No project"

// scratchDir is where sessions with no project work; home "" is the home folder.
func scratchDir(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return filepath.Join(home, "hive-deck-scratch")
}

// scratch is the scratch floor, made (folder and all) if the building has none yet; made says it's
// new. home "" is the home folder.
func (b *Building) scratch(by, home string) (def FloorDef, made bool, why string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if i := slices.IndexFunc(b.defs, func(d FloorDef) bool { return d.Scratch }); i >= 0 {
		def = b.defs[i]
		// Deleted by hand since: made again, empty.
		if err := os.MkdirAll(def.Dir, 0o755); err != nil {
			return FloorDef{}, false, "Couldn't make the scratch folder: " + err.Error()
		}
		return def, false, ""
	}
	if len(b.defs)+len(b.cloning) >= maxFloors {
		return FloorDef{}, false, fmt.Sprintf("The building is full (%d floors): take a floor off to work with no project", maxFloors)
	}
	dir := scratchDir(home)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return FloorDef{}, false, "Couldn't make the scratch folder: " + err.Error()
	}
	def = b.newDef(scratchName, "", dir, by, true)
	def.Scratch = true
	b.defs = append(b.defs, def)
	b.save()
	return def, true, ""
}

// floorScratch takes c to the scratch floor, opening it first if it's new.
func floorScratch(o *Office, c *Client, _ Msg) {
	who := c.peer.Name
	def, made, why := o.building.scratch(who, "")
	if why != "" {
		o.warn(c, why)
		return
	}
	f := o.floor(def.ID)
	if f == nil {
		if f = o.openFloor(def); f == nil {
			o.warn(c, "Couldn't open the scratch folder's floor — see the office's log")
			return
		}
		// Everyone hears of the new floor now, not after floorsChanged's wait, so it's on the list
		// before c arrives on it.
		list := o.floorInfos()
		o.floorsSent = string(encode(list))
		o.broadcast(protocol.FloorsMsg{T: "floors", Floors: list}, "", false)
	}
	if made {
		log.Printf("  %s made the floor for sessions with no project (%s)", who, def.Dir)
	}
	o.goToFloor(c, f, nil)
}
