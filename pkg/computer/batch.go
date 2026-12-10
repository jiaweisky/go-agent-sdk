package computer

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
)

const (
	doStepsMin           = 1
	doStepsMax           = 20
	doStepsDefaultWaitMS = 8000
	doStepsMaxWaitMS     = 20000
	// doStepsBudget bounds one batch; 20 steps can otherwise wait for minutes.
	doStepsBudget = 5 * time.Minute
)

// stepExpect is an optional post-step condition.
type stepExpect struct {
	Type       string `json:"type" jsonschema:"text_present, text_gone, app, element_present or element_gone."`
	Text       string `json:"text,omitempty" jsonschema:"Text for text_present/text_gone."`
	App        string `json:"app,omitempty" jsonschema:"App name for app."`
	Identifier string `json:"identifier,omitempty" jsonschema:"Element identifier for element_present/element_gone."`
	Role       string `json:"role,omitempty" jsonschema:"Element role for element_present/element_gone."`
	Name       string `json:"name,omitempty" jsonschema:"Element name for element_present/element_gone."`
}

func (e *stepExpect) locator() Locator {
	return Locator{Identifier: e.Identifier, Role: e.Role, Name: e.Name}
}

func (e *stepExpect) met(scene *Scene) bool {
	if scene == nil {
		return false
	}

	switch strings.ToLower(strings.TrimSpace(e.Type)) {
	case "text_present":
		return len(scene.Find(e.Text)) > 0
	case "text_gone":
		return len(scene.Find(e.Text)) == 0
	case "app":
		return strings.EqualFold(scene.App, e.App)
	case "element_present":
		return len(e.locator().ResolveAll(scene)) > 0
	case "element_gone":
		return len(e.locator().ResolveAll(scene)) == 0
	default:
		return false
	}
}

// doStep is one batch step: a computer_act action, a synthetic input action
// (click_at/key/type/drag_at/scroll_at), or a wait (for an expectation, or millis
// for a fixed delay).
type doStep struct {
	Target        *Locator       `json:"target,omitempty" jsonschema:"Durable element selector; preferred over ref."`
	Ref           string         `json:"ref,omitempty" jsonschema:"Snapshot-scoped ref; only valid for the current observation."`
	Action        string         `json:"action" jsonschema:"press, focus, setValue, scroll, showMenu, wait, click_at, key, type, drag_at or scroll_at."`
	Args          map[string]any `json:"args,omitempty" jsonschema:"Action arguments, including value for setValue."`
	Value         string         `json:"value,omitempty" jsonschema:"Shorthand for args.value on a setValue step."`
	Expect        *stepExpect    `json:"expect,omitempty" jsonschema:"Optional condition after the step."`
	TimeoutMillis int            `json:"timeoutMillis,omitempty" jsonschema:"Wait budget for the expectation; default 8000, max 20000."`

	// Synthetic-action fields (click_at, scroll_at, drag_at, key, type).
	X      *int   `json:"x,omitempty" jsonschema:"click_at/scroll_at/drag_at global x; or use imageX."`
	Y      *int   `json:"y,omitempty" jsonschema:"click_at/scroll_at/drag_at global y; or use imageY."`
	ImageX *int   `json:"imageX,omitempty" jsonschema:"x in the last computer_screenshot image; mapped via view.scale."`
	ImageY *int   `json:"imageY,omitempty" jsonschema:"y in the last computer_screenshot image; mapped via view.scale."`
	Button string `json:"button,omitempty" jsonschema:"click_at button: left (default), right or middle."`
	Combo  string `json:"combo,omitempty" jsonschema:"Key combo for key, for example ctrl+l or enter."`
	Text   string `json:"text,omitempty" jsonschema:"Text for type."`
	ToX    *int   `json:"toX,omitempty" jsonschema:"drag_at end global x."`
	ToY    *int   `json:"toY,omitempty" jsonschema:"drag_at end global y."`
	Steps  int    `json:"steps,omitempty" jsonschema:"drag_at interpolation steps."`
	Millis int    `json:"millis,omitempty" jsonschema:"drag_at duration, or a fixed-delay wait, in milliseconds."`
	Human  bool   `json:"human,omitempty" jsonschema:"drag_at eased, jittered trajectory."`
	Delta  int    `json:"delta,omitempty" jsonschema:"scroll_at vertical lines, positive down."`
	DeltaX int    `json:"deltaX,omitempty" jsonschema:"scroll_at horizontal lines, positive right."`
}

