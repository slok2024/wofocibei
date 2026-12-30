//go:build windows

package api

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

var dialogMu sync.Mutex

func runPowerShellDialog(script string) (string, error) {
	dialogMu.Lock()
	defer dialogMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	full := `[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false); ` + script
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-STA", "-ExecutionPolicy", "Bypass", "-WindowStyle", "Hidden", "-Command", full)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", err
	}
	return strings.Trim(strings.TrimPrefix(string(out), "\ufeff"), " \r\n\t"), nil
}

func nativePickDB(initialDir string) (string, error) {
	script := `
Add-Type -AssemblyName System.Windows.Forms | Out-Null
$dlg = New-Object System.Windows.Forms.OpenFileDialog
$dlg.Title = '选择佛经 SQLite 数据库'
$dlg.Filter = 'SQLite 数据库 (*.db;*.sqlite;*.sqlite3)|*.db;*.sqlite;*.sqlite3|所有文件 (*.*)|*.*'
if (Test-Path -LiteralPath $env:CBETA_INIT_DIR) { $dlg.InitialDirectory = $env:CBETA_INIT_DIR }
$owner = New-Object System.Windows.Forms.Form; $owner.TopMost = $true
try { $r = $dlg.ShowDialog($owner) } finally { $owner.Dispose() }
if ($r -eq [System.Windows.Forms.DialogResult]::OK) { [Console]::Write($dlg.FileName) }
`
	if initialDir != "" {
		script = "$env:CBETA_INIT_DIR = '" + strings.ReplaceAll(initialDir, "'", "''") + "';\n" + script
	}
	return runPowerShellDialog(script)
}

func nativePickDir(initialDir string) (string, error) {
	script := `
Add-Type -AssemblyName System.Windows.Forms | Out-Null
$dlg = New-Object System.Windows.Forms.FolderBrowserDialog
$dlg.Description = '选择文件夹（如 xml-p5 目录或数据库输出目录）'
$dlg.ShowNewFolderButton = $true
$owner = New-Object System.Windows.Forms.Form; $owner.TopMost = $true
try { $r = $dlg.ShowDialog($owner) } finally { $owner.Dispose() }
if ($r -eq [System.Windows.Forms.DialogResult]::OK) { [Console]::Write($dlg.SelectedPath) }
`
	if initialDir != "" {
		script = "$p = '" + strings.ReplaceAll(initialDir, "'", "''") + "'; \n" + script
	}
	return runPowerShellDialog(script)
}
