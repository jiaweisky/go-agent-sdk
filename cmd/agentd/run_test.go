package main

import (
	"testing"

	config "github.com/jiaweisky/go-agent-sdk/cmd/agentd/config"
	"github.com/jiaweisky/go-agent-sdk/pkg/schema"
)

func TestGroupByListenNormalizes(t *testing.T) {
	builtServers := []*builtServer{
		{cfg: config.Server{Listen: "127.0.0.1:08080"}},
		{cfg: config.Server{Listen: "127.0.0.1:8080"}},
	}
	byListen, order := groupByListen(builtServers)
	if len(order) != 1 || len(byListen[order[0]]) != 2 {
		t.Fatalf("groups = %v, want one listener with two entries", order)
	}
}

func TestIsolationExcludes(t *testing.T) {
	// A base directory inside the source is excluded (relative glob).
	if got := isolationExcludes("/proj", []string{"/proj/.views"}); len(got) != 1 || got[0] != ".views/**" {
		t.Fatalf("inside base = %v, want [.views/**]", got)
	}
	// A base directory outside the source is not excluded.
	if got := isolationExcludes("/proj", []string{"/var/lib/views"}); len(got) != 0 {
		t.Fatalf("outside base = %v, want none", got)
	}
	// Equal or empty paths are never excluded.
	if got := isolationExcludes("/proj", []string{"/proj", ""}); len(got) != 0 {
		t.Fatalf("equal/empty base = %v, want none", got)
	}
	// A nested base dir yields the nested relative glob.
	if got := isolationExcludes("/proj", []string{"/proj/a/b"}); len(got) != 1 || got[0] != "a/b/**" {
		t.Fatalf("nested base = %v, want [a/b/**]", got)
	}
}

func TestHTTPInboundPermissionsKeepsDefaultsWithComputer(t *testing.T) {
	perms := httpInboundPermissions(config.Server{
		Computer: &config.ComputerConfig{Enabled: true, Allow: []string{"Safari"}},
	})

	hasBashDeny := false
	hasComputerActionDeny := false
	hasComputerReadDeny := false
	for _, rule := range perms {
		if rule.Action == "bash" && rule.Effect == schema.PermissionEffectDeny {
			hasBashDeny = true
		}
		if rule.Action == "computer_act" && rule.Effect == schema.PermissionEffectDeny {
			hasComputerActionDeny = true
		}
		if rule.Action == "computer_read" && rule.Effect == schema.PermissionEffectDeny {
			hasComputerReadDeny = true
		}
	}

	if !hasBashDeny || !hasComputerActionDeny || !hasComputerReadDeny {
		t.Fatalf("permissions = %+v", perms)
	}
}
