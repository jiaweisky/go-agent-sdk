package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
	"github.com/jiaweisky/go-agent-sdk/pkg/computer"
)

const computerPluginID = "chat-computer"

// computerPlugin registers the computer tools through PluginContext.Tools, so
// they behave like any other application tool (events, permissions, rendering).
// The same controller backs the /computer command.
func computerPlugin(controller *computer.Controller) agent.PluginConfig {
	return agent.PluginConfig{
		ID: computerPluginID,
		Func: func(ctx *agent.PluginContext) (func(), error) {
			tools := controller.Tools()
			unregisters := make([]func(), 0, len(tools))
			for _, tool := range tools {
				unregister, err := ctx.Tools.Register(tool)
				if err != nil {
					for _, done := range unregisters {
						done()
					}
					return nil, err
				}
				unregisters = append(unregisters, unregister)
			}
			return func() {
				for _, done := range unregisters {
					done()
				}
			}, nil
		},
	}
}

func (c *chat) computerCommand(input string) {
	rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(input), "/computer"))
	if c.computer == nil {
		c.console.write(fmt.Sprintf("%scomputer unavailable: %v%s\n", yellow, c.computerErr, reset))
		return
	}

	switch {
	case rest == "" || rest == "status" || strings.HasPrefix(rest, "status "):
		c.computerStatus(strings.TrimSpace(strings.TrimPrefix(rest, "status")))
	case rest == "reset":
		c.computer.ResetAllow()
		c.console.write("allow list cleared (every application is allowed)\n")
	case strings.HasPrefix(rest, "allow "):
		app := strings.TrimSpace(strings.TrimPrefix(rest, "allow "))
		if app == "" {
			c.console.write("usage: /computer allow <app>\n")
			return
		}

		c.computer.Allow(app)
		c.console.write(fmt.Sprintf("allowed %s%s%s\n", cyan, app, reset))
	case rest == "inspect" || strings.HasPrefix(rest, "inspect "):
		c.computerInspect(strings.TrimSpace(strings.TrimPrefix(rest, "inspect")))
	default:
		c.console.write("usage: /computer [status [app] | allow <app> | reset | inspect [app]]\n")
	}
}

func (c *chat) computerStatus(app string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	allowed := c.computer.Allowed()
	sort.Strings(allowed)
	if len(allowed) == 0 {
		allowed = []string{"(all)"}
		if c.computer.Restricted() {
			allowed = []string{"(none)"}
		}
	}
	c.console.write(fmt.Sprintf("%sComputer%s  allow: %s\n", bold, reset, strings.Join(allowed, ", ")))
	scene, err := c.computerScene(ctx, app)
	if err != nil {
		c.console.write(fmt.Sprintf("  %sobserve failed: %v%s\n", yellow, err, reset))
		c.console.write("  hint: grant Accessibility in System Settings, then retry\n")
		return
	}
	c.console.write(fmt.Sprintf("  %s  window=%q  mode=%s  nodes=%d\n",
		scene.App, scene.Window, scene.InputMode, scene.Count()))
}

// computerScene observes app, or the last target when app is empty, so
// /computer reflects the app being worked on rather than the terminal.
func (c *chat) computerScene(ctx context.Context, app string) (*computer.Scene, error) {
	if app == "" {
		if target := c.computer.Target(); target != nil {
			app = target.App
		}
	}

	if app != "" {
		return c.computer.ObserveApp(ctx, app)
	}

	return c.computer.Observe(ctx)
}

func (c *chat) computerInspect(app string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	scene, err := c.computerScene(ctx, app)
	if err != nil {
		c.console.write(fmt.Sprintf("%s%v%s\n", yellow, err, reset))
		return
	}
	c.console.write(fmt.Sprintf("%s%s / %s  mode=%s  nodes=%d%s\n",
		bold, scene.App, scene.Window, scene.InputMode, scene.Count(), reset))
	scene.Walk(func(n *computer.Node) {
		if n.Name == "" && n.Value == "" && len(n.Actions) == 0 {
			return
		}
		label := n.Name
		if label == "" {
			label = n.Value
		}
		c.console.write(fmt.Sprintf("  %s%-6s %-20s %-18s [%d,%d %dx%d] %s\n",
			cyan, n.ID, truncateRunes(label, 20), n.Role,
			int(n.Bounds.X), int(n.Bounds.Y), int(n.Bounds.W), int(n.Bounds.H),
			strings.Join(n.Actions, ",")))
	})
}
