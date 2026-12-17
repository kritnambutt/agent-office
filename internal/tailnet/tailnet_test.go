package tailnet

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSync(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	helper := filepath.Join(dir, "serve")
	os.WriteFile(helper, []byte("#!/bin/sh\necho \"$*\" >> "+log+"\n"), 0o755)
	t.Setenv("AGENT_OFFICE_SERVE_HELPER", helper)

	New("").Sync([]int{1}) // not on a tailnet: nothing
	tn := New("box.ts.net")
	tn.Sync([]int{5173, 3000, 5173})
	wait := func(want string) {
		for i := 0; i < 100; i++ {
			b, _ := os.ReadFile(log)
			if strings.TrimSpace(string(b)) == want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		b, _ := os.ReadFile(log)
		t.Fatalf("log %q, want %q", b, want)
	}
	wait("sync 3000 5173")
	tn.Sync([]int{5173, 3000}) // the same: no run
	tn.Sync(nil)
	wait("sync 3000 5173\nsync")
}
