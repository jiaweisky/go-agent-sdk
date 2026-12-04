package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/jiaweisky/go-agent-sdk/pkg/computer"
)

type appEntry struct {
	Name       string   `json:"name"`
	App        string   `json:"app,omitempty"`
	BundleID   string   `json:"bundleId,omitempty"`
	Executable string   `json:"executable,omitempty"`
	Path       string   `json:"path,omitempty"`
	Launch     string   `json:"launch,omitempty"`
	Status     string   `json:"status"`
	PIDs       []int    `json:"pids,omitempty"`
	Windows    []string `json:"windows,omitempty"`
}

type appsOutput struct {
	Query   string     `json:"query,omitempty"`
	Matches []appEntry `json:"matches"`
}

func runApps(args []string) error {
	fs := flag.NewFlagSet("apps", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	jsonOutput := fs.Bool("json", false, "print JSON")
	runningOnly := fs.Bool("running", false, "only running apps")
	installedOnly := fs.Bool("installed", false, "only installed apps")
	if err := fs.Parse(args); err != nil {
		return err
	}

	query := strings.TrimSpace(strings.Join(fs.Args(), " "))
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	entries, err := collectApps(ctx, *runningOnly, *installedOnly)
	if err != nil {
		return err
	}
	filtered := matchApps(entries, query)
	if filtered == nil {
		filtered = []appEntry{}
	}
	if len(filtered) == 0 && query != "" {
		return fmt.Errorf("no app matches %q", query)
	}

	if *jsonOutput {
		data, err := json.MarshalIndent(appsOutput{Query: query, Matches: filtered}, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(data))
		return nil
	}

	for _, entry := range filtered {
		name := entry.Name
		if name == "" {
			name = entry.App
		}
		app := entry.App
		if app == "" {
			app = "-"
		}
		fmt.Printf("%s\t%s\t%s\n", name, app, entry.Status)
	}
	return nil
}

type appSource func(context.Context) ([]appEntry, error)

func collectApps(ctx context.Context, runningOnly, installedOnly bool) ([]appEntry, error) {
	return collectAppsFrom(ctx, runningOnly, installedOnly, runningApps, listInstalledApps)
}

func collectAppsFrom(ctx context.Context, runningOnly, installedOnly bool,
	runningSource, installedSource appSource) ([]appEntry, error) {
	if runningOnly && installedOnly {
		runningOnly = false
		installedOnly = false
	}

	byKey := map[string]*appEntry{}
	var order []string

	add := func(entry appEntry) {
		key := appKey(entry)
		existing := byKey[key]
		if existing == nil {
			existing = mergeTarget(byKey, entry)
		}
		if existing == nil {
			copy := entry
			byKey[key] = &copy
			order = append(order, key)
			return
		}
		mergeApp(existing, entry)
	}

	if !installedOnly {
		running, err := runningSource(ctx)
		if err != nil {
			if runningOnly || (!errors.Is(err, computer.ErrUnsupported) && !errors.Is(err, computer.ErrNoGUI)) {
				return nil, err
			}
		} else {
			for _, entry := range running {
				add(entry)
			}
		}
	}
	if !runningOnly {
		installed, err := installedSource(ctx)
		if err != nil {
			return nil, err
		}
		for _, entry := range installed {
			add(entry)
		}
	}

	out := make([]appEntry, 0, len(order))
	for _, key := range order {
		out = append(out, *byKey[key])
	}
	sort.SliceStable(out, func(i, j int) bool {
		return strings.ToLower(displayName(out[i])) < strings.ToLower(displayName(out[j]))
	})
	return out, nil
}

func runningApps(ctx context.Context) ([]appEntry, error) {
	controller, err := computer.New(computer.Options{})
	if err != nil {
		return nil, err
	}
	defer controller.Close()

	windows, err := controller.Windows(ctx)
	if err != nil {
		return nil, err
	}

	byKey := map[string]*appEntry{}
	var order []string
	for _, window := range windows {
		entry := appEntry{
			Name:     window.App,
			App:      window.App,
			BundleID: window.BundleID,
			Status:   "running",
			PIDs:     []int{window.PID},
			Windows:  []string{window.Title},
		}
		key := appKey(entry)
		existing := byKey[key]
		if existing == nil {
			copy := entry
			byKey[key] = &copy
			order = append(order, key)
			continue
		}
		existing.PIDs = appendUniqueInt(existing.PIDs, window.PID)
		existing.Windows = appendUniqueString(existing.Windows, window.Title)
	}

	out := make([]appEntry, 0, len(order))
	for _, key := range order {
		out = append(out, *byKey[key])
	}
	return out, nil
}

func mergeTarget(byKey map[string]*appEntry, entry appEntry) *appEntry {
	for _, existing := range byKey {
		if entry.App != "" && existing.App != "" && strings.EqualFold(existing.App, entry.App) {
			return existing
		}
		if entry.Name != "" && strings.EqualFold(existing.Name, entry.Name) &&
			(existing.App == "" || entry.App == "") {
			return existing
		}
	}
	return nil
}

func appKey(entry appEntry) string {
	if entry.BundleID != "" {
		return "bundle:" + strings.ToLower(entry.BundleID)
	}
	if entry.App != "" {
		return "app:" + strings.ToLower(entry.App)
	}
	if entry.Executable != "" {
		return "exe:" + strings.ToLower(entry.Executable)
	}
	return "name:" + strings.ToLower(entry.Name)
}

func mergeApp(dst *appEntry, src appEntry) {
	if dst.Name == "" {
		dst.Name = src.Name
	}
	if dst.App == "" {
		dst.App = src.App
	}
	if dst.BundleID == "" {
		dst.BundleID = src.BundleID
	}
	if dst.Executable == "" {
		dst.Executable = src.Executable
	}
	if dst.Path == "" {
		dst.Path = src.Path
	}
	if dst.Launch == "" {
		dst.Launch = src.Launch
	}
	if src.Status == "running" {
		dst.Status = "running"
	} else if dst.Status == "" {
		dst.Status = src.Status
	}
	for _, pid := range src.PIDs {
		dst.PIDs = appendUniqueInt(dst.PIDs, pid)
	}
	for _, title := range src.Windows {
		dst.Windows = appendUniqueString(dst.Windows, title)
	}
}

func matchApps(entries []appEntry, query string) []appEntry {
	if query == "" {
		return entries
	}

	type scored struct {
		entry appEntry
		score int
	}
	var matches []scored
	for _, entry := range entries {
		score := appScore(entry, query)
		if score > 0 {
			matches = append(matches, scored{entry: entry, score: score})
		}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return strings.ToLower(displayName(matches[i].entry)) <
			strings.ToLower(displayName(matches[j].entry))
	})

	out := make([]appEntry, len(matches))
	for i, match := range matches {
		out[i] = match.entry
	}
	return out
}

func appScore(entry appEntry, query string) int {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return 1
	}
	fields := []string{entry.Name, entry.App, entry.BundleID, entry.Executable, entry.Path}
	for _, field := range fields {
		value := strings.ToLower(strings.TrimSpace(field))
		if value == "" {
			continue
		}
		if value == q || strings.TrimSuffix(value, ".exe") == q {
			return 100
		}
	}
	for _, field := range fields {
		value := strings.ToLower(strings.TrimSpace(field))
		if value == "" {
			continue
		}
		if strings.HasPrefix(value, q) {
			return 80
		}
	}
	for _, field := range fields {
		value := strings.ToLower(strings.TrimSpace(field))
		if value == "" {
			continue
		}
		if strings.Contains(value, q) {
			return 60
		}
	}
	return 0
}

func displayName(entry appEntry) string {
	if entry.Name != "" {
		return entry.Name
	}
	if entry.App != "" {
		return entry.App
	}
	if entry.Executable != "" {
		return entry.Executable
	}
	return entry.BundleID
}

func appendUniqueInt(values []int, value int) []int {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func appendUniqueString(values []string, value string) []string {
	if value == "" {
		return values
	}
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}
