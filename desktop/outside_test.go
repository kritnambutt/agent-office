package main

import (
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestToOpen(t *testing.T) {
	const at = "http://127.0.0.1:4319"
	main := &application.OriginInfo{Origin: at + "/harness", IsMainFrame: true}
	cases := []struct {
		name string
		msg  string
		from *application.OriginInfo
		want string
	}{
		{"the office", openPrefix + at + "/login?next=%2F&pair#code=123456", main, at + "/login?next=%2F&pair#code=123456"},
		{"a PR on GitHub", openPrefix + "https://github.com/o/r/pull/1", main, "https://github.com/o/r/pull/1"},
		{"not ours", "wails:something", main, ""},
		{"a file", openPrefix + "file:///etc/passwd", main, ""},
		{"a script", openPrefix + "javascript:alert(1)", main, ""},
		{"from a frame", openPrefix + at + "/", &application.OriginInfo{Origin: at + "/", IsMainFrame: false}, ""},
		{"from another site", openPrefix + "https://example.com", &application.OriginInfo{Origin: "https://example.com/", IsMainFrame: true}, ""},
		{"no origin", openPrefix + at + "/", nil, ""},
	}
	for _, c := range cases {
		got, ok := toOpen(c.msg, c.from, at)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%s: got %q %v, want %q", c.name, got, ok, c.want)
		}
	}
	if _, ok := toOpen(openPrefix+at+"/", main, ""); ok {
		t.Error("opened something before the office was ready")
	}
}
