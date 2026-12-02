//go:build linux

package computer

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func launchApp(ctx context.Context, name, bundle string) error {
	query := strings.TrimSpace(name)
	if query == "" {
		query = strings.TrimSpace(bundle)
	}

	if query == "" {
		return fmt.Errorf("%w: empty app name", ErrAppNotFound)
	}

	if strings.ContainsRune(query, '/') {
		if err := startCommand(ctx, query); err == nil {
			return nil
		}
	}

	if path, err := exec.LookPath(query); err == nil {
		if err := startCommand(ctx, path); err == nil {
			return nil
		}
	}

	for _, candidate := range []string{bundle, query} {
		if candidate == "" {
			continue
		}

		if runLauncher(ctx, "gtk-launch", candidate) == nil {
			return nil
		}
	}

	if entry := locateDesktopEntry(query); entry != "" {
		if runLauncher(ctx, "gio", "launch", entry) == nil {
			return nil
		}

		if command := desktopEntryCommand(entry); command != nil {
			command.Stdout = nil
			command.Stderr = nil

			if err := command.Start(); err == nil {
				go func() { _ = command.Wait() }()

				return nil
			}
		}
	}

	return fmt.Errorf("%w: %s", ErrAppNotFound, query)
}

func startCommand(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	// exec.CommandContext would kill the launched app when the agent turn
	// finishes and its tool context is cancelled. Desktop apps must outlive the
	// turn, so start them in their own session and do not tie them to ctx.
	command := exec.Command(path)
	command.Stdout = nil
	command.Stderr = nil
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := command.Start(); err != nil {
		return err
	}

	go func() { _ = command.Wait() }()

	return nil
}

func runLauncher(ctx context.Context, name string, args ...string) error {
	path, err := exec.LookPath(name)
	if err != nil {
		return err
	}

	command := exec.CommandContext(ctx, path, args...)
	command.Stdout = nil
	command.Stderr = nil

	return command.Run()
}

func locateDesktopEntry(query string) string {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return ""
	}

	var (
		best      string
		bestScore int
	)

	for _, dir := range desktopEntryDirs() {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}

		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".desktop") {
				continue
			}

			path := filepath.Join(dir, entry.Name())
			displayName, _ := desktopEntryFields(path)
			score := desktopEntryScore(query, entry.Name(), displayName)

			if score > bestScore {
				best = path
				bestScore = score
			}
		}
	}

	if bestScore == 0 {
		return ""
	}

	return best
}

func desktopEntryDirs() []string {
	dirs := make([]string, 0, 6)

	seen := map[string]bool{}
	add := func(dir string) {
		if dir == "" || seen[dir] {
			return
		}

		seen[dir] = true
		dirs = append(dirs, dir)
	}

	if home, err := os.UserHomeDir(); err == nil {
		add(filepath.Join(home, ".local", "share", "applications"))
	}

	for _, root := range strings.Split(os.Getenv("XDG_DATA_DIRS"), ":") {
		add(filepath.Join(root, "applications"))
	}

	add("/usr/local/share/applications")
	add("/usr/share/applications")

	return dirs
}

func desktopEntryFields(path string) (string, string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", ""
	}

	name := ""
	execLine := ""
	inEntry := false

	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)

		switch {
		case line == "[Desktop Entry]":
			inEntry = true
		case strings.HasPrefix(line, "["):
			inEntry = false
		case !inEntry:
			continue
		case strings.HasPrefix(line, "Name=") && name == "":
			name = strings.TrimSpace(strings.TrimPrefix(line, "Name="))
		case strings.HasPrefix(line, "Exec=") && execLine == "":
			execLine = strings.TrimSpace(strings.TrimPrefix(line, "Exec="))
		}
	}

	return name, execLine
}

func desktopEntryScore(query, filename, displayName string) int {
	base := strings.TrimSuffix(strings.ToLower(filepath.Base(filename)), ".desktop")
	name := strings.ToLower(strings.TrimSpace(displayName))

	switch {
	case base == query, name == query:
		return 4
	case strings.HasPrefix(name, query), strings.HasPrefix(base, query):
		return 3
	case strings.Contains(name, query), strings.Contains(base, query):
		return 2
	case query != "" && strings.Contains(query, base):
		return 1
	default:
		return 0
	}
}

func desktopEntryCommand(path string) *exec.Cmd {
	_, execLine := desktopEntryFields(path)
	if execLine == "" {
		return nil
	}

	fields := splitExec(execLine)
	if len(fields) == 0 {
		return nil
	}

	args := make([]string, 0, len(fields)-1)

	for _, field := range fields[1:] {
		if strings.HasPrefix(field, "%") {
			continue
		}

		args = append(args, field)
	}

	command := exec.Command(fields[0], args...)
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	return command
}

func splitExec(value string) []string {
	var (
		out     []string
		current strings.Builder
		quoted  bool
		escape  bool
	)

	for _, r := range value {
		switch {
		case escape:
			current.WriteRune(r)
			escape = false
		case r == '\\':
			escape = true
		case r == '"':
			quoted = !quoted
		case r == ' ' && !quoted:
			if current.Len() > 0 {
				out = append(out, current.String())
				current.Reset()
			}
		default:
			current.WriteRune(r)
		}
	}

	if current.Len() > 0 {
		out = append(out, current.String())
	}

	return out
}
