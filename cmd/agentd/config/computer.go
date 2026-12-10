package config

import (
	"fmt"
	"strings"

	"github.com/jiaweisky/go-agent-sdk/pkg/computer"
	"github.com/jiaweisky/go-agent-sdk/pkg/schema"
)

// ComputerConfig enables the optional desktop-control tools for one server.
// The zero value (or a nil pointer) leaves them disabled.
type ComputerConfig struct {
	Enabled bool `yaml:"enabled" json:"enabled"`

	// Allow is an App allowlist. When AllowAll is false, the list must not be
	// empty so enabling the tools never grants control of every app by default.
	Allow    []string `yaml:"allow,omitempty" json:"allow,omitempty"`
	AllowAll bool     `yaml:"allowAll,omitempty" json:"allowAll,omitempty"`

	// Permission is the policy for computer reads and actions: deny (default),
	// ask or allow. The deny default prevents a remote caller from reading or
	// driving the desktop merely because the tools are registered.
	Permission string `yaml:"permission,omitempty" json:"permission,omitempty"`

	// Vision is an optional path to the visionocr helper. Empty disables OCR.
	Vision string `yaml:"vision,omitempty" json:"vision,omitempty"`
	// Profiles lists optional profile directories (for example .config/computer).
	Profiles []string `yaml:"profiles,omitempty" json:"profiles,omitempty"`
	// Graph is an optional route-graph JSON path. Empty disables recording.
	Graph string `yaml:"graph,omitempty" json:"graph,omitempty"`
	// ScreenshotDir holds screenshots. Empty uses the OS temp directory.
	ScreenshotDir string `yaml:"screenshotDir,omitempty" json:"screenshotDir,omitempty"`
	// ScreenMapDir holds learned per-app screen maps. Empty disables learning.
	ScreenMapDir string `yaml:"screenMapDir,omitempty" json:"screenMapDir,omitempty"`

	// Instructions appends computer guidance to every agent's system prompt.
	Instructions bool `yaml:"instructions,omitempty" json:"instructions,omitempty"`

	MaxNodes int `yaml:"maxNodes,omitempty" json:"maxNodes,omitempty"`
	MaxScan  int `yaml:"maxScan,omitempty" json:"maxScan,omitempty"`
}

// Validate checks the optional computer configuration.
func (c *ComputerConfig) Validate() error {
	if c == nil || !c.Enabled {
		return nil
	}

	if len(c.Allow) == 0 && !c.AllowAll {
		return fmt.Errorf("computer.allow must not be empty when enabled (or set computer.allowAll: true)")
	}

	for _, app := range c.Allow {
		if strings.TrimSpace(app) == "" {
			return fmt.Errorf("computer.allow must not contain empty app names")
		}
	}

	switch strings.ToLower(strings.TrimSpace(c.Permission)) {
	case "", "deny", "ask", "allow":
	default:
		return fmt.Errorf("computer.permission must be deny, ask or allow, got %q", c.Permission)
	}

	if c.MaxNodes < 0 {
		return fmt.Errorf("computer.maxNodes must not be negative")
	}
	if c.MaxScan < 0 {
		return fmt.Errorf("computer.maxScan must not be negative")
	}

	return nil
}

// PermissionEffect returns the configured computer action policy. The zero
// value is deny.
func (c *ComputerConfig) PermissionEffect() schema.PermissionEffect {
	if c == nil {
		return schema.PermissionEffectDeny
	}

	switch strings.ToLower(strings.TrimSpace(c.Permission)) {
	case "allow":
		return schema.PermissionEffectAllow
	case "ask":
		return schema.PermissionEffectAsk
	default:
		return schema.PermissionEffectDeny
	}
}

// EnabledComputer reports whether the tools should be registered.
func (c *ComputerConfig) EnabledComputer() bool {
	return c != nil && c.Enabled
}

// PermissionRules returns the inbound rules for computer reads and actions
// when enabled. The configured effect applies to both surfaces.
func (c *ComputerConfig) PermissionRules() []schema.PermissionRule {
	if !c.EnabledComputer() {
		return nil
	}

	effect := c.PermissionEffect()

	return []schema.PermissionRule{
		{Action: computer.PermissionRead, Resource: "*", Effect: effect},
		{Action: computer.PermissionAction, Resource: "*", Effect: effect},
	}
}

// PermissionRule returns the inbound rule for computer actions when enabled.
// It is kept for callers that only need the action policy.
func (c *ComputerConfig) PermissionRule() (schema.PermissionRule, bool) {
	if !c.EnabledComputer() {
		return schema.PermissionRule{}, false
	}

	return schema.PermissionRule{
		Action:   computer.PermissionAction,
		Resource: "*",
		Effect:   c.PermissionEffect(),
	}, true
}
