package web

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestOfficeView(t *testing.T) {
	base := fstest.MapFS{"index.html": {Data: []byte("old")}, "harness.html": {Data: []byte("harness")}, "assets/shared.js": {Data: []byte("shared")}}
	dir := t.TempDir()
	if _, err := OfficeView(base, dir); err == nil {
		t.Fatal("accepted empty bundle")
	}
	if err := os.MkdirAll(filepath.Join(dir, "assets", "office-3d"), 0755); err != nil {
		t.Fatal(err)
	}
	for file, data := range map[string]string{"index.html": "/assets/office-3d/app.js", "assets/office-3d/app.js": "3d", "harness.html": "wrong", "assets/shared.js": "wrong"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"", dir} {
		files, err := OfficeView(base, path)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"harness.html": "harness", "assets/shared.js": "shared", "index.html": "old"}
		if path != "" {
			want["index.html"] = "/assets/office-3d/app.js"
			want["assets/office-3d/app.js"] = "3d"
		}
		for name, value := range want {
			if data, err := fs.ReadFile(files, name); err != nil || string(data) != value {
				t.Fatalf("%s: got %q, %v", name, data, err)
			}
		}
	}
}
