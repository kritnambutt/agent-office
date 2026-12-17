package main

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/updater"
)

// A release with the office's tarballs beside the app's archives: the app picks its own, with the
// digest SHA256SUMS gives it, and only from a newer version.
func TestProvider(t *testing.T) {
	const digest = "aa11bb22cc33dd44ee55ff6600112233445566778899aabbccddeeff00112233"
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/" + repo + "/releases/latest":
			asset := func(id int, name string) string {
				return fmt.Sprintf(`{"id":%d,"name":%q,"size":1,"url":"%s/asset/%d","browser_download_url":"%s/dl/%s"}`, id, name, srv.URL, id, srv.URL, name)
			}
			fmt.Fprintf(w, `{"tag_name":"v0.0.2","name":"v0.0.2","body":"notes","assets":[%s,%s,%s,%s]}`,
				asset(1, "agent-office-linux-amd64.tar.gz"), asset(2, "agent-office-desktop-darwin-arm64.zip"),
				asset(3, "agent-office-desktop-linux-amd64.tar.gz"), asset(4, "SHA256SUMS"))
		case "/asset/4", "/dl/SHA256SUMS":
			fmt.Fprintf(w, "%s  agent-office-linux-amd64.tar.gz\n%s  agent-office-desktop-linux-amd64.tar.gz\n", "00"+digest[2:], digest)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p, err := provider(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	rel, err := p.Check(context.Background(), updater.CheckRequest{CurrentVersion: "0.0.1", Platform: "linux", Arch: "amd64"})
	if err != nil || rel == nil {
		t.Fatalf("no update: %v %v", rel, err)
	}
	if rel.Version != "v0.0.2" && rel.Version != "0.0.2" {
		t.Fatalf("version %q", rel.Version)
	}
	if rel.Verification == nil || hex.EncodeToString(rel.Verification.Digest) != digest {
		t.Fatalf("verification %+v", rel.Verification)
	}
	if rel, err := p.Check(context.Background(), updater.CheckRequest{CurrentVersion: "0.0.2", Platform: "linux", Arch: "amd64"}); err != nil || rel != nil {
		t.Fatalf("an update to the same version: %v %v", rel, err)
	}
}
