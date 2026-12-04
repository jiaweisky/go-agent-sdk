package main

import (
	"context"
	"testing"

	"github.com/jiaweisky/go-agent-sdk/pkg/computer"
)

func TestMatchAppsOrdersExactFirst(t *testing.T) {
	entries := []appEntry{
		{Name: "微信读书", App: "WeRead", Status: "installed"},
		{Name: "微信", App: "WeChat", Status: "running"},
		{Name: "WeChat Work", App: "WXWork", Status: "installed"},
	}

	matches := matchApps(entries, "微信")
	if len(matches) != 2 {
		t.Fatalf("matches = %d, want 2", len(matches))
	}
	if matches[0].App != "WeChat" {
		t.Fatalf("first match = %q, want exact match first", matches[0].App)
	}
}

func TestMatchAppsMatchesExecutableWithoutExtension(t *testing.T) {
	entries := []appEntry{{Name: "Visual Studio 2022", App: "devenv", Executable: "devenv.exe", Status: "installed"}}
	matches := matchApps(entries, "devenv")
	if len(matches) != 1 || matches[0].App != "devenv" {
		t.Fatalf("matches = %+v", matches)
	}
}

func TestMergeAppKeepsRunningStatusAndWindows(t *testing.T) {
	entry := appEntry{Name: "企业微信", App: "WXWork", Status: "installed"}
	mergeApp(&entry, appEntry{App: "WXWork", Status: "running", PIDs: []int{10}, Windows: []string{"企业微信"}})
	if entry.Status != "running" || len(entry.PIDs) != 1 || entry.PIDs[0] != 10 {
		t.Fatalf("merged = %+v", entry)
	}
}

func TestCollectAppsInstalledOnlySkipsRunning(t *testing.T) {
	entries, err := collectAppsFrom(context.Background(), false, true,
		func(context.Context) ([]appEntry, error) {
			t.Fatal("running source must not be called for --installed")
			return nil, nil
		},
		func(context.Context) ([]appEntry, error) {
			return []appEntry{{Name: "Notepad", App: "notepad", Status: "installed"}}, nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].App != "notepad" {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestCollectAppsFallsBackWhenRunningUnsupported(t *testing.T) {
	entries, err := collectAppsFrom(context.Background(), false, false,
		func(context.Context) ([]appEntry, error) {
			return nil, computer.ErrUnsupported
		},
		func(context.Context) ([]appEntry, error) {
			return []appEntry{{Name: "Notepad", App: "notepad", Status: "installed"}}, nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].App != "notepad" {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestCollectAppsRunningOnlyPropagatesUnsupported(t *testing.T) {
	_, err := collectAppsFrom(context.Background(), true, false,
		func(context.Context) ([]appEntry, error) {
			return nil, computer.ErrUnsupported
		},
		func(context.Context) ([]appEntry, error) {
			t.Fatal("installed source must not be called for --running")
			return nil, nil
		})
	if err == nil {
		t.Fatal("want ErrUnsupported")
	}
}

func TestCollectAppsMergesRunningAndInstalled(t *testing.T) {
	entries, err := collectAppsFrom(context.Background(), false, false,
		func(context.Context) ([]appEntry, error) {
			return []appEntry{{Name: "WeChat", App: "WeChat", Status: "running", PIDs: []int{10}}}, nil
		},
		func(context.Context) ([]appEntry, error) {
			return []appEntry{{Name: "微信", App: "WeChat", Executable: "WeChat.exe", Status: "installed"}}, nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %+v", entries)
	}
	if entries[0].Status != "running" || entries[0].Executable != "WeChat.exe" {
		t.Fatalf("entry = %+v", entries[0])
	}
}
