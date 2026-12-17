package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLauncher(t *testing.T) {
	data := t.TempDir()
	if err := writeLauncher(data, "/tmp/old"); err != nil {
		t.Fatal(err)
	}
	if err := writeLauncher(data, "/home/user/Hive Deck/100%/app"); err != nil {
		t.Fatal(err)
	}
	entry, err := os.ReadFile(filepath.Join(data, "applications", linuxID+".desktop"))
	if err != nil || !strings.Contains(string(entry), "Exec=\"/home/user/Hive Deck/100%%/app\"\nIcon="+linuxID+"\n") {
		t.Fatalf("desktop entry: %s, %v", entry, err)
	}
	icon, err := os.ReadFile(filepath.Join(data, "icons/hicolor/512x512/apps", linuxID+".png"))
	if err != nil || !bytes.Equal(icon, appIcon) {
		t.Fatalf("launcher icon mismatch: %v", err)
	}
	if err := writeLauncher(data, "/tmp/app\nExec=other"); err == nil {
		t.Fatal("accepted newline")
	}
}
