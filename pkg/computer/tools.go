package computer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
)

const (
	observeTimeout    = 15 * time.Second
	actTimeout        = 30 * time.Second
	screenshotTimeout = 15 * time.Second
	readTimeout       = 90 * time.Second
)

// PermissionAction is the permission action GUI-changing tools require, so a
// host can ask before the agent drives the UI.
const PermissionAction = "computer_act"

// PermissionRead gates desktop inspection tools (observe, screenshot, OCR).
const PermissionRead = "computer_read"

func readTool(tool agent.Tool) agent.Tool {
	tool.Permission = PermissionRead

	return tool
}

// Tools returns the agent-facing computer tools bound to c.
func (c *Controller) Tools() []agent.Tool {
	tools := []agent.Tool{
		c.observeTool(),
		c.findTool(),
		c.findTextTool(),
		c.elementAtTool(),
		c.activateTool(),
		c.launchTool(),
		c.ocrTool(),
		c.readTool(),
		c.actTool(),
		c.clickTextTool(),
		c.clickAtTool(),
		c.doStepsTool(),
		c.contextMenuTool(),
		c.dragAtTool(),
		c.scrollAtTool(),
		c.sliderSolveTool(),
		c.pickIconsTool(),
		c.keyTool(),
		c.typeTool(),
		c.waitTool(),
		c.screenshotTool(),
		c.zoomTool(),
		c.screensTool(),
		c.evidenceTool(),
		c.routesTool(),
		c.runRouteTool(),
		c.repairTool(),
		c.profileTool(),
	}

	for i := range tools {
		tools[i].Meta = computerToolMeta(tools[i].Name)
	}

	return tools
}

// computerToolMeta is the host-facing metadata for one computer tool.
func computerToolMeta(name string) agent.ToolMeta {
	meta := agent.ToolMeta{Concurrency: "serial"}

	switch name {
	case "computer_observe":
		meta.Risk = "read"
		meta.Entry = true
	case "computer_find", "computer_element_at", "computer_ocr", "computer_read", "computer_screenshot", "computer_zoom",
		"computer_find_text", "computer_screens", "computer_evidence", "computer_wait_for", "computer_routes", "computer_profile":
		meta.Risk = "read"
	case "computer_act":
		meta.Risk = "write"
		meta.Batchable = true
	case "computer_click_text":
		meta.Risk = "write"
		meta.Batchable = true
	default:
		meta.Risk = "write"
	}

	return meta
}

// define builds a typed tool while keeping the handler's context, which
// agent.DefineTool drops. The context matters here because wait and screenshot
// must stop when the turn is aborted.
func define[In, Out any](name, description string, fn func(context.Context, In) (Out, error)) agent.Tool {
	return agent.Tool{
		Name:        name,
		Description: description,
		Parameters:  agent.SchemaForType(reflect.TypeOf((*In)(nil)).Elem()),
		Handler: func(ctx context.Context, input any, _ agent.ToolContext) (any, error) {
			var typed In

			if input != nil {
				data, err := json.Marshal(input)
				if err != nil {
					return nil, fmt.Errorf("tool %s: marshal arguments: %w", name, err)
				}

				if err := json.Unmarshal(data, &typed); err != nil {
					return nil, fmt.Errorf("tool %s: unmarshal arguments into %T: %w", name, typed, err)
				}
			}

			return fn(ctx, typed)
		},
	}
}

// bounded adds a timeout unless the caller already set a deadline.
func bounded(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}

	return context.WithTimeout(ctx, timeout)
}

type observeInput struct {
	App string `json:"app,omitempty" jsonschema:"App to observe in the background; empty observes the frontmost."`
}

func (c *Controller) observeTool() agent.Tool {
	return readTool(define("computer_observe",
		"Observe a window and return its accessibility tree: app, window, input mode and nodes. "+
			"Pass app to inspect a background app without stealing focus. If a named app has no accessible "+
			"window, call computer_activate or computer_launch, or observe the frontmost window.",
		func(ctx context.Context, in observeInput) (*Scene, error) {
			ctx, cancel := bounded(ctx, observeTimeout)
			defer cancel()

			return c.ObserveApp(ctx, in.App)
		}))
}

type activateInput struct {
	App  string `json:"app,omitempty" jsonschema:"App to activate; empty activates the last target."`
	Keep bool   `json:"keep,omitempty" jsonschema:"Keep this app foreground after the turn; use only when the user explicitly wants it left open."`
}

type activateOutput struct {
	OK             bool   `json:"ok"`
	App            string `json:"app"`
	PID            int    `json:"pid"`
	KeepForeground bool   `json:"keepForeground,omitempty"`
}

func (c *Controller) activateTool() agent.Tool {
	tool := define("computer_activate",
		"Bring an app to the front. Switching apps clears the observed scene, so call computer_observe after "+
			"activating a different app before computer_act.",
		func(ctx context.Context, in activateInput) (activateOutput, error) {
			ctx, cancel := bounded(ctx, observeTimeout)
			defer cancel()

			window, err := c.Activate(ctx, in.App)
			if err != nil {
				return activateOutput{}, err
			}

			return activateOutput{OK: true, App: window.App, PID: window.PID, KeepForeground: in.Keep}, nil
		})
	tool.Permission = PermissionAction

	return tool
}

type findInput struct {
	Query string `json:"query" jsonschema:"Case-insensitive text matched against an element's name, value or role."`
}

type findOutput struct {
	Matches []Node `json:"matches"`
}

func (c *Controller) findTool() agent.Tool {
	return readTool(define("computer_find",
		"Find elements in the last observed window by name, value or role; returns refs usable with computer_act.",
		func(ctx context.Context, in findInput) (findOutput, error) {
			ctx, cancel := bounded(ctx, observeTimeout)
			defer cancel()

			matches, err := c.Find(ctx, in.Query)

			return findOutput{Matches: matches}, err
		}))
}

type elementAtInput struct {
	X int `json:"x" jsonschema:"Screen x coordinate in points."`
	Y int `json:"y" jsonschema:"Screen y coordinate in points."`
}

