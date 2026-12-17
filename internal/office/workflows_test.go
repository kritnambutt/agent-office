package office

import (
	"strings"
	"testing"
)

func TestWorkflowsAreListedPickedSavedAndDeleted(t *testing.T) {
	_, srv := building(t)
	ada := enter(t, srv, "name=ada&floor=alpha")
	ada.next("welcome")

	ada.send(`{"t":"workflow.list","floor":"alpha"}`)
	list := ada.next("workflow.list")["workflows"].([]any)
	if len(list) < 5 {
		t.Fatalf("built-ins: %v", list)
	}

	ada.send(`{"t":"workflow.suggest","floor":"alpha","goal":"Fix the crash when the login form is empty"}`)
	pick := ada.next("workflow.suggest")["pick"].(map[string]any)
	if pick["workflow"] != "bugfix" || pick["mode"] != "solo" {
		t.Fatalf("pick: %v", pick)
	}

	ada.send(`{"t":"workflow.save","floor":"alpha","scope":"floor","workflow":{"name":"poems","label":"Poems","about":"Writing poems.","keywords":["poem"],"shape":"solo","roles":[{"role":"Poet","focus":"Write it.","kind":"build"}]}}`)
	saved := ada.next("workflow.list")["workflows"].([]any)
	found := ""
	for _, w := range saved {
		if m := w.(map[string]any); m["name"] == "poems" {
			found, _ = m["source"].(string)
		}
	}
	if found != "floor" {
		t.Fatalf("saved poems on the floor, got %q in %v", found, saved)
	}
	ada.send(`{"t":"workflow.suggest","floor":"alpha","goal":"Write a poem about the sea"}`)
	if p := ada.next("workflow.suggest")["pick"].(map[string]any); p["workflow"] != "poems" {
		t.Fatalf("the saved workflow wasn't picked: %v", p)
	}

	ada.send(`{"t":"workflow.save","floor":"alpha","scope":"floor","workflow":{"name":"Bad Name","label":"x","about":"x","keywords":[],"shape":"solo","roles":[]}}`)
	if e := ada.next("workflow.error")["error"].(string); !strings.Contains(strings.ToLower(e), "name") {
		t.Errorf("bad name: %s", e)
	}

	ada.send(`{"t":"workflow.delete","floor":"alpha","scope":"floor","name":"poems"}`)
	for _, w := range ada.next("workflow.list")["workflows"].([]any) {
		if w.(map[string]any)["name"] == "poems" {
			t.Fatal("poems is still there")
		}
	}
}
