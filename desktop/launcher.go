package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const linuxID = "com.github.kritnambutt.HiveDeck"

// GTK4 uses the desktop entry matching the application ID for its icon.
// Install only on request, keeping the updater's single-file archive intact.
func installLauncher() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	data := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		data = filepath.Join(home, ".local", "share")
	}
	return writeLauncher(data, exe)
}

func writeLauncher(data, exe string) error {
	if strings.ContainsAny(exe, "\r\n") {
		return fmt.Errorf("invalid launcher path")
	}
	// Desktop entries unescape backslashes before parsing quoted Exec arguments.
	escape := strings.NewReplacer("\\", "\\\\\\\\", "\"", "\\\\\"", "$", "\\\\$", "`", "\\\\`", "%", "%%")
	entry := fmt.Sprintf("[Desktop Entry]\nType=Application\nName=Hive Deck\nExec=\"%s\"\nIcon=%s\nCategories=Development;\n", escape.Replace(exe), linuxID)
	write := func(path string, content []byte) error {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		return os.WriteFile(path, content, 0644)
	}
	if err := write(filepath.Join(data, "icons/hicolor/512x512/apps", linuxID+".png"), appIcon); err != nil {
		return err
	}
	return write(filepath.Join(data, "applications", linuxID+".desktop"), []byte(entry))
}
