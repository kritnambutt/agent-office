// Package office is the office's live side: the browsers connected over the WebSocket, who they are
// and where they stand, the building's floors and going between them, and chat.
// It grows a part at a time as the server is ported.
package office

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/kritnambutt/hive-deck/internal/arcade"
	"github.com/kritnambutt/hive-deck/internal/artifacts"
	"github.com/kritnambutt/hive-deck/internal/github"
	"github.com/kritnambutt/hive-deck/internal/push"
	"github.com/kritnambutt/hive-deck/internal/schedule"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/kritnambutt/hive-deck/internal/auth"
	"github.com/kritnambutt/hive-deck/internal/code"
	"github.com/kritnambutt/hive-deck/internal/config"
	"github.com/kritnambutt/hive-deck/internal/httpapi"
	"github.com/kritnambutt/hive-deck/internal/insight"
	"github.com/kritnambutt/hive-deck/internal/limits"
	"github.com/kritnambutt/hive-deck/internal/prompts"
	"github.com/kritnambutt/hive-deck/internal/protocol"
	"github.com/kritnambutt/hive-deck/internal/savings"
	"github.com/kritnambutt/hive-deck/internal/serial"
	"github.com/kritnambutt/hive-deck/internal/services"
	"github.com/kritnambutt/hive-deck/internal/shared"
	"github.com/kritnambutt/hive-deck/internal/signins"
	"github.com/kritnambutt/hive-deck/internal/tailnet"
	"github.com/kritnambutt/hive-deck/internal/team"
	"github.com/kritnambutt/hive-deck/internal/upgrade"
	"github.com/kritnambutt/hive-deck/internal/usage"
	"github.com/kritnambutt/hive-deck/internal/version"
	"github.com/kritnambutt/hive-deck/internal/webhook"
)

// maxPayload is the most a browser may send in one message.
const maxPayload = 2 * 1024 * 1024

// heartbeatEvery is how often everyone is pinged; anyone who hasn't answered the last one is gone.
const heartbeatEvery = 20 * time.Second

// Office is everyone in the office and the building they're in. Like the Node office, it does one
// thing at a time: everything that reads or changes it holds mu.
type Office struct {
	http *httpapi.Office
	cfg  *config.Config
	// artifactsPublic answers artifacts' public links for Tailscale Funnel (artifacts.go).
	artifactsPublic *artifacts.Public
	// gh runs the GitHub CLI for the boards: nil is the one on the PATH (tests fake it).
	gh github.Runner
	// schedules is the scheduled jobs that hire workers (officeapi.go).
	schedules *schedule.Store

	mu       sync.Mutex
	clients  []*Client
	building *Building
	floors   []*Floor
	// The sky over the office, and its holiday theme (sky.go).
	sky *skyKeeper
	// The building's map (maps.go).
	maps *buildingMap
	// The arcade: one high-score table for the whole building, on every floor's cabinet (cabinet.go).
	arcade  *arcade.Arcade
	themes  *themes
	machine *machine
	// The Claude plan limits: the office's, and each account's with a Claude sign-in of its own (limits.go).
	webhook       *webhook.Webhook
	push          *push.Push
	insight       *insight.Insight
	overviewTimer *time.Timer
	limits        *limits.Reader
	accountLimits map[string]*accountLimits
	chat          *chatLog
	// prompts are the office's prompts and default worker, as ⚙️ Settings has them (settings.go).
	prompts *prompts.Store
	// upgrader upgrades the office from its UI, when it was installed by deploy/provision.sh (upgrade.go).
	upgrader *upgrade.Upgrader
	// team is who may SSH-tunnel in, and tailnet serves workers' servers on Tailscale (team.go).
	team    *team.Team
	tailnet *tailnet.Tailnet
	// services finds the web servers workers start (services.go).
	services *services.Services

	// code is the language servers behind the office's code tools (code.go), for every floor.
	code *code.Pool

	// hooks is the loopback server the workers' hooks report to, at hookURL.
	hooks   *http.Server
	hookURL string
	// ledger is what every floor's workers have spent (usage.json), and the daily budget.
	ledger *usage.Ledger
	// leaveOnMerge is ⚙️ Settings' "go home once merged" (landing.go).
	leaveOnMerge *leaveOnMerge
	// signins is everyone's own Claude and GitHub sign-ins (signins.go), told to their browsers through signinsOut.
	signins    *signins.SignIns
	signinsOut *serial.Queue

	floorsSent  string
	floorsTimer *time.Timer
	stop        context.CancelFunc
	done        context.Context
}

