package deps

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fake is a need that's met once it's installed.
type fake struct {
	mu   sync.Mutex
	have map[string]bool
	ran  []string
}

func (f *fake) need(id string, after ...string) Need {
	return Need{
		ID: id, Title: id, Feature: "Test", Kind: KindTool, After: after,
		Check: func(*Env) Found {
			f.mu.Lock()
			defer f.mu.Unlock()
			return Found{OK: f.have[id]}
		},
		Install: func(ctx context.Context, _ *Env, j *Job) error {
			j.Step("installing " + id)
			j.Progress(0.5)
			f.mu.Lock()
			f.ran = append(f.ran, id)
			f.have[id] = true
			f.mu.Unlock()
			return nil
		},
	}
}

func wait(t *testing.T, m *Manager) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for m.Busy() {
		if time.Now().After(deadline) {
			t.Fatal("still busy")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func item(m *Manager, id string) Item {
	for _, it := range m.List() {
		if it.ID == id {
			return it
		}
	}
	return Item{}
}

func TestInstallsWhatANeedNeedsFirstAndInTurn(t *testing.T) {
	f := &fake{have: map[string]bool{}}
	m := &Manager{Env: &Env{}, Needs: []Need{f.need("cmake"), f.need("whisper", "cmake"), f.need("model")}}
	if err := m.Install("whisper", "model"); err != nil {
		t.Fatal(err)
	}
	wait(t, m)
	if got := strings.Join(f.ran, ","); got != "cmake,whisper,model" {
		t.Errorf("ran %s", got)
	}
	it := item(m, "whisper")
	if !it.Found.OK || it.Job == nil || it.Job.State != Done || it.Job.Progress != 1 || !strings.Contains(strings.Join(it.Job.Log, "\n"), "installing whisper") {
		t.Errorf("whisper after %+v %+v", it, it.Job)
	}
	// Nothing missing: "all" queues nothing.
	if err := m.Install("all"); err != nil || m.Busy() {
		t.Errorf("all with nothing missing: %v busy %v", err, m.Busy())
	}
}

func TestAllLeavesOutOptionalOnesAndTheOnesThePersonDoes(t *testing.T) {
	f := &fake{have: map[string]bool{}}
	opt := f.need("tailscale")
	opt.Optional = true
	manual := Need{ID: "brew", Title: "Homebrew", Kind: KindTool, Check: func(*Env) Found { return Found{} }, OpenLabel: "Install in Terminal", Open: func(*Env) error { return nil }}
	m := &Manager{Env: &Env{}, Needs: []Need{manual, f.need("yt-dlp"), opt, f.need("ffmpeg", "brew")}}
	// ffmpeg waits on Homebrew, which the person installs themselves.
	if b := item(m, "ffmpeg").Found.Blocked; b != "Homebrew first" {
		t.Errorf("blocked %q", b)
	}
	if err := m.Install("all"); err != nil {
		t.Fatal(err)
	}
	wait(t, m)
	if got := strings.Join(f.ran, ","); got != "yt-dlp" {
		t.Errorf("ran %s", got)
	}
	if j := item(m, "ffmpeg").Job; j != nil {
		t.Errorf("all queued ffmpeg, which waits on Homebrew: %+v", j)
	}
	// Asked for by name, it says why it can't.
	if err := m.Install("ffmpeg"); err != nil {
		t.Fatal(err)
	}
	wait(t, m)
	if j := item(m, "ffmpeg").Job; j == nil || j.State != Failed || !strings.Contains(j.Error, "Homebrew has to be there first") {
		t.Errorf("ffmpeg job %+v", j)
	}
	if err := m.Install("brew"); err == nil {
		t.Error("installed what the person has to do")
	}
	if err := m.Install("nope"); !errors.Is(err, ErrUnknown) {
		t.Errorf("unknown: %v", err)
	}
}

func TestNeedsAreForTheirSystemOnly(t *testing.T) {
	f := &fake{have: map[string]bool{}}
	mac := f.need("accessibility")
	mac.OS = []string{"darwin"}
	m := &Manager{Env: &Env{}, Needs: []Need{mac, f.need("yt-dlp")}, GOOS: "linux"}
	if l := m.List(); len(l) != 1 || l[0].ID != "yt-dlp" {
		t.Errorf("on linux %+v", l)
	}
	m.GOOS = "darwin"
	if l := m.List(); len(l) != 2 {
		t.Errorf("on a Mac %+v", l)
	}
}

func TestCancelStopsARunningInstall(t *testing.T) {
	started := make(chan struct{})
	slow := Need{ID: "slow", Title: "slow", Kind: KindModel, Check: func(*Env) Found { return Found{} },
		Install: func(ctx context.Context, _ *Env, _ *Job) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		}}
	m := &Manager{Env: &Env{}, Needs: []Need{slow}}
	if err := m.Install("slow"); err != nil {
		t.Fatal(err)
	}
	<-started
	m.Cancel("slow")
	wait(t, m)
	if j := item(m, "slow").Job; j.State != Canceled {
		t.Errorf("after cancel %+v", j)
	}
}

func TestRunTakesProgressFromWhatItPrints(t *testing.T) {
	e := &Env{Home: t.TempDir()}
	j := &Job{}
	err := e.Run(context.Background(), j, "", "sh", "-c", `printf '==> Downloading x\n######   45.0%%\r########  80.5%%\r[ 97%%] Building server.cpp\n'`)
	if err != nil {
		t.Fatal(err)
	}
	v := j.view()
	if v.Progress != 0.97 {
		t.Errorf("progress %v", v.Progress)
	}
	if got := strings.Join(v.Log, "|"); got != "==> Downloading x|[ 97%] Building server.cpp" {
		t.Errorf("log %q", got)
	}
	if err := e.Run(context.Background(), j, "", "sh", "-c", "exit 3"); err == nil {
		t.Error("a failing command didn't fail")
	}
}

func TestDownloadPicksUpWhereItStoppedAndChecksTheSum(t *testing.T) {
	body := bytes.Repeat([]byte("whisper "), 4096)
	sum := sha256.Sum256(body)
	ranges := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rg := r.Header.Get("Range"); rg != "" {
			ranges++
			from, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rg, "bytes="), "-"))
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(body)-1, len(body)))
			w.Header().Set("Content-Length", strconv.Itoa(len(body)-from))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(body[from:])
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	dir := t.TempDir()
	dest := filepath.Join(dir, "model.bin")
	// An earlier try that stopped part way.
	if err := os.WriteFile(dest+".part", body[:1000], 0o644); err != nil {
		t.Fatal(err)
	}
	e := &Env{Client: srv.Client()}
	j := &Job{}
	if err := e.Download(context.Background(), j, srv.URL+"/m", dest, hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, body) || ranges != 1 || j.view().Progress != 1 {
		t.Errorf("got %d bytes, %d range requests, progress %v", len(got), ranges, j.view().Progress)
	}
	// The wrong sum: nothing is kept.
	other := filepath.Join(dir, "other.bin")
	if err := e.Download(context.Background(), j, srv.URL+"/m", other, strings.Repeat("0", 64)); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Errorf("wrong sum: %v", err)
	}
	if _, err := os.Stat(other); err == nil {
		t.Error("kept a download with the wrong sum")
	}
	if _, err := os.Stat(other + ".part"); err == nil {
		t.Error("kept the part of a download with the wrong sum")
	}
}

