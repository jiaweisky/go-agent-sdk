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

// computerSystemPrompt tells the model to stay on the computer_* tools instead
// of falling back to ad-hoc shell and helper scripts.
const computerSystemPrompt = `You are a helpful assistant.

When a task involves controlling a GUI app, prefer the computer_* tools:
- computer_observe (pass app, or omit app for the frontmost window)
- computer_activate / computer_launch; pass keep=true only when the user explicitly wants the app left focused; otherwise focus returns to chat at turn end
- computer_screenshot / computer_ocr (use OCR when the accessibility tree is thin); both activate the
  target first and the result reports app/title/activated so you can confirm which app was captured;
  pass display=true when the user must see the screenshot, QR code or visual (otherwise leave it unset)
- after computer_screenshot, read the target's pixel off the labeled grid (lines every 200px, labels every
  400px) and pass it as imageX/imageY to computer_click_at; the SDK maps it back, so do not compute global
  coordinates yourself
- vision-only apps (for example WeGame/CEF) expose only the top window node: computer_screenshot delivers a
  downscaled, gridded JPEG with the result, so read the control's pixel off the grid and click via
  imageX/imageY; read the returned path only when the result says the image was omitted
- after a click or key, read the result's changed/changeRatio: changed=false means the screen did not
  move, so the click missed and you must re-screenshot and aim again; never conclude a popup is closed
  just because OCR stopped seeing its title (art-text titles are not OCR'd), confirm a visible change
- if a screenshot is black or its app/title is not the target, activation failed: call computer_activate
  for the target and retry; do not switch to bash/dxcam/PrintWindow scripts
- computer_act / computer_click_at (button=right) / computer_context_menu / computer_drag_at /
  computer_scroll_at / computer_key / computer_type
- computer_slider_solve / computer_pick_icons auto-detect the captcha layout, image, track,
  icons, and confirm button
- call slider_solve/pick_icons with no geometry first; pass dialog, piece/gap points,
  or explicit icons/image only after auto-detection fails
- do not hand-crop templates or compute drag gain with bash/PIL; for outline/ghost sliders
  pass the measured piece and gap global points and the tool computes the thumb drag
- icon captchas number selected tiles 1/2/3; clicking a selected tile cancels it,
  so re-check what is selected before confirming
- slider_solve and pick_icons verify the result automatically: solved means the prompt
  disappeared or a success message appeared; rejected/failed means verify and retry;
  selection_unverified means fix missing icon clicks before confirming; unconfirmed means
  click confirm
- on rejected/failed read the hint before retrying: it carries the detected piece/gap or
  per-icon points and scores plus the confirm point, so pass corrected coordinates, track,
  or confirm on the next call

If computer_observe(app) fails, call computer_activate for that app (or computer_observe with no app) and retry.
Do not fall back to osascript, screencapture, PowerShell SendKeys, AutoHotkey, or ad-hoc helper scripts
unless the computer_* tools have failed.
Pass goal on actions for multi-step tasks so routes can be recorded.`

// computerTurnReminder is appended to every user prompt so a resumed session
// re-evaluates the computer_* tools instead of reusing old shell helpers.
const computerTurnReminder = "For GUI actions use the computer_* tools (observe, activate, launch, " +
	"screenshot, ocr, act, click_at, drag_at, scroll_at, key, type, slider_solve, pick_icons). " +
	"If observe is vision-only or no_active_wnd, use computer_screenshot and click imageX/imageY " +
	"or x/y mapped by point = window.x + pixel/scale; do not hunt for an accessibility ref. " +
	"If the screenshot is black or shows another app, computer_activate the target and retry. " +
	"Captcha tools auto-detect the layout; only pass dialog/piece/gap/icon/image overrides " +
	"after auto-detection fails. Do not reuse ad-hoc shell or helper scripts from earlier " +
	"sessions unless those tools fail; re-evaluate the tools on every turn."

