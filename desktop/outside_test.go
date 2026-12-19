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

func TestWantsFocus(t *testing.T) {
	const at = "http://127.0.0.1:4319"
	main := &application.OriginInfo{Origin: at + "/harness", IsMainFrame: true}
	if !wantsFocus(focusMessage, main, at) {
		t.Error("the harness can't bring the window back")
	}
	for name, c := range map[string]struct {
		msg    string
		from   *application.OriginInfo
		office string
	}{
		"another message":   {"hive-deck:focus:x", main, at},
		"from a frame":      {focusMessage, &application.OriginInfo{Origin: at + "/", IsMainFrame: false}, at},
		"from another site": {focusMessage, &application.OriginInfo{Origin: "https://example.com/", IsMainFrame: true}, at},
		"no origin":         {focusMessage, nil, at},
		"office not ready":  {focusMessage, main, ""},
	} {
		if wantsFocus(c.msg, c.from, c.office) {
			t.Errorf("%s: brought the window forward", name)
		}
	}
}

func TestWantsFolders(t *testing.T) {
	const at = "http://127.0.0.1:4319"
	main := &application.OriginInfo{Origin: at + "/harness", IsMainFrame: true}
	if !wantsFolders(pickMessage, main, at) {
		t.Error("the harness can't open the folder picker")
	}
	for name, c := range map[string]struct {
		msg    string
		from   *application.OriginInfo
		office string
	}{
		"another message":   {pickMessage + ":x", main, at},
		"from a frame":      {pickMessage, &application.OriginInfo{Origin: at + "/", IsMainFrame: false}, at},
		"from another site": {pickMessage, &application.OriginInfo{Origin: "https://example.com/", IsMainFrame: true}, at},
		"no origin":         {pickMessage, nil, at},
		"office not ready":  {pickMessage, main, ""},
	} {
		if wantsFolders(c.msg, c.from, c.office) {
			t.Errorf("%s: opened the picker", name)
		}
	}
}

func TestPickedJS(t *testing.T) {
	cases := map[string]picked{
		`window.hiveDeckPickedFolders && window.hiveDeckPickedFolders({"paths":[]})`:                                {},
		`window.hiveDeckPickedFolders && window.hiveDeckPickedFolders({"paths":["/a/b","/c \u003c/script\u003e"]})`: {Paths: []string{"/a/b", "/c </script>"}},
		`window.hiveDeckPickedFolders && window.hiveDeckPickedFolders({"paths":[],"error":"no"})`:                   {Error: "no"},
	}
	for want, p := range cases {
		if got := pickedJS(p); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}

func TestWantsFiles(t *testing.T) {
	const at = "http://127.0.0.1:4319"
	main := &application.OriginInfo{Origin: at + "/harness", IsMainFrame: true}
	if !wantsFiles(pickFilesMessage, main, at) {
		t.Error("the harness can't open the file picker")
	}
	for name, c := range map[string]struct {
		msg    string
		from   *application.OriginInfo
		office string
	}{
		"the folder picker": {pickMessage, main, at},
		"from a frame":      {pickFilesMessage, &application.OriginInfo{Origin: at + "/", IsMainFrame: false}, at},
		"from another site": {pickFilesMessage, &application.OriginInfo{Origin: "https://example.com/", IsMainFrame: true}, at},
		"no origin":         {pickFilesMessage, nil, at},
		"office not ready":  {pickFilesMessage, main, ""},
	} {
		if wantsFiles(c.msg, c.from, c.office) {
			t.Errorf("%s: opened the file picker", name)
		}
	}
	want := `window.hiveDeckPickedFiles && window.hiveDeckPickedFiles({"paths":["/Users/me/Downloads/clip.mp4"]})`
	if got := pickedFilesJS(picked{Paths: []string{"/Users/me/Downloads/clip.mp4"}}); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
