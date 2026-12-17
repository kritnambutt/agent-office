package office

// Settings › Plugins › Import (plan PR 31): the office machine's own Claude Code, Codex, Cursor and
// Gemini CLI setup, shown first and written as a plugin only once an admin confirms with a name.

import (
	"os"
	"time"

	"github.com/kritnambutt/agent-office/internal/custom"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

// setupHome is the home folder an import reads; tests point it at a made-up one.
var setupHome = os.UserHomeDir

func init() {
	handle(map[string]handler{
		"custom.import.preview": customImportPreview,
		"custom.import":         customImport,
	})
}

// importScope is the folder an import writes to, and how a toast names it.
func (o *Office) importScope(c *Client, msg Msg) (dir, where string, ok bool) {
	switch msg["scope"] {
	case "machine":
		return custom.Dir(o.cfg.DataDir), "every floor", true
	case "floor":
		if f := o.floorOf(c); f != nil {
			return custom.Dir(f.def.dataDir()), f.def.Name, true
		}
	}
	return "", "", false
}

func (o *Office) readSetup(c *Client) (custom.Setup, bool) {
	if !c.admin {
		o.warn(c, "Only admins can import a setup")
		return custom.Setup{}, false
	}
	home, err := setupHome()
	if err != nil {
		o.warn(c, "The office can't find its machine's home folder to import from")
		return custom.Setup{}, false
	}
	return custom.ReadSetup(home, os.Getenv), true
}

// customImportPreview reads the setup and sends what it found to the admin who asked: { scope }.
func customImportPreview(o *Office, c *Client, msg Msg) {
	dir, _, ok := o.importScope(c, msg)
	if !ok {
		return
	}
	setup, ok := o.readSetup(c)
	if !ok {
		return
	}
	o.sendTo(c, protocol.ServerCustomImportPreviewMsg{T: "custom.import.preview", Preview: setup.Preview(custom.SuggestName(dir))})
}

// customImport reads the setup again and writes it as a plugin: { scope, name }.
func customImport(o *Office, c *Client, msg Msg) {
	dir, where, ok := o.importScope(c, msg)
	if !ok {
		return
	}
	setup, ok := o.readSetup(c)
	if !ok {
		return
	}
	name, _ := msg["name"].(string)
	if err := setup.Write(dir, name, time.Now()); err != nil {
		o.warn(c, err.Error())
		return
	}
	o.repaintFromPlugins()
	o.sendTo(c, protocol.CustomMsg{T: "custom", State: o.customState(c)})
	o.toastAll("🧩 "+c.peer.Name+" imported the machine's agent setup as the "+name+" plugin for "+where+": new sessions get it", "info")
}
