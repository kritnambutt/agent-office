package desktop

// What a released desktop app carries and how it finds its next version. A release build of the
// app has the office binary for its platform built into it (desktop/office_bundled.go), so the
// app is one file the updater can swap whole, and the office always matches the app. Unpack puts
// that office where it can run; Asset picks the app's own archive out of a release.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Unpack writes the office binary a release build carries into dir/<version>/agent-office, once
// (an unpacked copy of the same size is kept), and removes the other versions' copies there. A
// running office or terminal host from an older version is unaffected: its file stays open until
// it exits. It returns the binary's path.
func Unpack(office []byte, version, dir string) (string, error) {
	if len(office) == 0 {
		return "", errors.New("this build carries no office")
	}
	if version == "" || strings.ContainsAny(version, `/\`) || version == "." || version == ".." {
		return "", fmt.Errorf("not a version: %q", version)
	}
	home := filepath.Join(dir, version)
	bin := filepath.Join(home, exeName())
	if info, err := os.Stat(bin); err == nil && info.Size() == int64(len(office)) {
		if b, err := os.ReadFile(bin); err == nil && bytes.Equal(b, office) {
			prune(dir, version)
			return bin, nil
		}
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(home, ".agent-office-*")
	if err != nil {
		return "", err
	}
	_, werr := tmp.Write(office)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr, os.Chmod(tmp.Name(), 0o755), os.Rename(tmp.Name(), bin)); err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	prune(dir, version)
	return bin, nil
}

// prune removes every version's unpacked office in dir but keep's.
func prune(dir, keep string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() && e.Name() != keep {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}

// AssetPrefix starts the name of each desktop app archive in a release:
// hive-deck-desktop-<os>-<arch>.zip (macOS, a Hive Deck.app) or .tar.gz (Linux, one binary).
const AssetPrefix = "hive-deck-desktop-"

// Asset is the index in names of the desktop app archive for goos/goarch, or -1. The office's own
// Hive Deck CLI tarballs (hive-deck-cli-<os>-<arch>.tar.gz) and the checksums never match.
func Asset(names []string, goos, goarch string) int {
	want := AssetPrefix + goos + "-" + goarch
	for i, n := range names {
		if n == want+".zip" || n == want+".tar.gz" {
			return i
		}
	}
	return -1
}

var releaseVersion = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

// Updatable says whether an app of this version updates itself from releases: only a release
// build is stamped with a plain x.y.z version; one built from a checkout updates with git pull.
func Updatable(version string, bundled bool) bool {
	return bundled && releaseVersion.MatchString(version)
}