func (c *Controller) elementAtTool() agent.Tool {
	return readTool(define("computer_element_at",
		"Resolve a global screen point (points) to the element under it; returns a ref usable with computer_act. "+
			"Use computer_screenshot's view.scale to convert image pixels to points.",
		func(ctx context.Context, in elementAtInput) (*Node, error) {
			ctx, cancel := bounded(ctx, observeTimeout)
			defer cancel()

			return c.ElementAt(ctx, in.X, in.Y)
		}))
}

type launchInput struct {
	App  string `json:"app" jsonschema:"App name to launch."`
	Keep bool   `json:"keep,omitempty" jsonschema:"Keep this app foreground after the turn; use only when the user explicitly wants it left open."`
}

type launchOutput struct {
	OK             bool   `json:"ok"`
	App            string `json:"app"`
	PID            int    `json:"pid"`
	KeepForeground bool   `json:"keepForeground,omitempty"`
}

func (c *Controller) launchTool() agent.Tool {
	tool := define("computer_launch",
		"Launch an app that is not running, wait for its window, and target it. "+
			"Use it when computer_observe reports that the app is not running.",
		func(ctx context.Context, in launchInput) (launchOutput, error) {
			ctx, cancel := bounded(ctx, observeTimeout)
			defer cancel()

			window, err := c.Launch(ctx, in.App)
			if err != nil {
				return launchOutput{}, err
			}

			return launchOutput{OK: true, App: window.App, PID: window.PID, KeepForeground: in.Keep}, nil
		})
	tool.Permission = PermissionAction

	return tool
}

type ocrInput struct {
	Limit   int  `json:"limit,omitempty" jsonschema:"Maximum candidates; defaults to 30."`
	Display bool `json:"display,omitempty" jsonschema:"Show the OCR screenshot to the user; use it for QR codes or other visuals the user must see."`
}

type ocrOutput struct {
	Candidates []Candidate       `json:"candidates"`
	Screenshot *ScreenshotResult `json:"screenshot,omitempty"`
}

func (c *Controller) ocrTool() agent.Tool {
	return readTool(define("computer_ocr",
		"Run local OCR and return text candidates each with a global point and, when possible, an accessibility "+
			"ref. Use it when you need text together with click coordinates or refs; for plain reading prefer "+
			"computer_read.",
		func(ctx context.Context, in ocrInput) (ocrOutput, error) {
			ocrCtx, cancel := bounded(ctx, observeTimeout)
			candidates, err := c.OCR(ocrCtx, in.Limit)
			cancel()
			if err != nil {
				return ocrOutput{}, err
			}

			out := ocrOutput{Candidates: candidates}
			if in.Display {
				shotCtx, cancel := bounded(ctx, screenshotTimeout)
				shot, err := c.Screenshot(shotCtx)
				cancel()
				if err != nil {
					return ocrOutput{}, err
				}

				shot.UserVisible = true
				out.Screenshot = &shot
			}

			return out, nil
		}))
}

type findTextInput struct {
	Query string `json:"query" jsonschema:"Visible text to find (case-insensitive substring)."`
	Limit int    `json:"limit,omitempty" jsonschema:"Maximum OCR candidates to scan; defaults 30."`
}

type findTextOutput struct {
	Matches []Candidate `json:"matches"`
}

func (c *Controller) findTextTool() agent.Tool {
	return readTool(define("computer_find_text",
		"Find visible text on the target (OCR, or the accessibility tree when OCR is unavailable) and return "+
			"matches with a global point and rect. Use it to locate a label such as 机+酒, then click its point "+
			"with computer_click_at or use computer_click_text. Prefer this over reading a downscaled screenshot.",
		func(ctx context.Context, in findTextInput) (findTextOutput, error) {
			ctx, cancel := bounded(ctx, readTimeout)
			defer cancel()

			matches, err := c.locateText(ctx, in.Query, in.Limit)

			return findTextOutput{Matches: matches}, err
		}))
}

type clickTextInput struct {
	Query  string `json:"query" jsonschema:"Visible text to click (case-insensitive substring)."`
	Button string `json:"button,omitempty" jsonschema:"Mouse button: left (default), right or middle."`
	Limit  int    `json:"limit,omitempty" jsonschema:"Maximum OCR candidates to scan; defaults 30."`
	Goal   string `json:"goal,omitempty" jsonschema:"Optional goal label; verified actions form a route."`
}

type clickTextOutput struct {
	OK            bool    `json:"ok"`
	Text          string  `json:"text"`
	Point         Point   `json:"point"`
	Ref           string  `json:"ref,omitempty"`
	Changed       *bool   `json:"changed,omitempty"`
	ChangeRatio   float64 `json:"changeRatio,omitempty"`
	WindowChanged bool    `json:"windowChanged,omitempty"`
	ActiveTitle   string  `json:"activeTitle,omitempty"`
}

func (c *Controller) clickTextTool() agent.Tool {
	tool := define("computer_click_text",
		"Find visible text (OCR, or the accessibility tree when OCR is unavailable) and click its center "+
			"directly, with no screenshot reading or manual coordinates. If the match carries an accessibility "+
			"ref it presses that element; otherwise it clicks the OCR point. Returns the matched text, point and "+
			"changed/changeRatio.",
		func(ctx context.Context, in clickTextInput) (clickTextOutput, error) {
			ctx, cancel := bounded(ctx, readTimeout)
			defer cancel()

			matches, err := c.locateText(ctx, in.Query, in.Limit)
			if err != nil {
				return clickTextOutput{}, err
			}
			if len(matches) == 0 {
				return clickTextOutput{}, fmt.Errorf("%w: %q", ErrElementNotFound, in.Query)
			}

			best := matches[0]
			if best.Ref == "" && (best.Rect.W <= 0 || best.Rect.H <= 0) {
				return clickTextOutput{}, fmt.Errorf("computer: %q matched text without coordinates; use a box-capable OCR provider or click by image coordinates", in.Query)
			}

			previous := c.lastScreenshot()
			goal := strings.TrimSpace(in.Goal)
			out := clickTextOutput{OK: true, Text: best.Text, Point: best.Point, Ref: best.Ref}

			if best.Ref != "" {
				if _, err := c.ActWithGoal(ctx, best.Ref, "press", nil, goal); err != nil {
					return clickTextOutput{}, err
				}

				return out, nil
			}

			event := SyntheticEvent{Kind: "click", Button: in.Button, X: best.Point.X, Y: best.Point.Y}
			before := c.Target()
			if err := c.SynthesizeWithGoal(ctx, event, goal); err != nil {
				return clickTextOutput{}, err
			}
			out.WindowChanged, out.ActiveTitle, out.Changed, out.ChangeRatio = c.adoptAfterVisualChange(ctx, before, previous)

			return out, nil
		})
	tool.Permission = PermissionAction

	return tool
}