// New opens the office of h: its building's floors, and the clocks it keeps.
func New(h *httpapi.Office) *Office {
	cfg := h.Cfg
	ctx, stop := context.WithCancel(context.Background())
	o := &Office{http: h, cfg: cfg, building: newBuilding(cfg.DataDir, cfg.ProjectsDir), chat: newChatLog(cfg.DataDir), stop: stop, done: ctx, code: code.NewPool()}
	if cfg.Projects != "" {
		if err := o.building.setProjectsDir(cfg.Projects, "the command line"); err != "" {
			log.Printf("agent-office: --projects: %s", err)
		}
	}
	var budget *float64
	if cfg.Budget > 0 {
		budget = &cfg.Budget
	}
	o.ledger = usage.NewLedger(cfg.DataDir, budget, cfg.BudgetPause, func(state protocol.UsageState) {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.broadcast(protocol.UsageMsg{T: "usage", State: state}, "", false)
	}, func(text, level string) {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.toastAll(text, level)
	})
	o.openPrompts()
	o.leaveOnMerge = openLeaveOnMerge(cfg.DataDir)
	o.openSignins()
	o.machine = openMachine(cfg.DataDir, cfg.MaxWorkers)
	o.openLimits()
	o.openWebhook()
	o.openSchedules()
	o.openReadiness()
	o.insight = insight.New()
	// The hook server already answers the workers still running from the last office as the floors open.
	o.hookURL = o.startHooks()
	// Started in a project: it's a floor too (the one it has always been).
	if cfg.Project != "" {
		o.building.ensureLocal(cfg.Project, "the office")
	}
	for _, def := range o.building.list() {
		o.openFloor(def)
	}
	o.watchFloors()
	o.countWorkers()
	h.Journals = o.journals
	h.GitHub = o.serveGitHub
	h.Changes = o.serveChangedFile
	h.Conversation, h.WorkFiles = o.serveConversation, o.serveWorkFiles
	h.Search = o.serveSearch
	h.WhiteboardFile = o.serveWhiteboardFile
	h.Docs = o.serveDocs
	h.Push = o.push
	h.TermDrop = o.serveTermDrop
	o.openArtifacts()
	h.AccountsChanged = func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.accountsChanged()
	}
	h.Ledger = func() httpapi.LedgerView { return httpapi.LedgerView{State: o.ledger.State(), Days: o.ledger.Days()} }
	o.maps = openMap(cfg.DataDir)
	o.arcade = o.openArcade(cfg.DataDir)
	o.upgrader = o.openUpgrader()
	o.team = team.New(cfg.PublicHost, cfg.Port, cfg.Tailnet)
	o.tailnet = tailnet.New(cfg.Tailnet)
	o.openServices()
	o.sky = newSky(cfg.City, cfg.Weather, cfg.RealTimeSky, cfg.DataDir, func(state protocol.SkyState) {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.broadcast(skyMsg{"sky", state}, "", false)
		// The office's clock may have moved the calendar's holiday.
		o.themeNews()
	})
	o.themes = openThemes(cfg.DataDir)
	o.themes.told = string(encode(o.themeState()))
	o.sky.start()
	go o.machineLoop(ctx.Done())
	go o.heartbeat(ctx)
	go o.resyncLoop(ctx)
	return o
}

// journals are the open floors' event logs, with who's at work on each, for the replay routes.
func (o *Office) journals() []httpapi.Journal {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]httpapi.Journal, 0, len(o.floors))
	for _, f := range o.floors {
		live := map[string]string{}
		for _, w := range f.workers.List() {
			live[w.Id] = w.Name
		}
		out = append(out, httpapi.Journal{Floor: f.id, Name: f.def.Name, Store: f.workers.Journal(), Live: live, Savings: filepath.Join(f.def.dataDir(), savings.File)})
	}
	return out
}

