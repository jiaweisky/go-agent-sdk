package main

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
)

// newSessionHooks builds the SessionHooks the chat attaches to every session it
// creates or resumes:
//
//   - OnSessionStart / OnSessionEnd log the lifecycle; OnSessionStart also adds
//     the current date to the system context.
//   - OnUserPromptSubmitted rewrites a "?..." prompt into a request for a
//     concise answer.
//   - OnPreToolUse logs each call and denies an obvious "rm -rf".
//   - OnPostToolUse / OnPostToolUseFailure run around tool settlement; the
//     failure path is logged.
//   - OnToolDefinition logs once per session.
//   - OnErrorOccurred logs a failed turn.
//
// Task subagents inherit these hooks, so their tool calls are covered too.
func newSessionHooks(console *console, computerReminder string) *agent.SessionHooks {
	// A parent and its task subagents share this hook set and can materialize
	// their tools concurrently, so the one-time log is guarded.
	var annotated sync.Once
	return &agent.SessionHooks{
		OnSessionStart: func(in agent.SessionStartInput) (*agent.SessionStartOutput, error) {
			console.write(hookLine("session start %s (%s/%s)", in.SessionID, in.Agent, in.Model))
			return &agent.SessionStartOutput{
				AdditionalContext: "The current date is " + time.Now().Format("2006-01-02") + ".",
			}, nil
		},
		OnSessionEnd: func(in agent.SessionEndInput) (*agent.SessionEndOutput, error) {
			console.write(hookLine("session end %s (%s)", in.SessionID, in.Reason))
			return nil, nil
		},
		OnUserPromptSubmitted: func(in agent.UserPromptSubmittedInput) (*agent.UserPromptSubmittedOutput, error) {
			if strings.HasPrefix(in.Prompt, "?") {
				console.write(hookLine("prompt rewritten (stripped \"?\" prefix)"))
				return &agent.UserPromptSubmittedOutput{
					ModifiedPrompt: "Answer concisely: " + strings.TrimSpace(strings.TrimPrefix(in.Prompt, "?")),
				}, nil
			}

			if computerReminder == "" {
				return nil, nil
			}

			return &agent.UserPromptSubmittedOutput{
				ModifiedPrompt: in.Prompt + "\n\n[computer policy] " + computerReminder,
			}, nil
		},
		OnPreToolUse: func(in agent.PreToolUseInput) (*agent.PreToolUseOutput, error) {
			console.write(hookLine("pre-tool-use %s", in.ToolName))

			if in.ToolName == "bash" && strings.Contains(bashCommand(in.Args), "rm -rf") {
				console.write(hookLine("denied %s: rm -rf blocked by hook", in.ToolName))
				return &agent.PreToolUseOutput{PermissionDecision: "deny"}, nil
			}

			if in.ToolName == "bash" && computerReminder != "" && shellGUIAutomation(bashCommand(in.Args)) {
				console.write(hookLine("denied bash: shell GUI automation; use computer_* tools"))

				return &agent.PreToolUseOutput{
					PermissionDecision: "deny",
					AdditionalContext: "Shell GUI automation is disabled. Use computer_screenshot, " +
						"computer_ocr, computer_click_at, computer_scroll_at, computer_key, " +
						"computer_type, or computer_act instead.",
				}, nil
			}

			return nil, nil
		},
		OnPostToolUse: func(agent.PostToolUseInput) (*agent.PostToolUseOutput, error) {
			return nil, nil
		},
		OnPostToolUseFailure: func(in agent.PostToolUseFailureInput) (*agent.PostToolUseFailureOutput, error) {
			console.write(hookLine("tool failed %s: %s", in.ToolName, firstLine(in.Error)))
			return nil, nil
		},
		OnToolDefinition: func(agent.ToolDefinitionInput) (*agent.ToolDefinitionOutput, error) {
			annotated.Do(func() {
				console.write(hookLine("tool definitions passed through OnToolDefinition"))
			})
			return nil, nil
		},
		OnErrorOccurred: func(in agent.ErrorOccurredInput) (*agent.ErrorOccurredOutput, error) {
			console.write(hookLine("error: %s", firstLine(formatChatErrorText(in.Error))))
			return nil, nil
		},
	}
}

// bashCommand extracts the command from the bash tool's input.
func bashCommand(args any) string {
	switch value := args.(type) {
	case map[string]any:
		if command, ok := value["command"].(string); ok {
			return command
		}
	case map[string]string:
		return value["command"]
	}

	return fmt.Sprint(args)
}

// shellGUIAutomation reports whether a bash command uses shell-level GUI
// automation that the computer_* tools should handle instead.
func shellGUIAutomation(command string) bool {
	lower := strings.ToLower(command)

	for _, marker := range []string{
		"osascript", "screencapture", "cliclick",
		"cgevent", "cgwindowlist", "cgwarpmousecursorposition",
		"cgdisplaycreateimage", "from quartz", "import quartz",
		"sendkeys", "system.windows.forms", "system.drawing",
		"wscript.shell", "nircmd", "autohotkey", "user32.dll",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}

	if strings.Contains(lower, "swiftc") {
		return true
	}

	// Running a Swift script directly is a common way to post CGEvent helpers;
	// build/test/run subcommands stay allowed.
	if strings.Contains(lower, "swift ") && strings.Contains(lower, ".swift") {
		return true
	}

	return false
}

// hookLine renders a dim "[hook] ..." line, matching the other bracketed
// lifecycle lines the chat prints.
func hookLine(format string, args ...any) string {
	return fmt.Sprintf("%s[hook] %s%s\n", dim, fmt.Sprintf(format, args...), reset)
}