// locateText finds visible text via OCR, or via the accessibility tree when OCR
// is not configured, ranked by match quality then confidence.
func (c *Controller) locateText(ctx context.Context, query string, limit int) ([]Candidate, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, errors.New("computer: find_text needs a query")
	}

	var matches []Candidate
	if recognizer := c.localizerRecognizer(); recognizer != nil {
		candidates, err := c.ocrWith(ctx, recognizer, limit)
		if err != nil {
			return nil, err
		}
		for _, candidate := range candidates {
			if textMatchScore(candidate.Text, q) > 0 {
				matches = append(matches, candidate)
			}
		}
	} else {
		nodes, err := c.Find(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, node := range nodes {
			matches = append(matches, Candidate{
				Text:  node.Name,
				Rect:  node.Bounds,
				Point: Point{X: int(node.Bounds.X + node.Bounds.W/2), Y: int(node.Bounds.Y + node.Bounds.H/2)},
				Ref:   node.ID,
				Role:  node.Role,
				Name:  node.Name,
			})
		}
	}

	sort.SliceStable(matches, func(i, j int) bool {
		si := textMatchScore(matches[i].Text, q)
		sj := textMatchScore(matches[j].Text, q)
		if si != sj {
			return si > sj
		}

		return matches[i].Confidence > matches[j].Confidence
	})

	if len(matches) == 0 && c.grounder != nil {
		if point, err := c.GroundTarget(ctx, q); err == nil {
			return []Candidate{{
				Text:  q,
				Name:  q,
				Role:  "grounded",
				Point: point,
				Rect:  Rect{X: float64(point.X - 4), Y: float64(point.Y - 4), W: 8, H: 8},
			}}, nil
		}
	}

	return matches, nil
}

// textMatchScore ranks a candidate against a query: exact > prefix > substring.
func textMatchScore(text, query string) int {
	t := strings.ToLower(strings.TrimSpace(text))
	q := strings.ToLower(strings.TrimSpace(query))
	if t == "" || q == "" {
		return 0
	}

	switch {
	case t == q:
		return 3
	case strings.HasPrefix(t, q):
		return 2
	case strings.Contains(t, q):
		return 1
	default:
		return 0
	}
}

type actInput struct {
	Ref    string `json:"ref" jsonschema:"Element ref from computer_observe or computer_find."`
	Action string `json:"action" jsonschema:"One of press, focus, setValue, scroll or showMenu."`
	Value  string `json:"value,omitempty" jsonschema:"Text for setValue."`
	Delta  int    `json:"delta,omitempty" jsonschema:"Scroll amount: positive scrolls down, negative up."`
	Goal   string `json:"goal,omitempty" jsonschema:"Optional goal; same-goal actions form a route."`
}

func (c *Controller) actTool() agent.Tool {
	tool := define("computer_act",
		"Perform an action on an element, then re-observe and return the scene diff. showMenu opens "+
			"a context menu. The target app must still be frontmost; if focus or the app changed, call "+
			"computer_activate and then computer_observe before acting. Pass goal for multi-step tasks "+
			"so verified actions form a reusable route; when verified is false, re-observe before continuing.",
		func(ctx context.Context, in actInput) (*ActResult, error) {
			if err := validateAction(in.Action); err != nil {
				return nil, err
			}

			args := map[string]any{}
			if in.Value != "" {
				args["value"] = in.Value
			}

			if in.Delta != 0 {
				args["delta"] = in.Delta
			}

			ctx, cancel := bounded(ctx, actTimeout)
			defer cancel()

			return c.ActWithGoal(ctx, in.Ref, in.Action, args, in.Goal)
		})
	tool.Permission = PermissionAction

	return tool
}

func validateAction(action string) error {
	switch action {
	case "press", "focus", "setValue", "scroll", "showMenu":
		return nil
	default:
		return fmt.Errorf("computer: unknown action %q", action)
	}
}

type clickAtInput struct {
	X      *int   `json:"x,omitempty" jsonschema:"Global screen x in points; pass with y, or use imageX/imageY instead."`
	Y      *int   `json:"y,omitempty" jsonschema:"Global screen y in points; pass with x, or use imageX/imageY instead."`
	ImageX *int   `json:"imageX,omitempty" jsonschema:"x in the last computer_screenshot image; mapped through its view.scale."`
	ImageY *int   `json:"imageY,omitempty" jsonschema:"y in the last computer_screenshot image; mapped through its view.scale."`
	Button string `json:"button,omitempty" jsonschema:"Mouse button: left (default), right or middle."`
	Goal   string `json:"goal,omitempty" jsonschema:"Optional goal; same-goal actions form a route."`
}

type syntheticOutput struct {
	OK            bool    `json:"ok"`
	Status        string  `json:"status,omitempty"`
	Message       string  `json:"message,omitempty"`
	Hint          string  `json:"hint,omitempty"`
	Changed       *bool   `json:"changed,omitempty"`
	ChangeRatio   float64 `json:"changeRatio,omitempty"`
	WindowChanged bool    `json:"windowChanged,omitempty"`
	ActiveTitle   string  `json:"activeTitle,omitempty"`
}

