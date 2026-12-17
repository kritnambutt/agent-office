package officequeue

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestMatchesNode(t *testing.T) {
	b, err := os.ReadFile("testdata/node.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Usage  string `json:"usage"`
		Parsed []struct {
			Argv  []string        `json:"argv"`
			OK    json.RawMessage `json:"ok"`
			Error string          `json:"error"`
			Usage bool            `json:"usage"`
		} `json:"parsed"`
		Requests []struct {
			Argv  []string        `json:"argv"`
			Stdin string          `json:"stdin"`
			OK    json.RawMessage `json:"ok"`
			Error string          `json:"error"`
		} `json:"requests"`
		Formatted []struct {
			View any    `json:"view"`
			Text string `json:"text"`
		} `json:"formatted"`
		Refusals []struct {
			Status int    `json:"status"`
			Body   any    `json:"body"`
			Text   string `json:"text"`
		} `json:"refusals"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	if v.Usage != Usage {
		t.Errorf("usage:\n%s\nNode:\n%s", Usage, v.Usage)
	}
	same := func(got any, want json.RawMessage) bool {
		g, _ := json.Marshal(got)
		var a, b any
		_ = json.Unmarshal(g, &a)
		_ = json.Unmarshal(want, &b)
		return reflect.DeepEqual(a, b)
	}
	for _, p := range v.Parsed {
		cmd, err := ParseArgs(p.Argv)
		_, isUsage := err.(*UsageError)
		switch {
		case p.Error != "" && (err == nil || err.Error() != p.Error || isUsage != p.Usage):
			t.Errorf("%q: %v, Node %q", p.Argv, err, p.Error)
		case p.Error == "" && (err != nil || !same(cmd, p.OK)):
			t.Errorf("%q: %+v %v, Node %s", p.Argv, cmd, err, p.OK)
		}
	}
	o := Office{"http://127.0.0.1:4100", "w-me", "tok"}
	for _, r := range v.Requests {
		cmd, _ := ParseArgs(r.Argv)
		req, err := BuildRequest(cmd, o, r.Stdin)
		if r.Error != "" {
			if err == nil || err.Error() != r.Error {
				t.Errorf("%q: %v, Node %q", r.Argv, err, r.Error)
			}
			continue
		}
		var want struct {
			Method, URL string
			Headers     map[string]string
			Body        *string
		}
		_ = json.Unmarshal(r.OK, &want)
		if err != nil || req.Method != want.Method || req.URL != want.URL || !reflect.DeepEqual(req.Headers, want.Headers) || !reflect.DeepEqual(req.Body, want.Body) {
			t.Errorf("%q: %+v %v, Node %s", r.Argv, req, err, r.OK)
		}
	}
	for _, f := range v.Formatted {
		if got := FormatQueue(f.View); got != f.Text {
			t.Errorf("format %v:\n%s\nNode:\n%s", f.View, got, f.Text)
		}
	}
	for _, r := range v.Refusals {
		if got := Refusal(r.Status, r.Body); got != r.Text {
			t.Errorf("refusal %d: %q, Node %q", r.Status, got, r.Text)
		}
	}
}
