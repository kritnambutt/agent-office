package services

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kritnambutt/hive-deck/internal/protocol"
)

func TestShortCommand(t *testing.T) {
	for in, want := range map[string]string{
		"node /x/node_modules/.bin/vite --port 5173": "vite --port 5173",
		"/usr/bin/python3 -m http.server 8000":       "python3 -m http.server 8000",
		"next dev --dir=/a/b":                        "next dev --dir=/a/b",
	} {
		if got := ShortCommand(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// A worker's terminal starts a web server: the scan credits it to that worker, with its title.
func TestScan(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3")
	}
	// lsof reports the physical cwd on macOS, where /var links to /private/var.
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "index.html"), []byte("<html><title> Hello &amp; welcome </title></html>"), 0o644)
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	cmd := exec.Command("python3", "-m", "http.server", fmt.Sprint(port), "--bind", "127.0.0.1")
	cmd.Dir = root
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()

	changed := make(chan []protocol.ServiceInfo, 10)
	s := New(func() []Owner {
		return []Owner{{WorkerID: "w1", Pid: cmd.Process.Pid, Cwd: root, Root: root}}
	}, func(items []protocol.ServiceInfo) { changed <- items })
	deadline := time.After(15 * time.Second)
	for {
		s.Scan()
		select {
		case items := <-changed:
			for _, it := range items {
				if int(it.Port) == port {
					if it.WorkerId != "w1" || it.Title == nil || *it.Title != "Hello & welcome" || it.Cwd == nil || *it.Cwd != "" {
						t.Fatalf("%+v", it)
					}
					if _, ok, _ := s.Lookup(port); !ok {
						t.Fatal("lookup")
					}
					cmd.Process.Kill()
					cmd.Wait()
					s.Scan()
					if _, ok, gone := s.Lookup(port); ok || !gone {
						t.Fatalf("after it stopped: ok %v gone %v", ok, gone)
					}
					return
				}
			}
		case <-deadline:
			t.Fatal("never found the server")
		case <-time.After(300 * time.Millisecond):
		}
	}
}