type doStepsInput struct {
	Goal  string   `json:"goal,omitempty" jsonschema:"Optional goal; steps share it so verified actions form a route."`
	Steps []doStep `json:"steps" jsonschema:"1-20 steps, each on one app/window surface."`
}

type doStepResult struct {
	Index         int          `json:"index"`
	Action        string       `json:"action"`
	Effect        ActionEffect `json:"effect,omitempty"`
	Verified      bool         `json:"verified"`
	ExpectMet     *bool        `json:"expectMet,omitempty"`
	WindowChanged bool         `json:"windowChanged,omitempty"`
	ActiveTitle   string       `json:"activeTitle,omitempty"`
	Error         string       `json:"error,omitempty"`
}

type sceneSummary struct {
	App         string `json:"app"`
	Window      string `json:"window,omitempty"`
	InputMode   string `json:"inputMode,omitempty"`
	Nodes       int    `json:"nodes"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

type doStepsResult struct {
	OK        bool           `json:"ok"`
	Goal      string         `json:"goal,omitempty"`
	Completed int            `json:"completed"`
	StoppedAt int            `json:"stoppedAt"` // -1 when all steps completed
	Reason    string         `json:"reason,omitempty"`
	Steps     []doStepResult `json:"steps"`
	Scene     *sceneSummary  `json:"scene,omitempty"`
}

func validateDoSteps(in doStepsInput) error {
	if len(in.Steps) < doStepsMin || len(in.Steps) > doStepsMax {
		return fmt.Errorf("computer: do_steps needs %d-%d steps, got %d", doStepsMin, doStepsMax, len(in.Steps))
	}

	for i, step := range in.Steps {
		switch strings.ToLower(strings.TrimSpace(step.Action)) {
		case "wait":
			if step.Expect == nil && step.Millis <= 0 && step.TimeoutMillis <= 0 {
				return fmt.Errorf("computer: step %d wait needs expect, or millis for a fixed delay", i)
			}
		case "press", "focus", "setvalue", "scroll", "showmenu":
			if step.Target == nil && step.Ref == "" {
				return fmt.Errorf("computer: step %d needs target or ref", i)
			}
		case "click_at":
			if !hasStepPoint(step) {
				return fmt.Errorf("computer: step %d click_at needs x/y or imageX/imageY", i)
			}
		case "scroll_at":
			if !hasStepPoint(step) {
				return fmt.Errorf("computer: step %d scroll_at needs x/y or imageX/imageY", i)
			}
		case "drag_at":
			if !hasStepPoint(step) || step.ToX == nil || step.ToY == nil {
				return fmt.Errorf("computer: step %d drag_at needs x/y (or imageX/imageY) and toX/toY", i)
			}
		case "key":
			if strings.TrimSpace(step.Combo) == "" {
				return fmt.Errorf("computer: step %d key needs combo", i)
			}
		case "type":
			if step.Text == "" {
				return fmt.Errorf("computer: step %d type needs text", i)
			}
		default:
			return fmt.Errorf("computer: step %d unknown action %q", i, step.Action)
		}
	}

	return nil
}

// hasStepPoint reports whether a step carries a global point or an image point.
func hasStepPoint(step doStep) bool {
	if step.X != nil && step.Y != nil {
		return true
	}

	return step.ImageX != nil && step.ImageY != nil
}

func isSyntheticStep(action string) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "click_at", "scroll_at", "drag_at", "key", "type":
		return true
	default:
		return false
	}
}

// canonicalElementAction maps case-insensitive element actions to their
// backend form (setValue/showMenu are camelCase).
func canonicalElementAction(action string) string {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "setvalue":
		return "setValue"
	case "showmenu":
		return "showMenu"
	default:
		return strings.TrimSpace(action)
	}
}

// stepArgs merges the setValue shorthand into the args map.
func stepArgs(step doStep) map[string]any {
	if len(step.Args) == 0 && step.Value == "" {
		return nil
	}

	args := make(map[string]any, len(step.Args)+1)
	for key, value := range step.Args {
		args[key] = value
	}
	if _, ok := args["value"]; !ok && step.Value != "" {
		args["value"] = step.Value
	}

	return args
}

func stepTimeout(step doStep) time.Duration {
	ms := step.TimeoutMillis
	if ms <= 0 {
		ms = doStepsDefaultWaitMS
	}
	if ms > doStepsMaxWaitMS {
		ms = doStepsMaxWaitMS
	}

	return time.Duration(ms) * time.Millisecond
}

func (c *Controller) doStepsTool() agent.Tool {
	tool := define("computer_do_steps",
		"Run a bounded batch of steps in one call, so a known sequence does not need a model turn per action. "+
			"Steps may be element actions (press/focus/setValue/scroll/showMenu on a durable target or ref), "+
			"synthetic input (click_at/key/type/drag_at/scroll_at), or a wait (expect, or millis for a fixed delay). "+
			"Synthetic steps take x/y or imageX/imageY (from the last screenshot), combo (key), text (type), toX/toY "+
			"(drag_at) and delta (scroll_at). Element steps report their effect; the batch stops at the first "+
			"no_effect, place change (unless expect=app), failed step or failed expectation. Prefer this over "+
			"one tool call per action. After a synthetic step, use target (not ref) for later element steps.",
		func(ctx context.Context, in doStepsInput) (doStepsResult, error) {
			ctx, cancel := bounded(ctx, doStepsBudget)
			defer cancel()

			return c.runDoSteps(ctx, in)
		})
	tool.Permission = PermissionAction

	return tool
}

func (c *Controller) runDoSteps(ctx context.Context, in doStepsInput) (doStepsResult, error) {
	if err := validateDoSteps(in); err != nil {
		return doStepsResult{}, err
	}

	result := doStepsResult{Goal: in.Goal, StoppedAt: -1, Steps: make([]doStepResult, 0, len(in.Steps))}
	goal := strings.TrimSpace(in.Goal)

	for i, step := range in.Steps {
		if err := ctx.Err(); err != nil {
			result.StoppedAt = i
			result.Reason = "canceled"

			return c.finishDoSteps(ctx, result), err
		}

		action := strings.TrimSpace(step.Action)
		actionKey := strings.ToLower(action)

		if actionKey == "wait" {
			if step.Expect == nil {
				delay := step.Millis
				if delay <= 0 {
					delay = step.TimeoutMillis
				}
				if delay <= 0 {
					delay = 500
				}
				if delay > doStepsMaxWaitMS {
					delay = doStepsMaxWaitMS
				}

				entry := doStepResult{Index: i, Action: action}

				select {
				case <-ctx.Done():
					result.Steps = append(result.Steps, entry)
					result.StoppedAt = i
					result.Reason = "canceled"

					return c.finishDoSteps(ctx, result), ctx.Err()
				case <-time.After(time.Duration(delay) * time.Millisecond):
				}

				result.Steps = append(result.Steps, entry)
				result.Completed++

				continue
			}

			met, err := c.waitForExpect(ctx, step.Expect, stepTimeout(step))
			entry := doStepResult{Index: i, Action: action, ExpectMet: &met}
			if err != nil {
				entry.Error = err.Error()
			}

			result.Steps = append(result.Steps, entry)

			if err != nil {
				result.StoppedAt = i
				result.Reason = "error"

				return c.finishDoSteps(ctx, result), nil
			}
			if !met {
				result.StoppedAt = i
				result.Reason = "expectation_mismatch"

				return c.finishDoSteps(ctx, result), nil
			}

			result.Completed++

			continue
		}

		if isSyntheticStep(action) {
			entry := doStepResult{Index: i, Action: action}
			before := c.Target()
			event, err := c.stepSyntheticEvent(step)
			if err == nil {
				err = c.SynthesizeWithGoal(ctx, event, goal)
			}
			if err != nil {
				entry.Error = err.Error()
				result.Steps = append(result.Steps, entry)
				result.StoppedAt = i
				result.Reason = "action_failed"

				return c.finishDoSteps(ctx, result), nil
			}

			entry.WindowChanged = c.AdoptActiveWindow(ctx, before)
			if target := c.Target(); target != nil {
				entry.ActiveTitle = target.Title
			}

			if step.Expect != nil {
				met, waitErr := c.waitForExpect(ctx, step.Expect, stepTimeout(step))
				entry.ExpectMet = &met
				if waitErr != nil {
					entry.Error = waitErr.Error()
				}

				result.Steps = append(result.Steps, entry)

				if waitErr != nil {
					result.StoppedAt = i
					result.Reason = "error"

					return c.finishDoSteps(ctx, result), nil
				}
				if !met {
					result.StoppedAt = i
					result.Reason = "expectation_mismatch"

					return c.finishDoSteps(ctx, result), nil
				}
			} else {
				result.Steps = append(result.Steps, entry)
			}

			result.Completed++

			continue
		}

		ref, err := c.resolveStepRef(ctx, step)
		if err != nil {
			result.Steps = append(result.Steps, doStepResult{Index: i, Action: action, Error: err.Error()})
			result.StoppedAt = i
			result.Reason = "resolve_failed"

			return c.finishDoSteps(ctx, result), nil
		}

		acted, err := c.ActWithGoal(ctx, ref, canonicalElementAction(action), stepArgs(step), goal)

		entry := doStepResult{Index: i, Action: canonicalElementAction(action)}
		if err != nil {
			entry.Error = err.Error()
			result.Steps = append(result.Steps, entry)
			result.StoppedAt = i
			result.Reason = "action_failed"

			return c.finishDoSteps(ctx, result), nil
		}

		entry.Effect = acted.Effect
		entry.Verified = acted.Verified
		entry.WindowChanged = acted.WindowChanged
		entry.ActiveTitle = acted.ActiveTitle

		if !acted.Verified {
			result.Steps = append(result.Steps, entry)
			result.StoppedAt = i
			result.Reason = "verify_failed"

			return c.finishDoSteps(ctx, result), nil
		}

		// A new window opened by an element action is real progress, but the
		// remaining steps were aimed at the previous window; stop so the caller can
		// observe the new one instead of applying them blindly.
		if acted.WindowChanged {
			result.Steps = append(result.Steps, entry)
			result.StoppedAt = i
			result.Reason = "window_changed"

			return c.finishDoSteps(ctx, result), nil
		}

		// A focus step often changes only focus state (not in the tree
		// fingerprint), so it is allowed to report no_effect and continue.
		if acted.Effect == EffectNoEffect && actionKey != "focus" {
			result.Steps = append(result.Steps, entry)
			result.StoppedAt = i
			result.Reason = "no_effect"

			return c.finishDoSteps(ctx, result), nil
		}

		if acted.Effect == EffectPlaceChanged && (step.Expect == nil || strings.ToLower(step.Expect.Type) != "app") {
			result.Steps = append(result.Steps, entry)
			result.StoppedAt = i
			result.Reason = "place_changed"

			return c.finishDoSteps(ctx, result), nil
		}

		if step.Expect != nil {
			met, waitErr := c.waitForExpect(ctx, step.Expect, stepTimeout(step))
			entry.ExpectMet = &met

			if waitErr != nil {
				entry.Error = waitErr.Error()
			}

			result.Steps = append(result.Steps, entry)

			if waitErr != nil {
				result.StoppedAt = i
				result.Reason = "error"

				return c.finishDoSteps(ctx, result), nil
			}
			if !met {
				result.StoppedAt = i
				result.Reason = "expectation_mismatch"

				return c.finishDoSteps(ctx, result), nil
			}
		} else {
			result.Steps = append(result.Steps, entry)
		}

		result.Completed++
	}

	return c.finishDoSteps(ctx, result), nil
}

// resolveStepRef resolves a step's durable target against a fresh scene, or
// returns the caller-supplied ref (valid for the current observation).
func (c *Controller) resolveStepRef(ctx context.Context, step doStep) (string, error) {
	if step.Target == nil {
		if step.Ref == "" {
			return "", errors.New("computer: step needs target or ref")
		}

		return step.Ref, nil
	}

	scene, err := c.Refresh(ctx)
	if err != nil {
		return "", err
	}

	matches := step.Target.ResolveAll(scene)
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("%w: %+v", ErrElementNotFound, *step.Target)
	case 1:
		return matches[0].ID, nil
	default:
		return "", fmt.Errorf("%w: %+v matched %d elements", ErrAmbiguousTarget, *step.Target, len(matches))
	}
}

// stepSyntheticEvent builds the low-level event for a synthetic batch step.
func (c *Controller) stepSyntheticEvent(step doStep) (SyntheticEvent, error) {
	action := strings.ToLower(strings.TrimSpace(step.Action))
	event := SyntheticEvent{}

	switch action {
	case "click_at":
		x, y, err := c.stepPoint(step)
		if err != nil {
			return event, err
		}

		event = SyntheticEvent{Kind: "click", Button: step.Button, X: x, Y: y}
	case "scroll_at":
		x, y, err := c.stepPoint(step)
		if err != nil {
			return event, err
		}

		event = SyntheticEvent{Kind: "scroll", X: x, Y: y, Delta: step.Delta, DeltaX: step.DeltaX}
	case "drag_at":
		x, y, err := c.stepPoint(step)
		if err != nil {
			return event, err
		}

		event = SyntheticEvent{
			Kind: "drag", X: x, Y: y, ToX: *step.ToX, ToY: *step.ToY,
			Steps: step.Steps, Millis: step.Millis, Human: step.Human,
		}
	case "key":
		event = SyntheticEvent{Kind: "key", Combo: strings.TrimSpace(step.Combo)}
	case "type":
		event = SyntheticEvent{Kind: "paste", Text: step.Text}
	default:
		return event, fmt.Errorf("computer: step action %q is not synthetic", step.Action)
	}

	return event, nil
}

// stepPoint resolves a step's global point from x/y or imageX/imageY.
func (c *Controller) stepPoint(step doStep) (int, int, error) {
	if step.ImageX != nil || step.ImageY != nil {
		if step.ImageX == nil || step.ImageY == nil {
			return 0, 0, errors.New("computer: step needs both imageX and imageY")
		}

		shot := c.lastScreenshot()
		if shot == nil {
			return 0, 0, errors.New("computer: call computer_screenshot before using image coordinates")
		}

		return mapScreenshotPoint(*shot, *step.ImageX, *step.ImageY)
	}

	if step.X != nil && step.Y != nil {
		return *step.X, *step.Y, nil
	}

	return 0, 0, errors.New("computer: step needs x/y or imageX/imageY")
}

func (c *Controller) waitForExpect(ctx context.Context, expect *stepExpect, timeout time.Duration) (bool, error) {
	if expect == nil {
		return true, nil
	}

	poll := c.poll
	if poll <= 0 {
		poll = 100 * time.Millisecond
	}

	deadline := time.Now().Add(timeout)

	for {
		scene, err := c.Refresh(ctx)
		if err != nil {
			return false, err
		}

		if expect.met(scene) {
			return true, nil
		}

		if !time.Now().Before(deadline) {
			return false, nil
		}

		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(poll):
		}
	}
}

func (c *Controller) finishDoSteps(ctx context.Context, result doStepsResult) doStepsResult {
	result.OK = result.StoppedAt < 0

	if scene, err := c.Refresh(ctx); err == nil && scene != nil {
		result.Scene = &sceneSummary{
			App:         scene.App,
			Window:      scene.Window,
			InputMode:   scene.InputMode,
			Nodes:       scene.Count(),
			Fingerprint: scene.Fingerprint,
		}
	}

	return result
}
