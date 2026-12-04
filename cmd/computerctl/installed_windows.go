//go:build windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

func listInstalledApps(ctx context.Context) ([]appEntry, error) {
	var out []appEntry

	for _, dir := range windowsStartMenuDirs() {
		_ = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.EqualFold(filepath.Ext(path), ".lnk") {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
			if auxiliaryAppName(name) {
				return nil
			}
			out = append(out, appEntry{Name: name, Path: path, Status: "installed"})
			return nil
		})
	}

	for _, item := range []struct {
		root registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths`},
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\App Paths`},
		{registry.CURRENT_USER, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths`},
	} {
		out = append(out, windowsAppPathEntries(item.root, item.path)...)
	}
	for _, item := range []struct {
		root registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`},
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall`},
		{registry.CURRENT_USER, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`},
	} {
		out = append(out, windowsUninstallEntries(item.root, item.path)...)
	}

	return out, nil
}

func windowsStartMenuDirs() []string {
	var dirs []string
	for _, env := range []string{"ProgramData", "APPDATA"} {
		if root := os.Getenv(env); root != "" {
			dirs = append(dirs, filepath.Join(root, "Microsoft", "Windows", "Start Menu", "Programs"))
		}
	}
	return dirs
}

func windowsAppPathEntries(root registry.Key, path string) []appEntry {
	key, err := registry.OpenKey(root, path, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil
	}
	defer key.Close()

	names, err := key.ReadSubKeyNames(-1)
	if err != nil {
		return nil
	}

	var out []appEntry
	for _, name := range names {
		sub, err := registry.OpenKey(key, name, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		value, _, err := sub.GetStringValue("")
		sub.Close()
		if err != nil || value == "" {
			continue
		}
		app := strings.TrimSuffix(name, filepath.Ext(name))
		out = append(out, appEntry{
			Name:       app,
			App:        app,
			Executable: name,
			Path:       value,
			Status:     "installed",
		})
	}
	return out
}

func windowsUninstallEntries(root registry.Key, path string) []appEntry {
	key, err := registry.OpenKey(root, path, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil
	}
	defer key.Close()

	names, err := key.ReadSubKeyNames(-1)
	if err != nil {
		return nil
	}

	var out []appEntry
	for _, name := range names {
		sub, err := registry.OpenKey(key, name, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		displayName, _, _ := sub.GetStringValue("DisplayName")
		displayIcon, _, _ := sub.GetStringValue("DisplayIcon")
		installLocation, _, _ := sub.GetStringValue("InstallLocation")
		installLocation = strings.Trim(strings.TrimSpace(installLocation), `"'`)
		systemComponent, _, _ := sub.GetIntegerValue("SystemComponent")
		sub.Close()
		if displayName == "" || systemComponent == 1 {
			continue
		}

		executable := executableFromIcon(displayIcon)
		if executable == "." || executable == ".." {
			executable = ""
		}
		app := ""
		if executable != "" {
			app = strings.TrimSuffix(filepath.Base(executable), filepath.Ext(executable))
		}
		if app == "" && installLocation != "" {
			executable = findExecutable(installLocation)
			if executable != "" && !strings.EqualFold(filepath.Ext(executable), ".exe") {
				executable = ""
			}
			if executable != "" {
				app = strings.TrimSuffix(filepath.Base(executable), filepath.Ext(executable))
			}
		}
		executableName := ""
		if executable != "" {
			executableName = filepath.Base(executable)
		}
		out = append(out, appEntry{
			Name:       displayName,
			App:        app,
			Executable: executableName,
			Path:       installLocation,
			Status:     "installed",
		})
	}
	return out
}

func executableFromIcon(icon string) string {
	if icon == "" {
		return ""
	}
	if index := strings.LastIndex(icon, ","); index >= 0 {
		icon = icon[:index]
	}
	icon = strings.Trim(strings.TrimSpace(icon), `"'`)
	if strings.EqualFold(filepath.Ext(icon), ".exe") {
		return icon
	}
	return ""
}

func auxiliaryAppName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, marker := range []string{"uninstall", "unins", "卸载", "remove", "setup"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func findExecutable(dir string) string {
	dir = strings.Trim(strings.TrimSpace(dir), `"'`)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if entry.IsDir() || auxiliaryAppName(entry.Name()) {
			continue
		}
		if strings.EqualFold(filepath.Ext(entry.Name()), ".exe") {
			return filepath.Join(dir, entry.Name())
		}
	}
	return ""
}
