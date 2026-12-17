package office

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func apiDo(t *testing.T, url, method, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer tok-123")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("%s %s: %s", method, url, raw)
	}
	return res.StatusCode, m
}

func TestOfficeAPI(t *testing.T) {
	o, srv := building(t)
	o.http.APIToken = "tok-123"
	api := srv.URL + "/api/v1/"

	code, m := apiDo(t, api+"floors", "GET", "")
	if code != 200 || !strings.Contains(toJSON(m), `"id":"alpha"`) {
		t.Fatalf("floors: %d %v", code, m)
	}
	if code, m = apiDo(t, api+"workers", "GET", ""); code != 200 || len(m["workers"].([]any)) != 0 {
		t.Fatalf("workers: %d %v", code, m)
	}
	for _, c := range []struct{ method, path, body, want string }{
		{"POST", "workers", `{"floor":"nope","prompt":"x"}`, "No such floor"},
		{"POST", "workers", `{}`, "prompt"},
		{"POST", "workers", `not json`, "JSON"},
		{"POST", "workers/nobody/prompt", `{"prompt":"hi"}`, "No such worker"},
		{"POST", "schedules", `{"cron":"61 * * * *","prompt":"x"}`, "minute"},
		{"POST", "schedules", `{"cron":"@daily"}`, "prompt"},
		{"DELETE", "schedules/zzz", ``, "No such scheduled job"},
		{"PATCH", "schedules/zzz", `{"enabled":false}`, "No such scheduled job"},
		{"GET", "nope", ``, "No such call"},
	} {
		code, m := apiDo(t, api+c.path, c.method, c.body)
		if code < 400 || !strings.Contains(m["error"].(string), c.want) {
			t.Errorf("%s %s %s: %d %v", c.method, c.path, c.body, code, m)
		}
	}

	code, m = apiDo(t, api+"schedules", "POST", `{"name":"triage","cron":"0 9 * * 1-5","prompt":"Triage the new issues","floor":"alpha","worktree":false}`)
	if code != 200 {
		t.Fatalf("add: %d %v", code, m)
	}
	j := m["schedule"].(map[string]any)
	id := j["id"].(string)
	if j["enabled"] != true || j["floor"] != "alpha" || j["nextRun"].(float64) <= float64(time.Now().UnixMilli()) {
		t.Fatalf("job: %v", j)
	}
	if code, m = apiDo(t, api+"schedules/"+id, "PATCH", `{"enabled":false}`); code != 200 || m["schedule"].(map[string]any)["enabled"] != false {
		t.Fatalf("pause: %d %v", code, m)
	}
	if code, m = apiDo(t, api+"schedules", "GET", ""); code != 200 || len(m["schedules"].([]any)) != 1 {
		t.Fatalf("list: %d %v", code, m)
	}

	// When it comes round, the schedule hires on its floor (or says why it couldn't).
	apiDo(t, api+"schedules/"+id, "PATCH", `{"enabled":true}`)
	ran := o.schedules.Tick(time.Now().AddDate(0, 0, 8))
	if len(ran) != 1 || (ran[0].LastWorker == "") == (ran[0].LastError == "") {
		t.Fatalf("ran: %+v", ran)
	}
	if ran[0].LastWorker != "" {
		_, m = apiDo(t, api+"workers?floor=alpha", "GET", "")
		ws := m["workers"].([]any)
		if len(ws) != 1 || !strings.HasPrefix(ws[0].(map[string]any)["hiredBy"].(string), "The schedule") {
			t.Fatalf("hired: %v", ws)
		}
	}
	code, m = apiDo(t, api+"workers", "POST", `{"floor":"alpha","prompt":"Say hi","worktree":false}`)
	if code != 200 || m["worker"].(map[string]any)["hiredBy"] != "The Office API" {
		t.Fatalf("hire: %d %v", code, m)
	}
	name := m["worker"].(map[string]any)["name"].(string)
	code, m = apiDo(t, api+"workers/"+name+"/prompt", "POST", `{"prompt":"And bye"}`)
	if code != 200 || m["worker"].(map[string]any)["activity"] != "And bye" {
		t.Fatalf("prompt: %d %v", code, m)
	}
	if code, _ = apiDo(t, api+"schedules/"+id, "DELETE", ""); code != 200 {
		t.Fatalf("delete: %d", code)
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
