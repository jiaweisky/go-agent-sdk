package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
	"github.com/jiaweisky/go-agent-sdk/pkg/computer"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Definition converts a computer agent tool into an MCP tool.
func Definition(tool agent.Tool) *sdk.Tool {
	schema := map[string]any{
		"type":                 "object",
		"properties":           map[string]any{},
		"additionalProperties": false,
	}
	if tool.Parameters != nil {
		if model := tool.Parameters.Model(); model != nil {
			if normalized, ok := normalizeSchema(model).(map[string]any); ok {
				schema = normalized
			}
		}
	}

	return &sdk.Tool{
		Name:        strings.TrimPrefix(tool.Name, "computer_"),
		Description: normalizeText(tool.Description),
		InputSchema: schema,
	}
}

func normalizeSchema(value any) any {
	switch item := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(item))
		for key, child := range item {
			if key == "description" {
				if text, ok := child.(string); ok {
					out[key] = normalizeText(text)
					continue
				}
			}
			out[key] = normalizeSchema(child)
		}
		return out
	case []any:
		out := make([]any, len(item))
		for index, child := range item {
			out[index] = normalizeSchema(child)
		}
		return out
	default:
		return value
	}
}

var internalNameReplacer = strings.NewReplacer(
	"computer_element_at", "element_at",
	"computer_context_menu", "context_menu",
	"computer_slider_solve", "slider_solve",
	"computer_pick_icons", "pick_icons",
	"computer_screenshot", "screenshot",
	"computer_scroll_at", "scroll_at",
	"computer_drag_at", "drag_at",
	"computer_click_at", "click_at",
	"computer_activate", "activate",
	"computer_wait_for", "wait_for",
	"computer_run_route", "run_route",
	"computer_launch", "launch",
	"computer_observe", "observe",
	"computer_profile", "profile",
	"computer_routes", "routes",
	"computer_repair", "repair",
	"computer_act", "act",
	"computer_find", "find",
	"computer_ocr", "ocr",
	"computer_key", "key",
	"computer_type", "type",
)

func normalizeText(text string) string {
	text = strings.ReplaceAll(text, "computer_*", "computer tools")
	text = strings.ReplaceAll(text, "/computer allow", "the server allowlist")

	return internalNameReplacer.Replace(text)
}

// Result converts a tool value into MCP content. Screenshots become image
// content plus metadata; all other values become JSON text.
func Result(value any) *sdk.CallToolResult {
	if result, isScreenshot, err := screenshotResult(value); isScreenshot {
		if err != nil {
			return Error(fmt.Errorf("read screenshot: %w", err))
		}

		return result
	}

	data, err := json.Marshal(value)
	if err != nil {
		return Error(err)
	}

	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: string(data)}}}
}

// Error converts an error into a structured MCP tool error.
func Error(err error) *sdk.CallToolResult {
	code, hint := classify(err)

	return errorResult(code, err.Error(), hint)
}

// InvalidArguments reports a schema validation failure.
func InvalidArguments(err error) *sdk.CallToolResult {
	return errorResult("invalid_arguments", err.Error(), "Check the tool input schema.")
}

func errorResult(code, message, hint string) *sdk.CallToolResult {
	body := map[string]any{
		"error": map[string]any{
			"code":    code,
			"message": normalizeText(message),
		},
	}
	if hint != "" {
		body["error"].(map[string]any)["hint"] = normalizeText(hint)
	}

	data, _ := json.Marshal(body)
	return &sdk.CallToolResult{
		IsError: true,
		Content: []sdk.Content{&sdk.TextContent{Text: string(data)}},
	}
}

func screenshotResult(value any) (*sdk.CallToolResult, bool, error) {
	var result computer.ScreenshotResult
	switch item := value.(type) {
	case computer.ScreenshotResult:
		result = item
	case *computer.ScreenshotResult:
		if item == nil {
			return nil, false, nil
		}
		result = *item
	default:
		return nil, false, nil
	}

	data, err := os.ReadFile(result.Path)
	if err != nil {
		return nil, true, err
	}

	meta, _ := json.Marshal(result)
	return &sdk.CallToolResult{Content: []sdk.Content{
		&sdk.TextContent{Text: string(meta)},
		&sdk.ImageContent{Data: data, MIMEType: result.MIME},
	}}, true, nil
}

func classify(err error) (string, string) {
	switch {
	case errors.Is(err, computer.ErrUnsupported):
		return "unsupported_capability", "This platform does not implement the required computer capability."
	case errors.Is(err, computer.ErrNoGUI):
		return "no_gui", "Run the MCP server inside an interactive desktop session."
	case errors.Is(err, computer.ErrNoVision):
		return "ocr_unavailable", "Configure computer.ocrHelper or install the platform OCR helper."
	case errors.Is(err, computer.ErrAppNotAllowed):
		return "app_not_allowed", "Add the app to --allow or use --allow-all."
	case errors.Is(err, computer.ErrAppNotFound):
		return "app_not_running", "Launch or observe the app first."
	case errors.Is(err, computer.ErrAppChanged):
		return "app_changed", "Call activate or observe again."
	case errors.Is(err, computer.ErrNeedsElevation):
		return "needs_elevation", "Run the MCP server elevated (as administrator) so input can reach the target."
	case errors.Is(err, computer.ErrAmbiguousTarget):
		return "ambiguous_target", "Make the target more specific."
	case errors.Is(err, computer.ErrNoScene):
		return "no_scene", "Call observe first."
	case errors.Is(err, computer.ErrNoFrontmost):
		return "no_frontmost", "No foreground window is available."
	case errors.Is(err, computer.ErrNoWindow):
		return "no_window", "The target window is no longer available."
	case errors.Is(err, computer.ErrElementNotFound):
		return "element_not_found", "Observe again to refresh element refs."
	case errors.Is(err, computer.ErrTimeout):
		return "timeout", "Increase the timeout or observe the current state."
	case errors.Is(err, computer.ErrNoRoute):
		return "no_route", "Record or repair a route first."
	case errors.Is(err, computer.ErrNoProfile):
		return "no_profile", "Configure a profile for this app."
	case errors.Is(err, context.Canceled):
		return "canceled", "The call was canceled."
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout", "The call exceeded its deadline."
	default:
		return "computer_error", ""
	}
}
