//go:build !windows

package phone

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The Mac's /usr/local/bin/tailscale is a script that runs the app's binary. When the tailnet
// hasn't turned Serve on, that binary prints a link and waits for good: Set must still come back
// in time with the link, not hold the Pair a phone window on "Working…".
func TestSetThroughWrapperThatWaits(t *testing.T) {
	waitEnable = 300 * time.Millisecond
	defer func() { waitEnable = 8 * time.Second }()
	dir := t.TempDir()
	bin := filepath.Join(dir, "tailscale")
	script := `#!/bin/sh
case "$1 $2" in
"status --json") echo '{"BackendState":"Running","CertDomains":null,"Self":{"DNSName":"mac.tail1234.ts.net."}}' ;;
"serve status") echo '{}' ;;
*) printf 'Serve is not enabled on your tailnet.\nTo enable, visit:\n\n         https://login.tailscale.com/f/serve?node=abc\n'
   sh -c 'exec sleep 60' ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	p := New(t.TempDir(), "127.0.0.1", 61431, "")
	p.Find = func() string { return bin }
	start := time.Now()
	s := p.Set(context.Background(), true)
	if took := time.Since(start); took > 4*time.Second {
		t.Fatalf("Set took %v", took)
	}
	if s.State != Off || s.Enable != "https://login.tailscale.com/f/serve?node=abc" || p.Wanted() {
		t.Fatalf("set = %+v wanted %v", s, p.Wanted())
	}
}
