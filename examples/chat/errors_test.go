package main

import (
	"strings"
	"testing"

	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
	"github.com/jiaweisky/go-agent-sdk/pkg/schema"
)

const chatInsufficientBalance = `RequestExecutor.execute: Provider request failed with HTTP 402: {"error":{"message":"Insufficient Balance (request_id: d2e773a6-5f98-467b-a8aa-43d0d1f4f06f)","type":"insufficient_balance_error","param":null,"code":"invalid_request_error"}}`

func TestFormatChatErrorInsufficientBalance(t *testing.T) {
	got := formatChatErrorText(chatInsufficientBalance)

	for _, want := range []string{"HTTP 402", "Insufficient Balance", "/model"} {
		if !strings.Contains(got, want) {
			t.Fatalf("formatted error %q is missing %q", got, want)
		}
	}

	for _, unwanted := range []string{"request_id", "insufficient_balance_error", `{"error"`, "d2e773a6"} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("formatted error %q still contains %q", got, unwanted)
		}
	}

	structGot := formatChatError(schema.SessionMessageUnknownError{Type: "provider", Message: chatInsufficientBalance})
	if structGot != got {
		t.Fatalf("struct payload = %q, want %q", structGot, got)
	}
}

func TestFormatChatErrorKeepsToolMessage(t *testing.T) {
	if got := formatChatError(map[string]any{"message": "boom"}); got != "boom" {
		t.Fatalf("tool message = %q, want boom", got)
	}
}

func TestFormatToolErrorKeepsProviderLikeText(t *testing.T) {
	raw := "tool failed: HTTP 503 Service Unavailable"
	if got := formatToolError(raw); got != raw {
		t.Fatalf("tool error = %q, want %q", got, raw)
	}

	if got := formatToolError(map[string]any{"message": "rate limit"}); got != "rate limit" {
		t.Fatalf("tool map error = %q, want rate limit", got)
	}

	if got := formatToolError(nil); got != "failed" {
		t.Fatalf("nil tool error = %q, want failed", got)
	}
}

func TestFormatChatErrorAuthentication(t *testing.T) {
	got := formatChatErrorText(`HTTP 401: {"error":{"message":"invalid api key","type":"authentication_error"}}`)
	if !strings.Contains(got, "authentication failed") || !strings.Contains(got, "HTTP 401") {
		t.Fatalf("authentication error = %q", got)
	}
}

func TestOnErrorOccurredFormatsProviderError(t *testing.T) {
	var out strings.Builder

	hooks := newSessionHooks(&console{out: &out}, "")
	if hooks.OnErrorOccurred == nil {
		t.Fatal("OnErrorOccurred is not set")
	}

	if _, err := hooks.OnErrorOccurred(agent.ErrorOccurredInput{Error: chatInsufficientBalance}); err != nil {
		t.Fatalf("OnErrorOccurred: %v", err)
	}

	got := out.String()
	if !strings.Contains(got, "balance is insufficient") {
		t.Fatalf("hook output = %q", got)
	}

	if strings.Contains(got, `{"error"`) {
		t.Fatalf("hook output still contains raw JSON: %q", got)
	}
}

func TestFormatChatErrorServerErrorWinsOverAuthKeywords(t *testing.T) {
	got := formatChatErrorText(`HTTP 502: {"error":{"message":"upstream authentication service unavailable"}}`)
	if !strings.Contains(got, "unavailable (HTTP 502)") {
		t.Fatalf("5xx error = %q, want unavailable", got)
	}
	if strings.Contains(got, "authentication failed") {
		t.Fatalf("5xx error was misclassified as authentication: %q", got)
	}
}

func TestFormatChatErrorContextOverflow(t *testing.T) {
	raw := `RequestExecutor.execute: Provider request failed with HTTP 400: {"error":{"message":"This model's maximum context length is 1048576 tokens. However, you requested 1155871 tokens (1155871 in the messages, 0 in the completion). Please reduce the length of the messages or completion. (request_id: 020b83db-8ac6-4100-8859-e62c7d754e17)","type":"invalid_request_error","param":null,"code":"invalid_request_error"}}`

	got := formatChatErrorText(raw)
	for _, want := range []string{"context window", "/compact", "1048576"} {
		if !strings.Contains(got, want) {
			t.Fatalf("context error %q is missing %q", got, want)
		}
	}

	if strings.Contains(got, `{"error"`) || strings.Contains(got, "request_id") {
		t.Fatalf("context error still contains raw JSON: %q", got)
	}
}