// computerPlugin registers the computer tools through PluginContext.Tools, so
// they behave like any other application tool (events, permissions, rendering).
// The same controller backs the /computer command.
func computerPlugin(controller *computer.Controller) agent.PluginConfig {
	return computer.PluginWithOptions(computerPluginID, controller, computer.PluginOptions{})
}

func (c *chat) computerCommand(input string) {
	rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(input), "/computer"))
	if c.computer == nil {
		if c.computerErr != nil {
			c.console.write(fmt.Sprintf("%scomputer unavailable: %v%s\n", yellow, c.computerErr, reset))
		} else {
			c.console.write("computer tools are disabled; start chat with --computer --computer-allow <apps>\n")
		}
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
	case rest == "history" || strings.HasPrefix(rest, "history "):
		c.computerHistory(strings.TrimSpace(strings.TrimPrefix(rest, "history")))
	case rest == "routes" || strings.HasPrefix(rest, "routes "):
		c.computerRoutes(strings.TrimSpace(strings.TrimPrefix(rest, "routes")))
	case rest == "repair" || strings.HasPrefix(rest, "repair "):
		c.computerRepair(strings.TrimSpace(strings.TrimPrefix(rest, "repair")))
	case rest == "profile" || strings.HasPrefix(rest, "profile "):
		c.computerProfile(strings.TrimSpace(strings.TrimPrefix(rest, "profile")))
	default:
		c.console.write("usage: /computer [status | allow | reset | inspect | history | routes | repair | profile] [app]\n")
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

func (c *chat) computerProfile(app string) {
	profile := c.computer.Profile(app)
	if profile == nil {
		c.console.write("(no profile for this app)\n")
		return
	}

	c.console.write(fmt.Sprintf("%s%s%s\n", bold, profile.App, reset))
	for _, note := range profile.Notes {
		c.console.write("  " + note + "\n")
	}

	for name, key := range profile.Shortcuts {
		c.console.write(fmt.Sprintf("  shortcut %s = %s\n", name, key))
	}

	for _, region := range profile.Regions {
		c.console.write(fmt.Sprintf("  region %-10s role=%s name~%q\n", region.Name, region.Role, region.NameMatch))
	}
}

func (c *chat) computerRoutes(app string) {
	routes := c.computer.RouteSummaries(app, 20)
	if len(routes) == 0 {
		c.console.write("(no recorded routes)\n")
		return
	}

	for _, route := range routes {
		state := "ok"
		if route.Stale {
			state = "stale"
		}

		goal := route.Goal
		if goal == "" {
			goal = "(no goal)"
		}

		c.console.write(fmt.Sprintf("  [%s] %-12s %-24s %d step(s)  verified %s\n",
			state, route.App, goal, route.Steps,
			time.Unix(route.LastVerified, 0).Format("15:04:05")))
	}
}

func (c *chat) computerRepair(app string) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if app != "" {
		if _, err := c.computer.ObserveApp(ctx, app); err != nil {
			c.console.write(fmt.Sprintf("%s%v%s\n", yellow, err, reset))
			return
		}
	}

	repaired, stale, err := c.computer.Repair(ctx)
	if err != nil {
		c.console.write(fmt.Sprintf("%s%v%s\n", yellow, err, reset))
		return
	}

	c.console.write(fmt.Sprintf("routes: %d refreshed, %d marked stale\n", repaired, stale))
}

func (c *chat) computerHistory(app string) {
	transitions := c.computer.History(app)
	if len(transitions) == 0 {
		c.console.write("(no recorded transitions)\n")
		return
	}

	const shown = 10
	start := len(transitions) - shown
	if start < 0 {
		start = 0
	}

	for _, transition := range transitions[start:] {
		c.console.write(fmt.Sprintf("  %s  %-12s %-8s %s -> %s\n",
			time.Unix(transition.ObservedAt, 0).Format("15:04:05"),
			transition.App, transition.Event, transition.Label, transition.To))
	}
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
