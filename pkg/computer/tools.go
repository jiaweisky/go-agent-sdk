package computer

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"time"

	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
)

const (
	observeTimeout    = 15 * time.Second
	actTimeout        = 30 * time.Second
	screenshotTimeout = 15 * time.Second
)

// PermissionAction is the permission action the act tool requires, so a host
// can ask before the agent drives the UI.
const PermissionAction = "computer_act"

// Tools returns the agent-facing computer tools bound to c.
func (c *Controller) Tools() []agent.Tool {
	return []agent.Tool{
		c.observeTool(),
		c.findTool(),
		c.activateTool(),
		c.actTool(),
		c.waitTool(),
		c.screenshotTool(),
	}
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
	App string `json:"app,omitempty" jsonschema:"App name to observe even when it is in the background; empty observes the frontmost window."`
}

func (c *Controller) observeTool() agent.Tool {
	return define("computer_observe",
		"Observe a window and return its accessibility tree: app, window, input mode and nodes. "+
			"Pass app to inspect a background app without stealing focus.",
		func(ctx context.Context, in observeInput) (*Scene, error) {
			ctx, cancel := bounded(ctx, observeTimeout)
			defer cancel()

			return c.ObserveApp(ctx, in.App)
		})
}

type activateInput struct {
	App string `json:"app,omitempty" jsonschema:"App name to bring to the front; empty activates the last observed target."`
}

type activateOutput struct {
	OK  bool   `json:"ok"`
	App string `json:"app"`
	PID int    `json:"pid"`
}

func (c *Controller) activateTool() agent.Tool {
	return define("computer_activate",
		"Bring an app to the front. computer_act refuses when the target app is not frontmost, so call this first "+
			"after the user or another app steals focus.",
		func(ctx context.Context, in activateInput) (activateOutput, error) {
			ctx, cancel := bounded(ctx, observeTimeout)
			defer cancel()

			window, err := c.Activate(ctx, in.App)
			if err != nil {
				return activateOutput{}, err
			}

			return activateOutput{OK: true, App: window.App, PID: window.PID}, nil
		})
}

type findInput struct {
	Query string `json:"query" jsonschema:"Case-insensitive text matched against an element's name, value or role."`
}

type findOutput struct {
	Matches []Node `json:"matches"`
}

func (c *Controller) findTool() agent.Tool {
	return define("computer_find",
		"Find elements in the last observed window by name, value or role; returns refs usable with computer_act.",
		func(ctx context.Context, in findInput) (findOutput, error) {
			ctx, cancel := bounded(ctx, observeTimeout)
			defer cancel()

			matches, err := c.Find(ctx, in.Query)

			return findOutput{Matches: matches}, err
		})
}

type actInput struct {
	Ref    string `json:"ref" jsonschema:"Element ref from computer_observe or computer_find."`
	Action string `json:"action" jsonschema:"One of press, focus, setValue or scroll."`
	Value  string `json:"value,omitempty" jsonschema:"Text for setValue."`
	Delta  int    `json:"delta,omitempty" jsonschema:"Scroll amount: positive scrolls down, negative up."`
}

func (c *Controller) actTool() agent.Tool {
	tool := define("computer_act",
		"Perform an action on an element, then re-observe and return the scene diff. "+
			"The target app must still be frontmost; call computer_activate first if focus moved.",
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

			return c.Act(ctx, in.Ref, in.Action, args)
		})
	tool.Permission = PermissionAction

	return tool
}

func validateAction(action string) error {
	switch action {
	case "press", "focus", "setValue", "scroll":
		return nil
	default:
		return fmt.Errorf("computer: unknown action %q", action)
	}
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
	return define("computer_wait_for",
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
		})
}

type screenshotInput struct{}

func (c *Controller) screenshotTool() agent.Tool {
	return define("computer_screenshot",
		"Capture the target window to a managed PNG and return its path.",
		func(ctx context.Context, _ screenshotInput) (ScreenshotResult, error) {
			ctx, cancel := bounded(ctx, screenshotTimeout)
			defer cancel()

			return c.Screenshot(ctx)
		})
}