func (c *Controller) clickAtTool() agent.Tool {
	tool := define("computer_click_at",
		"Click a global screen point (x/y), or pass imageX/imageY as pixels from the last "+
			"computer_screenshot image (the SDK maps them through that image's scale). Use button=right for "+
			"context menus. The target is activated automatically when it lost focus. After the click it "+
			"reports changed/changeRatio: changed=false means the screen did not change, so the click missed "+
			"its target and you must re-observe before retrying.",
		func(ctx context.Context, in clickAtInput) (syntheticOutput, error) {
			ctx, cancel := bounded(ctx, actTimeout)
			defer cancel()

			button := strings.ToLower(strings.TrimSpace(in.Button))
			switch button {
			case "", "left":
				button = ""
			case "right", "middle":
			default:
				return syntheticOutput{OK: false}, fmt.Errorf("computer: unknown mouse button %q", in.Button)
			}

			x, y := 0, 0
			switch {
			case in.ImageX != nil || in.ImageY != nil:
				shot := c.lastScreenshot()
				if shot == nil {
					return syntheticOutput{OK: false}, errors.New("computer: call computer_screenshot before using image coordinates")
				}

				imageX, imageY := 0, 0
				if in.ImageX != nil {
					imageX = *in.ImageX
				}
				if in.ImageY != nil {
					imageY = *in.ImageY
				}

				var err error
				x, y, err = mapScreenshotPoint(*shot, imageX, imageY)
				if err != nil {
					return syntheticOutput{OK: false}, err
				}
			case in.X != nil && in.Y != nil:
				x, y = *in.X, *in.Y
			default:
				return syntheticOutput{OK: false}, errors.New("computer: click needs x and y, or imageX and imageY")
			}

			previous := c.lastScreenshot()
			before := c.Target()

			err := c.SynthesizeWithGoal(ctx, SyntheticEvent{
				Kind: "click", Button: button, X: x, Y: y,
			}, in.Goal)

			output := syntheticOutput{OK: err == nil}
			if err == nil {
				output.WindowChanged, output.ActiveTitle, output.Changed, output.ChangeRatio = c.adoptAfterVisualChange(ctx, before, previous)
			}

			return output, err
		})
	tool.Permission = PermissionAction

	return tool
}

type dragAtInput struct {
	FromX          int    `json:"fromX" jsonschema:"Global screen x in points where the drag starts."`
	FromY          int    `json:"fromY" jsonschema:"Global screen y in points where the drag starts."`
	ToX            int    `json:"toX" jsonschema:"Global screen x in points where the drag ends."`
	ToY            int    `json:"toY" jsonschema:"Global screen y in points where the drag ends."`
	Steps          int    `json:"steps,omitempty" jsonschema:"Interpolation steps; defaults to 20."`
	DurationMillis int    `json:"durationMillis,omitempty" jsonschema:"Drag duration in milliseconds; defaults to 300."`
	Goal           string `json:"goal,omitempty" jsonschema:"Optional goal; same-goal actions form a route."`
}

func (c *Controller) dragAtTool() agent.Tool {
	tool := define("computer_drag_at",
		"Press the left mouse button at (fromX,fromY), drag to (toX,toY), and release. "+
			"Use it for slider puzzles and drag targets; the target is activated automatically when it lost focus.",
		func(ctx context.Context, in dragAtInput) (syntheticOutput, error) {
			ctx, cancel := bounded(ctx, actTimeout)
			defer cancel()

			hadCaptcha := c.captchaVisible(ctx)
			before := c.Target()

			err := c.SynthesizeWithGoal(ctx, SyntheticEvent{
				Kind:   "drag",
				X:      in.FromX,
				Y:      in.FromY,
				ToX:    in.ToX,
				ToY:    in.ToY,
				Steps:  in.Steps,
				Millis: in.DurationMillis,
			}, in.Goal)
			if err != nil {
				return syntheticOutput{}, err
			}

			status := CaptchaDispatched
			message := ""
			if hadCaptcha {
				status, message = c.captchaStatus(ctx)
			}

			hint := captchaHint(status)
			if status == CaptchaRejected || status == CaptchaFailed {
				steps := in.Steps
				if steps <= 0 {
					steps = 20
				}
				if steps > 200 {
					steps = 200
				}

				millis := in.DurationMillis
				if millis <= 0 {
					millis = 300
				}
				if millis > 5000 {
					millis = 5000
				}

				hint = fmt.Sprintf("drag (%d,%d)->(%d,%d), steps=%d, durationMillis=%d; %s",
					in.FromX, in.FromY, in.ToX, in.ToY, steps, millis, hint)
			}

			windowChanged := c.AdoptActiveWindow(ctx, before)
			title := ""
			if target := c.Target(); target != nil {
				title = target.Title
			}

			return syntheticOutput{OK: true, Status: status, Message: message, Hint: hint, WindowChanged: windowChanged, ActiveTitle: title}, nil
		})
	tool.Permission = PermissionAction

	return tool
}

type contextMenuInput struct {
	Ref  string `json:"ref,omitempty" jsonschema:"Element ref to show its context menu."`
	X    *int   `json:"x,omitempty" jsonschema:"Global screen x to right-click when ref is empty."`
	Y    *int   `json:"y,omitempty" jsonschema:"Global screen y to right-click when ref is empty."`
	Goal string `json:"goal,omitempty" jsonschema:"Optional goal; same-goal actions form a route."`
}

type contextMenuItem struct {
	Ref    string `json:"ref"`
	Role   string `json:"role"`
	Name   string `json:"name,omitempty"`
	Bounds Rect   `json:"bounds"`
}

type contextMenuOutput struct {
	OK    bool              `json:"ok"`
	Items []contextMenuItem `json:"items,omitempty"`
	Hint  string            `json:"hint,omitempty"`
}

func (c *Controller) nodeBounds(ref string) (Rect, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.scene == nil {
		return Rect{}, false
	}

	var bounds Rect
	found := false
	c.scene.Walk(func(node *Node) {
		if node.ID == ref {
			bounds = node.Bounds
			found = true
		}
	})

	return bounds, found
}

