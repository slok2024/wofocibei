//go:build !windows

package api

import (
	"os/exec"
	"runtime"
)

func OpenLocalBrowser(target string, mode string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", target).Start()
	default:
		return exec.Command("xdg-open", target).Start()
	}
}
