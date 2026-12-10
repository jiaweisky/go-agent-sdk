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
- computer_read returns TEXT (no image) and is the default for reading; computer_screenshot returns an IMAGE and is
  only for layout, icons, or controls without readable text. If you only need text, call computer_read, not
  computer_screenshot
- computer_observe (pass app, or omit app for the frontmost window)
- computer_activate / computer_launch; pass keep=true only when the user explicitly wants the app left focused; otherwise focus returns to chat at turn end
- computer_screenshot / computer_ocr (use OCR when the accessibility tree is thin); both activate the
  target first and the result reports app/title/activated so you can confirm which app was captured;
  pass display=true when the user must see the screenshot, QR code or visual (otherwise leave it unset)
- after computer_screenshot, read the target's pixel off the labeled grid (lines every 200px, labels every
  400px) and pass it as imageX/imageY to computer_click_at; the SDK maps it back, so do not compute global
  coordinates yourself. The inline image is the summary's view (view.width/view.scale); the top-level
  path/mime/bytes/pixelWidth/scale describe the saved capture, not the image you see
- the screenshot image is your primary signal for what is on screen: read controls and labels from the image
  instead of guessing from OCR or the accessibility tree. If small text (tabs, form labels) is unreadable, call
  computer_screenshot with region {x,y,w,h} (pixels of the current view) to zoom into that area, then click with
  imageX/imageY on the zoom
- vision-only apps (for example WeGame/CEF) expose only the top window node: computer_screenshot delivers a
  downscaled, gridded JPEG with the result, so read the control's pixel off the grid and click via
  imageX/imageY; read the returned path only when the result says the image was omitted