func (c *Controller) contextMenuTool() agent.Tool {
	tool := define("computer_context_menu",
		"Open a context menu for an element (AXShowMenu) or by right-clicking a point, then return the "+
			"menu items. Use computer_act with the returned ref to choose an item.",
		func(ctx context.Context, in contextMenuInput) (contextMenuOutput, error) {
			ctx, cancel := bounded(ctx, actTimeout)
			defer cancel()

			if in.Ref == "" {
				if in.X == nil || in.Y == nil {
					return contextMenuOutput{}, fmt.Errorf("computer: pass ref or both x and y for the context menu")
				}
			}

			if in.Ref != "" {
				if _, err := c.ActWithGoal(ctx, in.Ref, "showMenu", nil, in.Goal); err != nil {
					bounds, ok := c.nodeBounds(in.Ref)
					if !ok {
						return contextMenuOutput{}, err
					}

					fallbackErr := c.SynthesizeWithGoal(ctx, SyntheticEvent{
						Kind: "click", Button: "right",
						X: int(bounds.X + bounds.W/2), Y: int(bounds.Y + bounds.H/2),
					}, in.Goal)
					if fallbackErr != nil {
						return contextMenuOutput{}, fmt.Errorf("%v; right-click fallback: %w", err, fallbackErr)
					}
				}
			} else if err := c.SynthesizeWithGoal(ctx, SyntheticEvent{
				Kind: "click", Button: "right", X: *in.X, Y: *in.Y,
			}, in.Goal); err != nil {
				return contextMenuOutput{}, err
			}

			original := c.Target()
			var lastErr error
			for attempt := 0; attempt < 8; attempt++ {
				scene, err := c.observeTarget(ctx)
				if err == nil {
					items := contextMenuItems(scene)
					if len(items) > 0 {
						return contextMenuOutput{OK: true, Items: items}, nil
					}
				} else {
					lastErr = err
				}

				// Some apps render context menus in a separate AX window; only
				// consult the frontmost window when it still belongs to the
				// original target app. Check Frontmost first so a different app
				// is never adopted as the target.
				if attempt >= 1 && original != nil {
					if frontWindow, ferr := c.Frontmost(ctx); ferr == nil &&
						strings.EqualFold(frontWindow.App, original.App) {
						if front, oerr := c.Observe(ctx); oerr == nil {
							if items := contextMenuItems(front); len(items) > 0 {
								return contextMenuOutput{OK: true, Items: items}, nil
							}
						}
					}
				}

				select {
				case <-ctx.Done():
					return contextMenuOutput{Hint: ctx.Err().Error()}, nil
				case <-time.After(100 * time.Millisecond):
				}
			}

			hint := "no menu items were exposed by AX; use computer_screenshot/OCR and computer_click_at"
			if lastErr != nil {
				hint = lastErr.Error()
			}

			return contextMenuOutput{Hint: hint}, nil
		})
	tool.Permission = PermissionAction

	return tool
}

func contextMenuItems(scene *Scene) []contextMenuItem {
	var items []contextMenuItem
	scene.Walk(func(node *Node) {
		role := strings.ToLower(node.Role)
		if !strings.Contains(role, "menu") || strings.Contains(role, "menubar") {
			return
		}

		items = append(items, contextMenuItem{
			Ref: node.ID, Role: node.Role, Name: node.Name, Bounds: node.Bounds,
		})
	})

	return items
}

type sliderSolveInput struct {
	X              float64         `json:"x,omitempty" jsonschema:"Puzzle image x; auto-detected."`
	Y              float64         `json:"y,omitempty" jsonschema:"Puzzle image y; auto-detected."`
	W              float64         `json:"w,omitempty" jsonschema:"Puzzle image width; auto-detected."`
	H              float64         `json:"h,omitempty" jsonschema:"Puzzle image height; auto-detected."`
	Dialog         *iconRectInput  `json:"dialog,omitempty" jsonschema:"Captcha dialog rect; narrows auto-detection."`
	Track          *iconRectInput  `json:"track,omitempty" jsonschema:"Slider bar region (thumb + groove)."`
	Piece          *iconPointInput `json:"piece,omitempty" jsonschema:"Piece centre in global points (fallback)."`
	Gap            *iconPointInput `json:"gap,omitempty" jsonschema:"Gap centre in global points (fallback)."`
	Steps          int             `json:"steps,omitempty" jsonschema:"Drag steps; default 30."`
	DurationMillis int             `json:"durationMillis,omitempty" jsonschema:"Drag duration in ms; default 700."`
	Goal           string          `json:"goal,omitempty" jsonschema:"Optional goal label for the drag route."`
}

