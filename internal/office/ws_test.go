package office

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"
	"github.com/kritnambutt/agent-office/internal/config"
	"github.com/kritnambutt/agent-office/internal/httpapi"
)

// building is an office with one floor, alpha (a git checkout), served by a test server.
func building(t *testing.T) (*Office, *httptest.Server) {
	t.Helper()
	return buildingWith(t)
}

// buildingWith is building with more of the office's own flags, such as --agent.
func buildingWith(t *testing.T, flags ...string) (*Office, *httptest.Server) {
	t.Helper()
	home := t.TempDir()
	alpha := filepath.Join(home, "alpha")
	for _, args := range [][]string{{"init", "-q", "-b", "main", alpha}, {"-C", alpha, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "first"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	cfg, err := config.Load(append([]string{"--home", home, "--password", "hunter2"}, flags...), config.Env(func(string) (string, bool) { return "", false }), home)
	if err != nil {
		t.Fatal(err)
	}
	floors := `[{"id":"alpha","name":"alpha","dir":"` + alpha + `","palette":0,"addedBy":"test","addedAt":1}]`
	if err := os.WriteFile(filepath.Join(cfg.DataDir, "floors.json"), []byte(floors), 0o600); err != nil {
		t.Fatal(err)
	}
	h := httpapi.New(cfg, fstest.MapFS{"index.html": {Data: []byte("<html>")}})
	o := New(h)
	pages := h.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			o.ServeWS(w, r)
			return
		}
		pages.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { o.Close(false); srv.Close() })
	return o, srv
}

type browser struct {
	t    *testing.T
	conn *websocket.Conn
}

// enter signs a browser in with the office password and opens the office's WebSocket.
func enter(t *testing.T, srv *httptest.Server, query string) *browser {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	res, err := client.Post(srv.URL+"/api/login", "application/json", strings.NewReader(`{"password":"hunter2"}`))
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("login: %v %v", err, res)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws?"+query, &websocket.DialOptions{HTTPClient: client, HTTPHeader: http.Header{"Origin": {srv.URL}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	return &browser{t, conn}
}

func (b *browser) send(msg string) {
	if err := b.conn.Write(context.Background(), websocket.MessageText, []byte(msg)); err != nil {
		b.t.Fatal(err)
	}
}

// next is the next message of type t, skipping others.
func (b *browser) next(t string) map[string]any {
	b.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		_, data, err := b.conn.Read(ctx)
		if err != nil {
			b.t.Fatalf("waiting for %s: %v", t, err)
		}
		var m map[string]any
		json.Unmarshal(data, &m)
		if m["t"] == t {
			return m
		}
	}
}

func TestComingInGetsTheBuildingAndEveryoneHearsIt(t *testing.T) {
	_, srv := building(t)
	ada := enter(t, srv, "name=ada&floor=alpha&x=2&z=2")
	w := ada.next("welcome")
	if w["floor"] != "alpha" || len(w["floors"].([]any)) != 1 || w["project"].(map[string]any)["branch"] != "main" {
		t.Fatalf("welcome: %v", w)
	}
	me := w["peers"].([]any)[0].(map[string]any)
	if me["name"] != "ada" || me["x"] != 2.0 || me["z"] != 2.0 {
		t.Errorf("ada isn't where she said she was: %v", me)
	}

	bob := enter(t, srv, "name=bob")
	bob.next("welcome")
	if j := ada.next("peer.join"); j["peer"].(map[string]any)["name"] != "bob" {
		t.Errorf("peer.join: %v", j)
	}
	bob.send(`{"t":"chat","text":"  hello <b>ada</b>  "}`)
	if c := ada.next("chat"); c["text"] != "hello <b>ada</b>" || c["name"] != "bob" {
		t.Errorf("chat: %v", c)
	}
	ada.send(`{"t":"move","x":3,"y":0,"z":"nope","rotY":1,"moving":1}`)
	if m := bob.next("peer.move"); m["x"] != 3.0 || m["z"] != 0.0 || m["moving"] != true {
		t.Errorf("peer.move: %v", m)
	}
	bob.conn.Close(websocket.StatusNormalClosure, "")
	if l := ada.next("peer.leave"); l["id"] == "" {
		t.Errorf("peer.leave: %v", l)
	}
}

func TestChatIsKeptForTheNextOneIn(t *testing.T) {
	_, srv := building(t)
	ada := enter(t, srv, "name=ada")
	ada.next("welcome")
	ada.send(`{"t":"chat","text":"first"}`)
	ada.next("chat")
	bob := enter(t, srv, "name=bob")
	chat := bob.next("welcome")["chat"].([]any)
	if len(chat) != 1 || chat[0].(map[string]any)["text"] != "first" {
		t.Errorf("chat in the welcome: %v", chat)
	}
}

func TestTheWebSocketNeedsASessionFromTheOfficesOwnPage(t *testing.T) {
	_, srv := building(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws := "ws" + strings.TrimPrefix(srv.URL, "http")
	// Signed out.
	if _, res, err := websocket.Dial(ctx, ws+"/ws", &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {srv.URL}}}); err == nil || res == nil || res.StatusCode != 401 {
		t.Errorf("signed out: %v %v", err, res)
	}
	// Signed in, from another site.
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	client.Post(srv.URL+"/api/login", "application/json", strings.NewReader(`{"password":"hunter2"}`))
	if _, res, err := websocket.Dial(ctx, ws+"/ws", &websocket.DialOptions{HTTPClient: client, HTTPHeader: http.Header{"Origin": {"https://evil.example"}}}); err == nil || res == nil || res.StatusCode != 401 {
		t.Errorf("another origin: %v %v", err, res)
	}
}

func TestGoingToAFloorThatIsNotThere(t *testing.T) {
	_, srv := building(t)
	ada := enter(t, srv, "name=ada")
	ada.next("welcome")
	ada.send(`{"t":"floor.go","floor":"gamma"}`)
	if m := ada.next("toast"); m["text"] != "No such floor" {
		t.Errorf("toast: %v", m)
	}
	ada.send(`{"t":"floor.go","floor":"@roof"}`)
	if m := ada.next("floor.enter"); m["floor"] != "@roof" || m["project"] != nil {
		t.Errorf("floor.enter: %v", m)
	}
}
