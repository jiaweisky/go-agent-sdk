package session

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jiaweisky/go-agent-sdk/cmd/computer-mcp/config"
)

func TestDefinitionsIncludesAllComputerTools(t *testing.T) {
	manager, err := NewManager(config.Config{Computer: config.ComputerConfig{AllowAll: true}})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	want := []string{
		"computer_observe", "computer_find", "computer_element_at", "computer_activate",
		"computer_launch", "computer_ocr", "computer_act", "computer_click_at",
		"computer_context_menu", "computer_drag_at", "computer_scroll_at", "computer_slider_solve",
		"computer_pick_icons", "computer_key", "computer_type", "computer_wait_for",
		"computer_screenshot", "computer_routes", "computer_run_route", "computer_repair",
		"computer_profile", "computer_do_steps", "computer_screens", "computer_evidence",
		"computer_find_text", "computer_click_text", "computer_zoom", "computer_read",
	}

	definitions := manager.Definitions()
	if len(definitions) != len(want) {
		t.Fatalf("definitions = %d, want %d", len(definitions), len(want))
	}

	names := map[string]bool{}
	for _, tool := range definitions {
		names[tool.Name] = true
	}
	for _, name := range want {
		if !names[name] {
			t.Fatalf("missing tool %s", name)
		}
	}
}

func TestManagerRequiresAppPolicy(t *testing.T) {
	manager, err := NewManager(config.Config{})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	_, err = manager.Call(context.Background(), "sess", "observe", nil)
	if err == nil || !strings.Contains(err.Error(), "no apps allowed") {
		t.Fatalf("Call error = %v, want no apps allowed", err)
	}
}

func TestManagerCreatesGraphDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "routes.json")
	manager, err := NewManager(config.Config{Computer: config.ComputerConfig{AllowAll: true, Graph: path}})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	if _, err := os.Stat(filepath.Dir(path)); err != nil {
		t.Fatalf("graph directory: %v", err)
	}

	status, ok := manager.Status(context.Background(), "default").(map[string]any)
	if !ok || status["routes"] != "shared" {
		t.Fatalf("status = %#v, want shared routes", status)
	}
}

func TestExpireLocked(t *testing.T) {
	now := time.Now()
	manager := &Manager{
		cfg: config.Config{Server: config.ServerConfig{SessionTTL: config.Duration(time.Minute)}},
		sessions: map[string]*entry{
			"old": {lastUsed: now.Add(-2 * time.Minute)},
			"new": {lastUsed: now},
		},
	}

	expired := manager.expireLocked(now)
	if len(expired) != 1 {
		t.Fatalf("expired = %d, want 1", len(expired))
	}
	if _, ok := manager.sessions["old"]; ok {
		t.Fatal("old session was not expired")
	}
	if _, ok := manager.sessions["new"]; !ok {
		t.Fatal("new session was expired")
	}
}
