package computer

import (
	"strings"

	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
	"github.com/jiaweisky/go-agent-sdk/pkg/core"
	"github.com/jiaweisky/go-agent-sdk/pkg/schema"
)

// PluginID is the default plugin id for the computer tools.
const PluginID = "computer"

// SystemPrompt is the host-facing guidance injected when instructions are
// enabled. It keeps the model on the computer_* tools.
const SystemPrompt = `When a task involves controlling a GUI app, prefer the computer_* tools:
- computer_observe, computer_activate, computer_launch
- computer_screenshot / computer_ocr
- computer_act / computer_click_at (button=right) / computer_context_menu / computer_drag_at /
  computer_scroll_at / computer_key / computer_type
- computer_do_steps batches computer_act actions plus waits (with expectations) in one call; prefer it
  for a known multi-step sequence so you do not need a turn per action
- computer_screens lists learned screens; pass current=true to recognize the current one
- computer_evidence returns deduplicated, redacted observations with sources
- computer_slider_solve / computer_pick_icons auto-detect captchas; call them with no geometry first
Do not fall back to osascript, screencapture, PowerShell SendKeys, AutoHotkey, xdotool,
wmctrl, or ad-hoc scripts unless the tools fail.
Pass goal on actions for multi-step tasks so routes can be recorded.`

// PluginOptions configures the computer plugin.
type PluginOptions struct {
	// Instructions appends SystemPrompt to every agent's system prompt.
	Instructions bool
}

// Plugin returns the default computer plugin.
func Plugin(controller *Controller) agent.PluginConfig {
	return PluginWithOptions(PluginID, controller, PluginOptions{})
}

// PluginWithOptions builds a computer plugin with an explicit id and options.
func PluginWithOptions(id string, controller *Controller, opts PluginOptions) agent.PluginConfig {
	if id == "" {
		id = PluginID
	}

	return agent.PluginConfig{
		ID: id,
		Func: func(ctx *agent.PluginContext) (func(), error) {
			if opts.Instructions {
				if _, err := ctx.Agents.Transform(addComputerInstructions); err != nil {
					return nil, err
				}
			}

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

				_ = controller.Close()
			}, nil
		},
	}
}

func addComputerInstructions(draft core.AgentDraft) error {
	for _, info := range draft.List() {
		system := SystemPrompt
		if info.System != nil && strings.TrimSpace(*info.System) != "" {
			system = *info.System + "\n\n" + SystemPrompt
		}

		id := info.ID
		draft.Update(id, func(agentInfo *schema.AgentInfo) {
			agentInfo.System = &system
		})
	}

	return nil
}
