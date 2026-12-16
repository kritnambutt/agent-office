// Package browser opens a page in this computer's browser, as src/server/browser.ts does.
package browser

import (
	"os"
	"os/exec"
	"runtime"
)

// Open opens url in the browser. Not over SSH, in CI, or on a Linux box without a desktop:
// nobody would see it there. It says whether it tried.
func Open(url string) bool {
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" || os.Getenv("CI") != "" {
		return false
	}
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return false
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if cmd.Start() == nil {
		go cmd.Wait()
	}
	return true
}