func (c *Controller) sliderSolveTool() agent.Tool {
	tool := define("computer_slider_solve",
		"Solve a slider puzzle. The puzzle image, track, piece, and gap are auto-detected; pass `piece` and `gap` "+
			"points (from a screenshot) when the outline/ghost piece is not detected. Computes the thumb drag with "+
			"the correct gain and performs a human-like drag.",
		func(ctx context.Context, in sliderSolveInput) (*SliderResult, error) {
			ctx, cancel := bounded(ctx, actTimeout)
			defer cancel()

			if (in.Piece == nil) != (in.Gap == nil) {
				return &SliderResult{
					Status: "invalid_arguments",
					Hint:   "pass both `piece` and `gap` global points, or neither",
				}, nil
			}

			var dialog *Rect
			if in.Dialog != nil {
				dialog = &Rect{X: in.Dialog.X, Y: in.Dialog.Y, W: in.Dialog.W, H: in.Dialog.H}
			}

			region := Rect{X: in.X, Y: in.Y, W: in.W, H: in.H}
			auto := false

			if region.W <= 0 || region.H <= 0 {
				detected, detectErr := c.detectCaptchaImage(ctx, dialog)
				if detectErr != nil {
					return sliderDetectionResult(detectErr, region, true), nil
				}

				region = detected
				auto = true
			}

			var track *Rect
			if in.Track != nil {
				track = &Rect{X: in.Track.X, Y: in.Track.Y, W: in.Track.W, H: in.Track.H}
			}

			var result *SliderResult
			var err error

			if in.Piece != nil && in.Gap != nil {
				result, err = c.SliderTargetPoints(ctx, region, track,
					Point{X: int(in.Piece.X), Y: int(in.Piece.Y)},
					Point{X: int(in.Gap.X), Y: int(in.Gap.Y)})
			} else if track != nil {
				result, err = c.SliderTargetTrack(ctx, region, *track)
			} else {
				result, err = c.SliderTarget(ctx, region)
			}
			if err != nil {
				return sliderDetectionResult(err, region, auto), nil
			}

			result.Auto = auto

			if result.Confidence < 0.3 {
				result.Status = "low_confidence"
				result.Hint = fmt.Sprintf("detection confidence is low (%.2f); pass the `track` rectangle, "+
					"tighten the image region to the puzzle photo, and retry; refresh if the puzzle changed",
					result.Confidence)

				return result, nil
			}

			steps := in.Steps
			if steps <= 0 {
				steps = 30
			}

			millis := in.DurationMillis
			if millis <= 0 {
				millis = 700
			}

			err = c.SynthesizeWithGoal(ctx, SyntheticEvent{
				Kind:   "drag",
				X:      result.From.X,
				Y:      result.From.Y,
				ToX:    result.To.X,
				ToY:    result.To.Y,
				Steps:  steps,
				Millis: millis,
				Human:  true,
			}, in.Goal)
			if err != nil {
				return nil, err
			}

			result.Dragged = true
			result.Status, result.Message = c.captchaStatus(ctx)
			result.Hint = sliderResultHint(result)

			return result, nil
		})
	tool.Permission = PermissionAction

	return tool
}

type iconRectInput struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

type iconPointInput struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type pickIconsInput struct {
	Icons   []iconRectInput `json:"icons,omitempty" jsonschema:"Title icon templates, in order; auto-detected."`
	Image   iconRectInput   `json:"image,omitempty" jsonschema:"Puzzle image region; auto-detected."`
	Dialog  *iconRectInput  `json:"dialog,omitempty" jsonschema:"Captcha dialog rect; narrows auto-detection."`
	Confirm *iconPointInput `json:"confirm,omitempty" jsonschema:"Confirm button point; auto-detected."`
}

func (c *Controller) pickIconsTool() agent.Tool {
	tool := define("computer_pick_icons",
		"Solve an ordered-icon captcha. The puzzle image, title icon templates, and confirm button are "+
			"auto-detected; pass `dialog` to narrow the search or `icons`+`image` to override detection.",
		func(ctx context.Context, in pickIconsInput) (*PickResult, error) {
			ctx, cancel := bounded(ctx, actTimeout)
			defer cancel()

			var confirm *Point
			if in.Confirm != nil {
				confirm = &Point{X: int(in.Confirm.X), Y: int(in.Confirm.Y)}
			}

			auto := len(in.Icons) == 0 || in.Image.W <= 0 || in.Image.H <= 0
			hadCaptcha := true
			if !auto {
				hadCaptcha = c.captchaVisible(ctx)
			}

			var (
				result *PickResult
				err    error
			)

			if auto {
				var dialog *Rect
				if in.Dialog != nil {
					dialog = &Rect{X: in.Dialog.X, Y: in.Dialog.Y, W: in.Dialog.W, H: in.Dialog.H}
				}

				result, err = c.PickIconsAuto(ctx, dialog, confirm)
				if err != nil {
					return nil, err
				}

				if result.Status == "detection_failed" {
					return result, nil
				}
			} else {
				templates := make([]Rect, 0, len(in.Icons))
				for _, item := range in.Icons {
					templates = append(templates, Rect(item))
				}

				imageRegion := Rect(in.Image)
				result, err = c.PickIcons(ctx, templates, imageRegion, confirm)
				if err != nil {
					return nil, err
				}
			}

			if !result.Clicked {
				result.Hint = strings.TrimSpace(result.Hint + "; " + pickResultHint(result))

				return result, nil
			}

			if !result.Confirmed {
				result.Hint = pickResultHint(result)

				return result, nil
			}

			if !hadCaptcha {
				result.Status = CaptchaDispatched
				result.Hint = pickResultHint(result)

				return result, nil
			}

			result.Status, result.Message = c.captchaStatus(ctx)
			result.Hint = pickResultHint(result)

			return result, nil
		})
	tool.Permission = PermissionAction

	return tool
}

func sliderDetectionResult(err error, region Rect, auto bool) *SliderResult {
	var detection *DetectionError
	if errors.As(err, &detection) {
		return &SliderResult{
			Status:  "detection_failed",
			Message: detection.Error(),
			Hint:    detection.Hint,
			Region:  region,
			Auto:    auto,
		}
	}

	return &SliderResult{Status: "detection_failed", Message: err.Error(), Region: region, Auto: auto}
}

type scrollAtInput struct {
	X      int    `json:"x" jsonschema:"Global screen x in points to scroll over."`
	Y      int    `json:"y" jsonschema:"Global screen y in points to scroll over."`
	Delta  int    `json:"delta" jsonschema:"Vertical scroll lines; positive scrolls down, negative up."`
	DeltaX int    `json:"deltaX,omitempty" jsonschema:"Horizontal scroll lines; positive scrolls right, negative left."`
	Goal   string `json:"goal,omitempty" jsonschema:"Optional goal label; actions with the same goal form a route."`
}

func (c *Controller) scrollAtTool() agent.Tool {
	tool := define("computer_scroll_at",
		"Scroll at a global screen point. The target is activated automatically when it lost focus. "+
			"After scrolling it reports changed/changeRatio: changed=false means the screen did not move, "+
			"so the scroll had no visible effect.",
		func(ctx context.Context, in scrollAtInput) (syntheticOutput, error) {
			ctx, cancel := bounded(ctx, actTimeout)
			defer cancel()

			previous := c.lastScreenshot()
			before := c.Target()
			err := c.SynthesizeWithGoal(ctx,
				SyntheticEvent{Kind: "scroll", X: in.X, Y: in.Y, Delta: in.Delta, DeltaX: in.DeltaX}, in.Goal)

			output := syntheticOutput{OK: err == nil}
			if err == nil {
				output.WindowChanged, output.ActiveTitle, output.Changed, output.ChangeRatio = c.adoptAfterVisualChange(ctx, before, previous)
			}

			return output, err
		})
	tool.Permission = PermissionAction

	return tool
}

