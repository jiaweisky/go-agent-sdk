//go:build darwin

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type plistInfo struct {
	DisplayName string `json:"CFBundleDisplayName"`
	Name        string `json:"CFBundleName"`
	BundleID    string `json:"CFBundleIdentifier"`
	Executable  string `json:"CFBundleExecutable"`
}

func listInstalledApps(ctx context.Context) ([]appEntry, error) {
	var out []appEntry
	for _, dir := range darwinAppDirs() {
		_ = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
			if err != nil || ctx.Err() != nil {
				return nil
			}
			if !entry.IsDir() || !strings.HasSuffix(entry.Name(), ".app") {
				return nil
			}
			if app, ok := readAppBundle(ctx, path); ok {
				out = append(out, app)
			}
			return filepath.SkipDir
		})
	}
	return out, nil
}

func darwinAppDirs() []string {
	dirs := []string{"/Applications", "/System/Applications"}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, "Applications"))
	}
	return dirs
}

func readAppBundle(ctx context.Context, path string) (appEntry, bool) {
	name := strings.TrimSuffix(filepath.Base(path), ".app")
	infoPath := filepath.Join(path, "Contents", "Info.plist")
	data, err := exec.CommandContext(ctx, "plutil", "-convert", "json", "-o", "-", infoPath).Output()
	if err != nil {
		return appEntry{Name: name, Path: path, Status: "installed"}, true
	}

	var info plistInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return appEntry{Name: name, Path: path, Status: "installed"}, true
	}
	if info.DisplayName != "" {
		name = info.DisplayName
	} else if info.Name != "" {
		name = info.Name
	}
	return appEntry{
		Name:       name,
		App:        strings.TrimSuffix(info.Executable, filepath.Ext(info.Executable)),
		BundleID:   info.BundleID,
		Executable: info.Executable,
		Path:       path,
		Status:     "installed",
	}, true
}