// Close says goodbye to everyone and stops the office's clocks. keep leaves the workers running in
// their terminal host for the next office (a restart); else they stop with it.
func (o *Office) Close(keep bool) {
	o.stop()
	o.upgrader.Stop()
	o.services.Stop()
	o.artifactsPublic.Close()
	o.tailnet.Stop()
	o.sky.stop()
	defer o.code.Close()
	o.mu.Lock()
	if o.floorsTimer != nil {
		o.floorsTimer.Stop()
	}
	for _, c := range o.clients {
		c.close(websocket.StatusGoingAway, "")
	}
	for _, f := range o.floors {
		f.stopLanding()
	}
	floors := slices.Clone(o.floors)
	o.mu.Unlock()
	o.building.shutdown(keep)
	// Outside the lock: the workers' last events still take it on their way out.
	for _, f := range floors {
		f.shutdown(keep)
	}
	if o.hooks != nil {
		_ = o.hooks.Close()
	}
	o.webhook.Stop()
	o.push.Stop()
	o.closeLimits()
	o.closeSignins()
	o.ledger.Close()
}

// ServeWS takes the office's own WebSocket, /ws: it needs a session, from a page that is the office itself.
func (o *Office) ServeWS(w http.ResponseWriter, r *http.Request) {
	var session *auth.Session
	if r.URL.Path == "/ws" && httpapi.SameOrigin(r, o.cfg) {
		session = o.http.Auth.FromRequest(r)
	}
	if session == nil {
		// As Node refuses the upgrade: a bare 401, and the connection closed.
		w.Header().Set("Connection", "close")
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	// The origin was checked above, the way the office checks it (behind a proxy too).
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn.SetReadLimit(maxPayload)
	c := o.connect(conn, r.URL.Query(), session)
	ctx, cancel := context.WithCancel(o.done)
	defer cancel()
	go c.write(ctx)
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			break
		}
		o.receive(c, data)
	}
	conn.CloseNow()
	o.disconnect(c)
}

// connect is someone coming in: where they arrive and who they are, the welcome with everything
// they see, and everyone else hearing they're here.
func (o *Office) connect(conn *websocket.Conn, q url.Values, session *auth.Session) *Client {
	o.mu.Lock()
	defer o.mu.Unlock()
	idBytes := make([]byte, 5)
	rand.Read(idBytes)
	id := hex.EncodeToString(idBytes)
	// Back on the floor they were on before a reload, a restart or closing the tab, else the first floor.
	wanted, asked := q.Get("floor"), q.Has("floor")
	// Their floor's gone since (taken off the building, or its checkout deleted): up to the roof instead.
	gone := wanted != "" && wanted != shared.Roof && o.floor(wanted) == nil
	// Up on the roof, as long as there's a building under it.
	onRoof := (wanted == shared.Roof || gone) && len(o.floors) > 0
	var floor *Floor
	if !onRoof {
		floor = o.arrivalFloor(wanted)
	}
	// Back where they were standing on it too; anywhere else, they arrive by elevator.
	back := !gone && asked && (onRoof || floor != nil && floor.id == wanted)
	at := spot{}
	if s := spotFrom(q); back && s != nil {
		at = *s
	} else {
		e := elevatorSpot()
		at = spot{X: e.X, Z: e.Z}
	}
	var accountID string
	name := jsTrim(str(q.Get("name"), 24))
	if session.Account != nil {
		// An account's name is its own; on the shared password people pick one.
		accountID, name = session.Account.ID, session.Account.Name
	} else if name == "" {
		name = "Guest " + id[:3]
	}
	color := "#4f86f7"
	if isColor(q.Get("color")) {
		color = q.Get("color")
	}
	me := o.meOf(accountID)
	peer := protocol.PeerInfo{
		Id: id, Name: name, Color: color,
		Look: sanitizeLook(map[string]any{"skin": queryInt(q, "skin"), "hair": queryInt(q, "hair"), "style": queryInt(q, "style")}, lookFromSeed(id)),
		X:    at.X, Y: at.Y, Z: at.Z, RotY: at.RotY, Muted: true,
	}
	yes := true
	if accountID != "" {
		peer.Account = &yes
	}
	if q.Get("lite") == "1" {
		peer.Lite = &yes
	}
	if onRoof {
		roof := shared.Roof
		peer.Floor = &roof
	} else if floor != nil {
		peer.Floor = &floor.id
	}
	c := newClient(id, conn, accountID, me.Admin, peer)
	o.clients = append(o.clients, c)
	if accountID != "" {
		o.http.Accounts.Seen(accountID)
	}
	view := o.floorView(floor)
	if onRoof {
		view = o.roofView()
	}
	later := o.officeLater()
	later.Limits = o.limitsOf(c).State()
	o.sendTo(c, welcome{
		T: "welcome", You: id, Peers: o.peers(), Floors: o.floorInfos(), ProjectsDir: o.building.projectsDirState(),
		Ice: o.ice(), Chat: o.chat.recent(50), Version: version.Version, Me: me,
		officeLater: later, floorView: view,
	})
	o.limitsOf(c).Refresh()
	o.screensOf(c, floor)
	o.broadcast(protocol.PeerJoinMsg{T: "peer.join", Peer: c.peer}, id, false)
	if accountID != "" {
		o.accountsChanged() // now online
	}
	o.floorsChanged()
	if accountID != "" {
		o.sendTo(c, protocol.SigninsMsg{T: "signins", State: o.signins.State(accountID)})
		go o.signins.Look(accountID, false)
	}
	return c
}