- before acting, confirm the active window/tab from observe: check app, window title and url. After a click,
  key, type or scroll, read the result's changed/changeRatio: changed=false usually means the input hit another
  window/tab or the wrong field, so re-observe and check title/url, fix the target, and never repeat the same
  coordinates; never conclude a popup is closed just because OCR stopped seeing its title (art-text titles are
  not OCR'd), confirm a visible change
- click_at/key/type/scroll_at/click_text/computer_act/computer_do_steps report windowChanged and activeTitle: when
  windowChanged=true a new window or page opened (the target now follows it), so call observe (pass the app)
  before further screenshot, zoom or clicks instead of acting on the old page
- if a screenshot is black or its app/title is not the target, call computer_activate
  for the target and retry; do not switch to bash/dxcam/PrintWindow scripts
- computer_act / computer_click_at (button=right) / computer_context_menu / computer_drag_at /
  computer_scroll_at / computer_key / computer_type
- computer_do_steps runs a bounded batch in one call: element actions (press/focus/setValue/scroll/showMenu),
  synthetic input (click_at/key/type/drag_at/scroll_at with x/y or imageX/imageY, combo, text, toX/toY, delta),
  and wait steps, each with an optional expect. It reports per-step effect for element steps and stops on
  no_effect/place_changed/failed expectation. Prefer it for a known sequence (for example click, ctrl+l, type,
  enter) instead of one tool call per action; after a synthetic step use target (not ref) for later element steps
- do not screenshot or narrate after every action: use changed/changeRatio and the observe text to decide, and
  take a screenshot only when the accessibility tree is unhelpful or you must see a visual; the image, not OCR,
  decides layout and where to click
- use computer_ocr only when the accessibility tree is thin and the image is unreadable; otherwise prefer observe
- to read a small region (a tab, form label, or a rect from computer_find_text), call computer_zoom with that
  global rect; it returns a readable crop and becomes the imageX/imageY reference
- to understand the current screen before planning or acting, prefer computer_read: it transcribes the visible
  UI text in one call and works for any GUI, including web pages. It uses fast local OCR first (source=ocr) and
  falls back to the vision reader for sparse or vision-only screens (source=vision); only if it errors outright,
  use computer_ocr/observe
- computer_read reads only the current viewport. For long content, scroll to the next part and read again (do not
  screenshot after every scroll). If the page has a URL (for example a web article), prefer webfetch on that URL
  to read the whole text in one request
- to click a visible text label (menu, tab, button text such as 机票 or 机+酒), use computer_find_text to locate it
  (returns its point/ref) and computer_click_text to click it directly; do not read coordinates off the screenshot
  for text you can locate by name. When OCR does not find it, find_text/click_text fall back to vision grounding
  (if enabled) and return a point; treat that point as approximate and verify with changed
- when computer_find_text already returned a point (especially role=grounded), click that exact point with
  computer_click_at x/y; do not re-query a different phrase. If computer_click_text reports element not found but
  you already have a grounded point, click_at that point instead
- to read web page content or lists, use webfetch (or the page's links/text from observe); do not drive the
  screen with bash/shell scripts
- if a page is JS-heavy or login-gated but exposes a public JSON/API endpoint (including on a subdomain), fetch
  that endpoint directly with webfetch and read the JSON; do not write temporary scripts or scrape the screen
- if webfetch fails because the page needs a login, cookies or a ticket (auth state), do not give up: drive the
  logged-in browser with the computer tools instead
- if a site blocks access (anti-bot, "request failed") or an entry leads to unrelated content (for example a
  hotel list instead of flights), stop and tell the user; do not switch to other sites or channels unless the
  user asks
- do not repeat a URL that redirected or failed and do not re-click the same coordinates after changed=false;
  change the entry point or fix the active tab instead
- computer_screens lists learned screens for an app; pass current=true to recognize the current screen
  (unknown screens report no match)
- computer_evidence returns the bounded evidence ledger (deduplicated, secret-redacted observations with
  sources); use it to ground a final answer in what was actually observed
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
const computerTurnReminder = "For GUI actions use the computer_* tools (observe, read, activate, launch, " +
	"screenshot, ocr, act, click_at, drag_at, scroll_at, key, type, slider_solve, pick_icons). " +
	"To understand the screen before planning or acting, prefer computer_read first: one call transcribes the " +
	"visible UI text for any GUI (including web pages) and falls back to OCR automatically, instead of many " +
	"screenshot/zoom/ocr rounds. computer_read reads only the viewport: scroll then read again for more, and for a " +
	"web article prefer webfetch on its URL; do not screenshot after every scroll. " +
	"If observe is vision-only or no_active_wnd, use computer_screenshot and click imageX/imageY " +
	"or x/y mapped by point = window.x + pixel/view.scale; do not hunt for an accessibility ref. " +
	"If the screenshot is black or shows another app, computer_activate the target and retry. " +
	"Prefer computer_do_steps to batch a known sequence into one call; to act on visible text use " +
	"computer_find_text/computer_click_text instead of reading coordinates off a screenshot; the screenshot " +
	"image is for layout and unknown visuals (zoom with region when needed); on changed=false re-observe to " +
	"check the active title/url instead of repeating coordinates; read web content with webfetch rather than bash; " +
	"if webfetch needs a login, cookies or a ticket, fall back to driving the logged-in browser with the computer tools. " +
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

// replayCommand handles "/replay [goal]": list the target app's routes, or
// replay the route for goal.
func (c *chat) replayCommand(goal string) {
	if c.computer == nil {
		c.console.write("computer tools are disabled; start chat with --computer\n")
		return
	}

	app := ""
	if target := c.computer.Target(); target != nil {
		app = target.App
	}

	if goal == "" {
		routes := c.computer.Routes(app)
		if len(routes) == 0 {
			c.console.write("(no recorded routes)\n")
			return
		}

		for _, route := range routes {
			state := "ok"
			if route.Disabled {
				state = "disabled"
			} else if route.Stale {
				state = "stale"
			}

			c.console.write(fmt.Sprintf("  [%s] %-12s %-28s steps=%d ok=%d miss=%d\n",
				state, route.App, route.Goal, len(route.Steps), route.Successes, route.Misses))
		}

		return
	}

	if app == "" {
		c.console.write("observe or activate an app first (computer_observe)\n")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	result, err := c.computer.ReplayRoute(ctx, app, goal)
	if err != nil {
		c.console.write(fmt.Sprintf("%s%v%s\n", yellow, err, reset))
		return
	}

	if result.Completed {
		c.console.write(fmt.Sprintf("%sreplayed %s%s for %s\n", cyan, result.RouteID, reset, app))
	} else {
		c.console.write(fmt.Sprintf("%sreplay diverged at step %d: expected %q, saw %q%s\n",
			yellow, result.DivergedAt, result.Expected, result.Seen, reset))
	}

	c.console.write(fmt.Sprintf("  scene: %s\n", sceneLine(result.Scene)))
}

// autoReplay tries a learned route before the model turn when the prompt matches
// a known route goal for the active app, and returns the input with the replay
// outcome prepended for the model.
func (c *chat) autoReplay(ctx context.Context, input string) string {
	if !c.autoApprove {
		return input
	}

	target := c.computer.Target()
	if target == nil {
		return input
	}

	goal := matchRouteGoal(c.computer.Routes(target.App), input)
	if goal == "" {
		return input
	}

	// The replay activates/observes the app; mark the turn as having used the
	// computer so focus returns to chat at turn end (unless the model keeps it).
	c.mu.Lock()
	c.computerUsed = true
	c.mu.Unlock()

	replayCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	result, err := c.computer.ReplayRoute(replayCtx, target.App, goal)
	if err != nil {
		return input
	}

	if result.Completed {
		return fmt.Sprintf("[computer replay] A learned route for %q completed. Current screen: %s.\n%s",
			goal, sceneLine(result.Scene), input)
	}

	return fmt.Sprintf("[computer replay] A learned route for %q diverged at step %d (expected %q, saw %q); continue from the current screen.\n%s",
		goal, result.DivergedAt, result.Expected, result.Seen, input)
}

// matchRouteGoal finds a non-disabled, non-stale route whose goal is an exact
// match or a prefix of the prompt, preferring the longest goal. It avoids
// substring matching so a negated prompt ("do not open settings") does not
// trigger an unrelated route.
func matchRouteGoal(routes []computer.Route, input string) string {
	query := strings.ToLower(strings.TrimSpace(input))
	if query == "" {
		return ""
	}

	best := ""

	for _, route := range routes {
		if route.Disabled || route.Stale || route.Goal == "" || len(route.Steps) == 0 {
			continue
		}

		goal := strings.ToLower(strings.TrimSpace(route.Goal))
		if goal == "" {
			continue
		}

		matched := goal == query || strings.HasPrefix(query, goal)

		if matched && len(goal) > len(best) {
			best = route.Goal
		}
	}

	return best
}

func sceneLine(scene *computer.Scene) string {
	if scene == nil {
		return "(no scene)"
	}

	return fmt.Sprintf("%s / %s, %d nodes", scene.App, scene.Window, scene.Count())
}
