//go:build !windows

package tscli

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A wrapper script whose child keeps the output open (the Mac's /usr/local/bin/tailscale running
// the app's binary, which waits on Serve): a timeout still ends the call, child and all.
func TestCommandEndsWrappedChild(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "tailscale")
	pidFile := filepath.Join(dir, "pid")
	body := "#!/bin/sh\necho 'To enable, visit: https://login.tailscale.com/f/serve?node=abc'\nsh -c 'echo $$ > " + pidFile + "; exec sleep 60'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	var out strings.Builder
	cmd := Command(ctx, script)
	cmd.Stdout = &out
	start := time.Now()
	err := cmd.Run()
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("Run took %v", took)
	}
	if err == nil || !strings.Contains(out.String(), "login.tailscale.com") {
		t.Fatalf("err %v, out %q", err, out.String())
	}
	b, _ := os.ReadFile(pidFile)
	pid := strings.TrimSpace(string(b))
	if pid == "" {
		t.Fatal("child never started")
	}
	n, _ := strconv.Atoi(pid)
	for i := 0; alive(n); i++ {
		if i == 20 {
			t.Fatalf("child %d still running", n)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// alive says whether pid still runs (a zombie nobody reaped yet doesn't).
func alive(pid int) bool {
	if st, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil {
		return !strings.Contains(string(st), ") Z ")
	}
	return syscall.Kill(pid, 0) == nil
}

func TestFindEnv(t *testing.T) {
	t.Setenv("AGENT_OFFICE_TAILSCALE_CLI", "/x/tailscale")
	if got := Find(); got != "/x/tailscale" {
		t.Fatalf("Find = %q", got)
	}
}

// The Mac app's binary answers as an app, not the command line, unless it's told.
func TestCommandAsCLI(t *testing.T) {
	out, err := Command(context.Background(), "/bin/sh", "-c", "echo $TAILSCALE_BE_CLI").Output()
	if err != nil || strings.TrimSpace(string(out)) != "1" {
		t.Fatalf("TAILSCALE_BE_CLI = %q, %v", out, err)
	}
}