func TestUntarRefusesFilesOutsideItself(t *testing.T) {
	mk := func(name string) string {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: 2, Typeflag: tar.TypeReg})
		_, _ = tw.Write([]byte("hi"))
		_ = tw.Close()
		_ = gz.Close()
		p := filepath.Join(t.TempDir(), "a.tgz")
		_ = os.WriteFile(p, buf.Bytes(), 0o644)
		return p
	}
	out := t.TempDir()
	if err := Untar(mk("src/ok.txt"), out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "src", "ok.txt")); string(b) != "hi" {
		t.Errorf("unpacked %q", b)
	}
	if err := Untar(mk("../../escape.txt"), out); err == nil {
		t.Error("unpacked a file outside the folder")
	}
}

func TestEveryNeedIsWholeAndInAFeature(t *testing.T) {
	ids := map[string]bool{}
	every := New(&Env{}).Needs
	for _, n := range every {
		if n.ID == "" || n.Title == "" || n.Feature == "" || n.Why == "" || n.Check == nil {
			t.Errorf("%q is missing something", n.ID)
		}
		if ids[n.ID] {
			t.Errorf("%q twice", n.ID)
		}
		ids[n.ID] = true
		if n.Install == nil && n.Open == nil {
			t.Errorf("%q has no way to get it", n.ID)
		}
		if n.Open != nil && n.OpenLabel == "" {
			t.Errorf("%q opens something with no label", n.ID)
		}
	}
	for _, n := range every {
		for _, a := range n.After {
			if !ids[a] {
				t.Errorf("%q waits on %q, which isn't a need", n.ID, a)
			}
		}
	}
}
