package main

import (
	"strings"
	"testing"

	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
)

// TestSessionHooksPromptRewriteAndDeny guards the two hooks with observable
// behavior: a "?..." prompt is rewritten, and an obvious rm -rf is denied.
func TestSessionHooksPromptRewriteAndDeny(t *testing.T) {
	var out strings.Builder
	hooks := newSessionHooks(&console{out: &out, lineStart: true}, "")

	rewritten, err := hooks.OnUserPromptSubmitted(agent.UserPromptSubmittedInput{Prompt: "?say hi"})
	if err != nil {
		t.Fatalf("prompt hook: %v", err)
	}
	if rewritten == nil || rewritten.ModifiedPrompt != "Answer concisely: say hi" {
		t.Fatalf("rewrite = %+v, want the concise instruction", rewritten)
	}
	if pass, _ := hooks.OnUserPromptSubmitted(agent.UserPromptSubmittedInput{Prompt: "say hi"}); pass != nil {
		t.Fatalf("plain prompt was rewritten: %+v", pass)
	}

	denied, err := hooks.OnPreToolUse(agent.PreToolUseInput{
		ToolName: "bash", Args: map[string]any{"command": "rm -rf /"},
	})
	if err != nil {
		t.Fatalf("pre-tool hook: %v", err)
	}
	if denied == nil || denied.PermissionDecision != "deny" {
		t.Fatalf("rm -rf = %+v, want deny", denied)
	}
	if pass, _ := hooks.OnPreToolUse(agent.PreToolUseInput{ToolName: "read"}); pass != nil {
		t.Fatalf("a normal call was altered: %+v", pass)
	}

	if !strings.Contains(out.String(), "[hook]") {
		t.Fatalf("out = %q, want hook log lines", out.String())
	}
}

// TestSessionHooksSessionStartContext guards that OnSessionStart injects context.
func TestSessionHooksSessionStartContext(t *testing.T) {
	var out strings.Builder
	hooks := newSessionHooks(&console{out: &out, lineStart: true}, "")

	start, err := hooks.OnSessionStart(agent.SessionStartInput{SessionID: "ses_1", Agent: "build", Model: "m"})
	if err != nil {
		t.Fatalf("session start hook: %v", err)
	}
	if start == nil || !strings.Contains(start.AdditionalContext, "current date") {
		t.Fatalf("start = %+v, want date context", start)
	}
}

func TestSessionHooksComputerReminder(t *testing.T) {
	var out strings.Builder
	hooks := newSessionHooks(&console{out: &out, lineStart: true}, "POLICY")

	rewritten, err := hooks.OnUserPromptSubmitted(agent.UserPromptSubmittedInput{Prompt: "open WeChat"})
	if err != nil {
		t.Fatalf("prompt hook: %v", err)
	}
	if rewritten == nil || !strings.Contains(rewritten.ModifiedPrompt, "[computer policy] POLICY") {
		t.Fatalf("rewrite = %+v, want the computer reminder", rewritten)
	}

	concise, err := hooks.OnUserPromptSubmitted(agent.UserPromptSubmittedInput{Prompt: "?what time"})
	if err != nil {
		t.Fatalf("prompt hook: %v", err)
	}
	if concise == nil || strings.Contains(concise.ModifiedPrompt, "[computer policy]") {
		t.Fatalf("concise prompt = %+v, want no computer reminder", concise)
	}
}

func TestSessionHooksDeniesShellGUIAutomation(t *testing.T) {
	var out strings.Builder
	hooks := newSessionHooks(&console{out: &out, lineStart: true}, "POLICY")

	for _, command := range []string{
		"osascript -e 'tell application \"System Events\" to keystroke \"f\" using command down'",
		"screencapture -x shot.png",
		"python3 -c 'from Quartz import CGEvent'",
		"swiftc -o click click.swift && ./click 1 2",
		"swift click.swift",
	} {
		result, err := hooks.OnPreToolUse(agent.PreToolUseInput{
			ToolName: "bash", Args: map[string]any{"command": command},
		})
		if err != nil {
			t.Fatalf("pre-tool hook: %v", err)
		}
		if result == nil || result.PermissionDecision != "deny" {
			t.Fatalf("%q was allowed: %+v", command, result)
		}
		if !strings.Contains(result.AdditionalContext, "computer_") {
			t.Fatalf("%q denial lacks guidance: %+v", command, result)
		}
	}

	for _, command := range []string{
		"ls -la", "cat notes.md", "cat quartz-notes.md", "go build ./...", "swift build", "swift test",
	} {
		if result, _ := hooks.OnPreToolUse(agent.PreToolUseInput{
			ToolName: "bash", Args: map[string]any{"command": command},
		}); result != nil {
			t.Fatalf("%q was denied: %+v", command, result)
		}
	}

	// A workdir containing a marker must not trip the rule.
	if result, _ := hooks.OnPreToolUse(agent.PreToolUseInput{
		ToolName: "bash",
		Args:     map[string]any{"command": "ls", "workdir": "/tmp/quartz"},
	}); result != nil {
		t.Fatalf("workdir marker was denied: %+v", result)
	}

	// Without the computer tools, the shell rule is disabled.
	plain := newSessionHooks(&console{out: &out, lineStart: true}, "")
	if result, _ := plain.OnPreToolUse(agent.PreToolUseInput{
		ToolName: "bash", Args: map[string]any{"command": "osascript -e 'beep'"},
	}); result != nil {
		t.Fatalf("osascript was denied without computer tools: %+v", result)
	}
}