type keyInput struct {
	Combo string `json:"combo" jsonschema:"Key combo with modifiers, for example cmd+f, cmd+v or enter."`
	Goal  string `json:"goal,omitempty" jsonschema:"Optional goal label; actions with the same goal form a route."`
}

func (c *Controller) keyTool() agent.Tool {
	tool := define("computer_key",
		"Send a key combo to the target app (for example cmd+f or cmd+v). The target is activated automatically "+
			"when it lost focus. After sending it reports changed/changeRatio: changed=false means the screen did "+
			"not change, so the key had no visible effect.",
		func(ctx context.Context, in keyInput) (syntheticOutput, error) {
			ctx, cancel := bounded(ctx, actTimeout)
			defer cancel()

			previous := c.lastScreenshot()
			before := c.Target()
			err := c.SynthesizeWithGoal(ctx, SyntheticEvent{Kind: "key", Combo: in.Combo}, in.Goal)

			output := syntheticOutput{OK: err == nil}
			if err == nil {
				output.WindowChanged, output.ActiveTitle, output.Changed, output.ChangeRatio = c.adoptAfterVisualChange(ctx, before, previous)
			}

			return output, err
		})
	tool.Permission = PermissionAction

	return tool
}

type typeInput struct {
	Text string `json:"text" jsonschema:"Text to paste into the focused field."`
	Goal string `json:"goal,omitempty" jsonschema:"Optional goal label; actions with the same goal form a route."`
}

func (c *Controller) typeTool() agent.Tool {
	tool := define("computer_type",
		"Paste text into the focused field (clipboard + cmd+v). The target is activated automatically when it "+
			"lost focus. After pasting it reports changed/changeRatio: changed=false means the screen did not "+
			"change, so the text did not land.",
		func(ctx context.Context, in typeInput) (syntheticOutput, error) {
			ctx, cancel := bounded(ctx, actTimeout)
			defer cancel()

			previous := c.lastScreenshot()
			before := c.Target()
			err := c.SynthesizeWithGoal(ctx, SyntheticEvent{Kind: "paste", Text: in.Text}, in.Goal)

			output := syntheticOutput{OK: err == nil}
			if err == nil {
				output.WindowChanged, output.ActiveTitle, output.Changed, output.ChangeRatio = c.adoptAfterVisualChange(ctx, before, previous)
			}

			return output, err
		})
	tool.Permission = PermissionAction

	return tool
}

type profileInput struct {
	App string `json:"app,omitempty" jsonschema:"App name; empty uses the last observed target."`
}

func (c *Controller) profileTool() agent.Tool {
	return readTool(define("computer_profile",
		"Return the curated profile for an app: notes, shortcuts and named regions.",
		func(_ context.Context, in profileInput) (*Profile, error) {
			profile := c.Profile(in.App)
			if profile == nil {
				return nil, fmt.Errorf("%w: %s", ErrNoProfile, in.App)
			}

			return profile, nil
		}))
}

type waitInput struct {
	Query          string  `json:"query" jsonschema:"Text that must appear in the next observed scene."`
	TimeoutSeconds float64 `json:"timeoutSeconds,omitempty" jsonschema:"Maximum wait; defaults to 10 seconds."`
}

type waitOutput struct {
	OK    bool  `json:"ok"`
	Match *Node `json:"match,omitempty"`
}

func (c *Controller) waitTool() agent.Tool {
	return readTool(define("computer_wait_for",
		"Wait until an element matching query appears, polling the window.",
		func(ctx context.Context, in waitInput) (waitOutput, error) {
			timeout := time.Duration(in.TimeoutSeconds * float64(time.Second))
			if timeout <= 0 {
				timeout = 10 * time.Second
			}

			ctx, cancel := bounded(ctx, timeout+5*time.Second)
			defer cancel()

			match, err := c.WaitFor(ctx, in.Query, timeout)

			return waitOutput{OK: err == nil, Match: match}, err
		}))
}

type routesInput struct {
	App   string `json:"app,omitempty" jsonschema:"App name to list routes for; empty lists all."`
	Limit int    `json:"limit,omitempty" jsonschema:"Maximum routes; defaults to 20."`
}

func (c *Controller) routesTool() agent.Tool {
	return readTool(define("computer_routes",
		"List routes newest first: goal, number of steps, staleness and when they were last verified.",
		func(_ context.Context, in routesInput) ([]RouteSummary, error) {
			return c.RouteSummaries(in.App, in.Limit), nil
		}))
}

type runRouteInput struct {
	App  string `json:"app,omitempty" jsonschema:"App name to run the route in."`
	Goal string `json:"goal" jsonschema:"Goal label of the route to replay."`
}

type runRouteOutput struct {
	OK    bool   `json:"ok"`
	App   string `json:"app"`
	Goal  string `json:"goal"`
	Steps int    `json:"steps"`
}

func (c *Controller) runRouteTool() agent.Tool {
	tool := define("computer_run_route",
		"Activate the app and replay the most recently verified route for a goal, resolving durable locators step by step.",
		func(ctx context.Context, in runRouteInput) (runRouteOutput, error) {
			ctx, cancel := bounded(ctx, 5*time.Minute)
			defer cancel()

			route, err := c.RouteByGoal(in.App, in.Goal)
			if err != nil {
				return runRouteOutput{}, err
			}

			if err := c.RunRoute(ctx, *route); err != nil {
				return runRouteOutput{}, err
			}

			return runRouteOutput{OK: true, App: route.App, Goal: route.Goal, Steps: len(route.Steps)}, nil
		})
	tool.Permission = PermissionAction

	return tool
}

