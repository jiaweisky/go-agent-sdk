//go:build linux

package main

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"strings"
)

func listInstalledApps(ctx context.Context) ([]appEntry, error) {
	var out []appEntry
	for _, dir := range linuxDesktopDirs() {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".desktop") {
				continue
			}
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			path := filepath.Join(dir, entry.Name())
			if app, ok := readDesktopEntry(path); ok {
				out = append(out, app)
			}
		}
	}
	return out, nil
}

func linuxDesktopDirs() []string {
	dirs := []string{"/usr/share/applications", "/usr/local/share/applications"}
	if home := os.Getenv("XDG_DATA_HOME"); home != "" {
		dirs = append(dirs, filepath.Join(home, "applications"))
	} else if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".local", "share", "applications"))
	}
	return dirs
}

func readDesktopEntry(path string) (appEntry, bool) {
	file, err := os.Open(path)
	if err != nil {
		return appEntry{}, false
	}
	defer file.Close()

	values := map[string]string{}
	inEntry := false
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "[") {
			inEntry = line == "[Desktop Entry]"
			continue
		}
		if !inEntry || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if ok {
			values[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	if err := scanner.Err(); err != nil {
		return appEntry{}, false
	}
	if values["NoDisplay"] == "true" || values["Hidden"] == "true" {
		return appEntry{}, false
	}

	name := values["Name"]
	exec := stripDesktopExec(values["Exec"])
	if name == "" || exec == "" {
		return appEntry{}, false
	}
	app := values["StartupWMClass"]
	if app == "" {
		app = filepath.Base(exec)
		app = strings.TrimSuffix(app, filepath.Ext(app))
	}

	return appEntry{
		Name:       name,
		App:        app,
		Executable: filepath.Base(exec),
		Path:       path,
		Launch:     exec,
		Status:     "installed",
	}, true
}

func stripDesktopExec(value string) string {
	fields := desktopExecFields(value)
	for len(fields) > 0 {
		if fields[0] != "env" && !strings.Contains(fields[0], "=") {
			return fields[0]
		}
		fields = fields[1:]
	}
	return ""
}

func desktopExecFields(value string) []string {
	var fields []string
	var field strings.Builder
	var quote rune
	escaped := false

	flush := func() {
		if field.Len() > 0 {
			fields = append(fields, field.String())
			field.Reset()
		}
	}

	for _, r := range value {
		switch {
		case escaped:
			field.WriteRune(r)
			escaped = false
		case r == '\\':
			escaped = true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				field.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
		case r == ' ' || r == '\t':
			flush()
		default:
			field.WriteRune(r)
		}
	}
	flush()
	return fields
}
