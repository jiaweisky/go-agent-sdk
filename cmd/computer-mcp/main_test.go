package main

import (
	"reflect"
	"testing"

	"github.com/jiaweisky/go-agent-sdk/cmd/computer-mcp/config"
)

func TestCleanList(t *testing.T) {
	got := cleanList([]string{"a", " ", "b"})
	want := []string{"a", "b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cleanList = %v, want %v", got, want)
	}
}

func TestApplyCLIOverridesConfig(t *testing.T) {
	cfg := config.Default()
	cfg.Server.Auth.Token = "config-token"
	cfg.Computer.AllowAll = true

	got := applyCLI(cfg, cliOptions{
		listen:      "127.0.0.1:9999",
		allow:       []string{"notepad", " "},
		noAuth:      true,
		maxNodes:    10,
		maxScan:     20,
		maxSessions: 3,
		set: map[string]bool{
			"listen":       true,
			"allow":        true,
			"no-auth":      true,
			"max-nodes":    true,
			"max-scan":     true,
			"max-sessions": true,
		},
	})

	if got.Server.Listen != "127.0.0.1:9999" || got.Server.MaxSessions != 3 {
		t.Fatalf("server = %+v", got.Server)
	}
	if got.Server.Auth.Mode != "none" || got.Server.Auth.Token != "" {
		t.Fatalf("auth = %+v", got.Server.Auth)
	}
	if got.Computer.AllowAll || len(got.Computer.Allow) != 1 || got.Computer.Allow[0] != "notepad" {
		t.Fatalf("allow = %+v", got.Computer)
	}
	if got.Computer.MaxNodes != 10 || got.Computer.MaxScan != 20 {
		t.Fatalf("computer limits = %+v", got.Computer)
	}
}

func TestApplyCLIPreservesConfigWhenNotSet(t *testing.T) {
	cfg := config.Default()
	cfg.Server.Listen = "127.0.0.1:7777"
	cfg.Computer.AllowAll = true

	got := applyCLI(cfg, cliOptions{})
	if !reflect.DeepEqual(got, cfg) {
		t.Fatalf("applyCLI changed config: %+v", got)
	}
}

func TestApplyCLINoAuthFalseKeepsConfig(t *testing.T) {
	cfg := config.Default()
	cfg.Server.Auth.Mode = "none"

	got := applyCLI(cfg, cliOptions{
		noAuth: false,
		set:    map[string]bool{"no-auth": true},
	})
	if !reflect.DeepEqual(got, cfg) {
		t.Fatalf("applyCLI changed config: %+v", got)
	}
}

func TestIsLoopback(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1:8765": true,
		"[::1]:8765":     true,
		"localhost:8765": true,
		":8765":          false,
		"0.0.0.0:8765":   false,
		"[::]:8765":      false,
		"example.com:80": false,
	}

	for address, want := range cases {
		if got := isLoopback(address); got != want {
			t.Fatalf("isLoopback(%q) = %v, want %v", address, got, want)
		}
	}
}
