package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var errNoClipboardImage = errors.New("clipboard has no image")

// readClipboardImage copies the clipboard image to a temporary PNG and returns
// its path. The caller owns the file and should remove it after reading it into
// an attachment.
func readClipboardImage() (string, error) {
	switch runtime.GOOS {
	case "windows":
		return readClipboardImageWindows()
	case "darwin":
		return readClipboardImageMacOS()
	case "linux":
		return readClipboardImageLinux()
	default:
		return "", fmt.Errorf("clipboard images are not supported on %s", runtime.GOOS)
	}
}

func readClipboardImageWindows() (string, error) {
	path, err := clipboardTempPath()
	if err != nil {
		return "", err
	}

	script := fmt.Sprintf(`Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
if ([System.Windows.Forms.Clipboard]::ContainsImage()) {
  $img = [System.Windows.Forms.Clipboard]::GetImage()
  $img.Save('%s', [System.Drawing.Imaging.ImageFormat]::Png)
  'Success'
} else {
  'NoImage'
}`, strings.ReplaceAll(path, "'", "''"))

	cmd := exec.Command(
		"powershell.exe",
		"-NoProfile",
		"-NonInteractive",
		"-STA",
		"-WindowStyle", "Hidden",
		"-Command", script,
	)
	hideWindow(cmd)
	if _, err := cmd.Output(); err != nil {
		os.Remove(path)
		return "", err
	}
	if info, statErr := os.Stat(path); statErr == nil && info.Size() > 0 {
		return path, nil
	}
	os.Remove(path)
	return "", errNoClipboardImage
}

func readClipboardImageMacOS() (string, error) {
	path, err := clipboardTempPath()
	if err != nil {
		return "", err
	}

	if _, err := exec.LookPath("pngpaste"); err != nil {
		os.Remove(path)
		return "", errNoClipboardImage
	}
	if err := exec.Command("pngpaste", path).Run(); err != nil {
		os.Remove(path)
		return "", errNoClipboardImage
	}
	return path, nil
}

func readClipboardImageLinux() (string, error) {
	data, err := exec.Command("xclip", "-selection", "clipboard", "-t", "image/png", "-o").Output()
	if err != nil {
		return "", errNoClipboardImage
	}
	if len(data) == 0 {
		return "", errNoClipboardImage
	}

	path, err := clipboardTempPath()
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

func readClipboardText() (string, error) {
	switch runtime.GOOS {
	case "windows":
		cmd := exec.Command(
			"powershell.exe",
			"-NoProfile",
			"-NonInteractive",
			"-Command",
			"[Console]::OutputEncoding = [System.Text.Encoding]::UTF8; Get-Clipboard -Raw",
		)
		hideWindow(cmd)
		out, err := cmd.Output()
		if err != nil {
			return "", err
		}
		return trimClipboardText(string(out)), nil
	case "darwin":
		out, err := exec.Command("pbpaste").Output()
		return trimClipboardText(string(out)), err
	case "linux":
		out, err := exec.Command("xclip", "-selection", "clipboard", "-o").Output()
		return trimClipboardText(string(out)), err
	default:
		return "", fmt.Errorf("clipboard text is not supported on %s", runtime.GOOS)
	}
}

func trimClipboardText(text string) string {
	return strings.TrimSuffix(strings.TrimSuffix(text, "\n"), "\r")
}

func clipboardTempPath() (string, error) {
	file, err := os.CreateTemp("", fmt.Sprintf("chat-clipboard-%d-*.png", time.Now().UnixNano()))
	if err != nil {
		return "", err
	}
	path := file.Name()
	if err := file.Close(); err != nil {
		os.Remove(path)
		return "", err
	}
	return filepath.Clean(path), nil
}