type repairInput struct {
	App string `json:"app,omitempty" jsonschema:"App name whose routes to revalidate."`
}

type repairOutput struct {
	Repaired int `json:"repaired"`
	Stale    int `json:"stale"`
}

func (c *Controller) repairTool() agent.Tool {
	tool := define("computer_repair",
		"Revalidate element-based routes against the current window: refresh the ones whose first step resolves, "+
			"mark the rest stale. Routes starting with a synthetic step are not revalidated.",
		func(ctx context.Context, in repairInput) (repairOutput, error) {
			ctx, cancel := bounded(ctx, actTimeout)
			defer cancel()

			if in.App != "" {
				if _, err := c.ObserveApp(ctx, in.App); err != nil {
					return repairOutput{}, err
				}
			}

			repaired, stale, err := c.Repair(ctx)

			return repairOutput{Repaired: repaired, Stale: stale}, err
		})
	tool.Permission = PermissionAction

	return tool
}

type screenshotInput struct {
	Display bool              `json:"display,omitempty" jsonschema:"Show this screenshot to the user; use it for QR codes or other visuals the user must see."`
	Region  *screenshotRegion `json:"region,omitempty" jsonschema:"Optional zoom: crop this region (x/y/w/h in the last screenshot view pixels) for a readable close-up."`
}

func (c *Controller) screenshotTool() agent.Tool {
	return readTool(define("computer_screenshot",
		"Return a SCREENSHOT IMAGE of the target window (downscaled JPEG with a labeled pixel grid) so you can "+
			"LOOK AT it. Use it only for layout, icons, or controls with no readable text, and for visual "+
			"verification; for text content use computer_read (returns text, no image). Read a control's pixel off "+
			"the grid and pass imageX/imageY to computer_click_at. If small labels are unclear, pass region to zoom; "+
			"if the result says the image was omitted, read the returned path.",
		func(ctx context.Context, in screenshotInput) (ScreenshotResult, error) {
			ctx, cancel := bounded(ctx, screenshotTimeout)
			defer cancel()

			var (
				result ScreenshotResult
				err    error
			)
			if in.Region != nil {
				result, err = c.ScreenshotRegion(ctx, *in.Region)
			} else {
				result, err = c.Screenshot(ctx)
			}
			result.UserVisible = in.Display

			return result, err
		}))
}

type zoomInput struct {
	X float64 `json:"x" jsonschema:"Global screen x of the rectangle."`
	Y float64 `json:"y" jsonschema:"Global screen y of the rectangle."`
	W float64 `json:"w" jsonschema:"Rectangle width in points."`
	H float64 `json:"h" jsonschema:"Rectangle height in points."`
}

func (c *Controller) zoomTool() agent.Tool {
	return readTool(define("computer_zoom",
		"Return a cropped IMAGE of a global screen rectangle (for example a computer_find_text rect) at readable "+
			"resolution, for small or stylized text and icons. The crop becomes the new imageX/imageY reference.",
		func(ctx context.Context, in zoomInput) (ScreenshotResult, error) {
			ctx, cancel := bounded(ctx, screenshotTimeout)
			defer cancel()

			return c.ScreenshotRect(ctx, Rect{X: in.X, Y: in.Y, W: in.W, H: in.H})
		}))
}

type readScreenInput struct {
	Instruction string `json:"instruction,omitempty" jsonschema:"Optional focus, for example 'read the article body' or 'summarize the visible options'."`
}

type readScreenOutput struct {
	Text   string `json:"text"`
	App    string `json:"app,omitempty"`
	Title  string `json:"title,omitempty"`
	Source string `json:"source,omitempty"`
}

func (c *Controller) readTool() agent.Tool {
	return readTool(define("computer_read",
		"Return the VISIBLE TEXT of the target window (text only; no image is sent to you). It captures the window "+
			"internally, runs fast OCR first and falls back to the vision reader. This is the default way to READ "+
			"content: articles, lists, forms, dialogs. It reads only the current viewport: scroll, then call it "+
			"again for more; if the page has a URL, webfetch it for the whole text. Do not call computer_screenshot "+
			"just to read text.",
		func(ctx context.Context, in readScreenInput) (readScreenOutput, error) {
			ctx, cancel := bounded(ctx, readTimeout)
			defer cancel()

			text, app, title, source, err := c.ReadTarget(ctx, in.Instruction)

			return readScreenOutput{Text: text, App: app, Title: title, Source: source}, err
		}))
}

type screensInput struct {
	App     string `json:"app,omitempty" jsonschema:"App name; empty lists every app."`
	Current bool   `json:"current,omitempty" jsonschema:"Also recognize the current screen among the known screens."`
}

type screensOutput struct {
	Screens []Screen `json:"screens"`
	Current *Screen  `json:"current,omitempty"`
}

func (c *Controller) screensTool() agent.Tool {
	return readTool(define("computer_screens",
		"List learned screens for an app from the screen map (read-only; empty until a screen-map "+
			"directory is configured). Pass current=true to also recognize the current screen; an "+
			"unknown screen is reported with no current match.",
		func(ctx context.Context, in screensInput) (screensOutput, error) {
			out := screensOutput{Screens: c.Screens(in.App)}

			if in.Current {
				screen, ok, err := c.CurrentScreen(ctx)
				if err != nil {
					return screensOutput{}, err
				}

				if ok {
					out.Current = &screen
				}
			}

			return out, nil
		}))
}

type evidenceOutput struct {
	Text    string         `json:"text"`
	Sources map[string]int `json:"sources,omitempty"`
	Count   int            `json:"count"`
}

func (c *Controller) evidenceTool() agent.Tool {
	return readTool(define("computer_evidence",
		"Return the bounded evidence ledger: deduplicated, secret-redacted observations with their "+
			"sources. Use it to ground a final answer in what was actually observed.",
		func(ctx context.Context, _ struct{}) (evidenceOutput, error) {
			items := c.ledger.Items()

			return evidenceOutput{
				Text:    c.ledger.Text(),
				Sources: c.ledger.Sources(),
				Count:   len(items),
			}, nil
		}))
}