// receive hands a message to the handler for its type. A message that isn't an object, or is of a
// type nobody handles, goes nowhere, like anything someone signed out while connected still sends.
func (o *Office) receive(c *Client, data []byte) {
	var msg Msg
	if json.Unmarshal(data, &msg) != nil || msg == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if c.out {
		return
	}
	t, _ := msg["t"].(string)
	if h, ok := handlers[t]; ok {
		h(o, c, msg)
	}
}

// disconnect is someone leaving the office.
func (o *Office) disconnect(c *Client) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for i, x := range o.clients {
		if x == c {
			o.clients = append(o.clients[:i:i], o.clients[i+1:]...)
			break
		}
	}
	if c.drawing {
		o.drawingChanged(o.floorOf(c))
	}
	o.stopPlaying(c, o.floorOf(c))
	for _, then := range o.toysLeft(c, o.floorOf(c)) {
		then()
	}
	o.leftFloor(c, o.floorOf(c))
	o.broadcast(protocol.PeerLeaveMsg{T: "peer.leave", Id: c.id}, "", false)
	if c.accountID != "" {
		o.accountsChanged()
	}
	o.floorsChanged()
}

// heartbeat drops dead connections so ghosts don't linger in the office. It also signs out anyone
// `agent-office accounts` revoked, and passes on role changes made there.
func (o *Office) heartbeat(ctx context.Context) {
	tick := time.NewTicker(heartbeatEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		o.mu.Lock()
		// Under "auto", October 1st puts the pumpkins up by itself.
		o.themeNews()
		moved := false
		for _, c := range o.clients {
			if !c.alive {
				c.conn.CloseNow()
				continue
			}
			if !c.out && (!o.stillIn(c) || c.admin != o.meOf(c.accountID).Admin) {
				moved = true
			}
			c.alive = false
			go func(c *Client) {
				pctx, cancel := context.WithTimeout(ctx, heartbeatEvery)
				defer cancel()
				if err := c.conn.Ping(pctx); err == nil || errors.Is(err, context.Canceled) {
					o.mu.Lock()
					c.alive = true
					o.mu.Unlock()
				}
			}(c)
		}
		if moved {
			o.accountsChanged()
		}
		o.mu.Unlock()
	}
}

// ice is the STUN and TURN servers browsers reach each other through for voice.
func (o *Office) ice() []config.IceServer {
	if o.cfg.IceServers == nil {
		return []config.IceServer{}
	}
	return o.cfg.IceServers
}

// handler handles one type of message from a browser.
type handler func(o *Office, c *Client, msg Msg)

// handlers is every message a browser can send that the Go office handles yet, by type.
var handlers = map[string]handler{}

// handle adds a domain's handlers.
func handle(hs map[string]handler) {
	for t, h := range hs {
		if _, dup := handlers[t]; dup {
			panic("office: two handlers for " + t)
		}
		handlers[t] = h
	}
}
