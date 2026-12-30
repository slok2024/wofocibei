//go:build windows

package api

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func hideCmdWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

// OpenLocalBrowser opens the URL on the machine running the Go server.
// mode: "browser" -> system default browser; "app" -> Edge/Chrome app window with fallback to default browser.
func OpenLocalBrowser(target string, mode string) error {
	if strings.TrimSpace(target) == "" {
		return fmt.Errorf("空的浏览器地址")
	}
	if mode == "app" {
		candidates := []string{
			os.Getenv("ProgramFiles(x86)") + `\Microsoft\Edge\Application\msedge.exe`,
			os.Getenv("ProgramFiles") + `\Microsoft\Edge\Application\msedge.exe`,
			os.Getenv("ProgramFiles") + `\Google\Chrome\Application\chrome.exe`,
			os.Getenv("ProgramFiles(x86)") + `\Google\Chrome\Application\chrome.exe`,
		}
		profDir := filepath.Join(os.TempDir(), "CBETA-Zen-AppProfile")
		for _, p := range candidates {
			if p == "" || strings.HasPrefix(p, `\`) {
				continue
			}
			if _, err := os.Stat(p); err == nil {
				cmd := exec.Command(p, "--app="+target, "--window-size=1500,960", "--user-data-dir="+profDir, "--no-first-run", "--no-default-browser-check")
				hideCmdWindow(cmd)
				if err := cmd.Start(); err == nil {
					return nil
				}
			}
		}
	}
	// System default browser via rundll32 (works on Windows without shell console flash).
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	hideCmdWindow(cmd)
	if err := cmd.Start(); err != nil {
		// Fallback explorer.exe open URL
		cmd2 := exec.Command("explorer.exe", target)
		hideCmdWindow(cmd2)
		return cmd2.Start()
	}
	return nil
}
