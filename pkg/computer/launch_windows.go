//go:build windows

package computer

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const winShellShowNormal = 1

var (
	winShell32        = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteW = winShell32.NewProc("ShellExecuteW")
)

func launchApp(ctx context.Context, name, bundle string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	query := strings.TrimSpace(name)
	if query == "" {
		query = strings.TrimSpace(bundle)
	}

	if query == "" {
		return fmt.Errorf("%w: empty app name", ErrAppNotFound)
	}

	if winShellExecute(query) {
		return nil
	}

	if bundle != "" && !strings.EqualFold(bundle, query) && winShellExecute(bundle) {
		return nil
	}

	if shortcut := findWindowsShortcut(query); shortcut != "" && winShellExecute(shortcut) {
		return nil
	}

	return fmt.Errorf("%w: %s (no executable or matching Start Menu shortcut)", ErrAppNotFound, query)
}

func winShellExecute(target string) bool {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return false
	}

	file, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return false
	}

	result := winCall(procShellExecuteW,
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)),
		0, 0,
		winShellShowNormal)

	return result > 32
}

func findWindowsShortcut(query string) string {
	best := ""
	bestScore := 0

	for _, root := range windowsShortcutDirs() {
		_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return nil
			}

			if !strings.EqualFold(filepath.Ext(path), ".lnk") {
				return nil
			}

			base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
			score := windowsShortcutScore(query, base)

			if score == 0 {
				return nil
			}

			if score > bestScore || (score == bestScore && path < best) {
				best = path
				bestScore = score
			}

			return nil
		})
	}

	return best
}

func windowsShortcutDirs() []string {
	dirs := make([]string, 0, 4)

	for _, env := range []string{"ProgramData", "APPDATA"} {
		if root := os.Getenv(env); root != "" {
			dirs = append(dirs, filepath.Join(root, "Microsoft", "Windows", "Start Menu", "Programs"))
		}
	}

	for _, env := range []string{"USERPROFILE", "PUBLIC"} {
		if root := os.Getenv(env); root != "" {
			dirs = append(dirs, filepath.Join(root, "Desktop"))
		}
	}

	return dirs
}

func windowsShortcutScore(query, base string) int {
	q := strings.ToLower(strings.TrimSpace(query))
	b := strings.ToLower(strings.TrimSpace(base))

	if q == "" || b == "" {
		return 0
	}

	switch {
	case b == q:
		return 4
	case strings.HasPrefix(b, q):
		return 3
	case strings.Contains(b, q):
		return 2
	case strings.Contains(q, b):
		return 1
	default:
		return 0
	}
}
