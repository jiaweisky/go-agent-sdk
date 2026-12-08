package runner

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jiaweisky/go-agent-sdk/pkg/core"
	llmschema "github.com/jiaweisky/go-agent-sdk/pkg/llm/schema"
	"github.com/jiaweisky/go-agent-sdk/pkg/schema"
)

// inlineImagePolicy builds the turn media policy for a model that carries
// inline images and has the given context window.
func inlineImagePolicy(t *testing.T, contextTokens int, mp *core.MediaPolicy) mediaPolicy {
	t.Helper()
	info := runnerModelInfo(schema.ModelAPI{
		Protocol: "openai-compatible-chat", URL: runnerStrPtr("https://example.test/v1"),
	}, nil)
	info.Capabilities.Input = []string{"text", "image"}
	info.Limit = schema.ModelLimit{Context: contextTokens, Output: 100}
	model, err := FromCatalogModel(info, schema.Credential{})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	return mediaPolicyForModel(model, core.AgentSelection{}, mp)
}

func TestMediaPolicyOmitsInlinePayloadOverContextBudget(t *testing.T) {
	policy := inlineImagePolicy(t, 1_000, nil)

	// Tool-result images are delivered on a user turn for OpenAI-compatible
	// chat, so the size gate applies to the user role.
	small := "data:image/png;base64,aGVsbG8="
	if reason := policy.reason("user", "image/png", "inline", small); reason != "" {
		t.Fatalf("small payload reason = %q, want it accepted", reason)
	}

	if reason := policy.reason("tool", "image/png", "inline", small); reason != string(schema.AttachmentOmitUnsupportedRole) {
		t.Fatalf("tool role reason = %q, want unsupported_role", reason)
	}

	// The default bound is four characters per token: a 1,000-token context
	// leaves 4,000 characters, so this payload cannot fit even on its own.
	big := "data:image/png;base64," + strings.Repeat("A", 5_000)
	if reason := policy.reason("user", "image/png", "inline", big); reason != string(schema.AttachmentOmitTooLarge) {
		t.Fatalf("big payload reason = %q, want too_large", reason)
	}
	if detail := policy.detail("user", "image/png", "inline", big); !strings.Contains(detail, "limit 1000 tokens") {
		t.Fatalf("detail = %q, want the context limit", detail)
	}
}

func TestMediaPolicyInlineContextBoundIsConfigurable(t *testing.T) {
	payload := "data:image/png;base64," + strings.Repeat("A", 5_000)

	wider := inlineImagePolicy(t, 1_000, &core.MediaPolicy{InlineContextCharsPerToken: 10})
	if reason := wider.reason("user", "image/png", "inline", payload); reason != "" {
		t.Fatalf("10 chars/token should accept the payload, got %q", reason)
	}

	lifted := inlineImagePolicy(t, 1_000, &core.MediaPolicy{InlineContextCharsPerToken: -1})
	if reason := lifted.reason("user", "image/png", "inline", payload); reason != "" {
		t.Fatalf("a negative bound should lift the cap, got %q", reason)
	}
}

func TestToLLMMessagesOmitsInlineToolPayloadOverContextBudget(t *testing.T) {
	policy := inlineImagePolicy(t, 1_000, nil)
	name := "screenshot.png"
	payload := strings.Repeat("A", 5_000)
	assistant := schema.SessionMessageAssistant{
		ID: "msg_1", Type: "assistant",
		Content: []schema.SessionMessageAssistantContent{
			schema.SessionMessageAssistantTool{
				Type: "tool", ID: "call_1", Name: "read",
				State: schema.SessionMessageToolStateCompleted{Content: schema.ToolContents{
					schema.ToolTextContent{Type: "text", Text: "Image read successfully"},
					schema.ToolFileContent{
						Type: "file", Mime: "image/png", Name: &name,
						URI: "data:image/png;base64," + payload,
					},
				}},
			},
		},
	}

	messages := ToLLMMessages([]schema.SessionMessage{assistant}, runnerTestModel(), policy)
	data, err := json.Marshal(messages)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), payload) {
		t.Fatal("an oversized inline payload should not reach the request")
	}
	for _, want := range []string{"attachment omitted", "too_large"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("request should carry the omission note (%q): %s", want, data)
		}
	}
}

func TestToLLMMessagesHoistsToolImageToUserMessage(t *testing.T) {
	policy := inlineImagePolicy(t, 100_000, nil)
	name := "screenshot.png"
	assistant := schema.SessionMessageAssistant{
		ID: "msg_1", Type: "assistant",
		Content: []schema.SessionMessageAssistantContent{
			schema.SessionMessageAssistantTool{
				Type: "tool", ID: "call_1", Name: "read",
				State: schema.SessionMessageToolStateCompleted{Content: schema.ToolContents{
					schema.ToolTextContent{Type: "text", Text: "Image read successfully"},
					schema.ToolFileContent{
						Type: "file", Mime: "image/png", Name: &name,
						URI: "data:image/png;base64,aGVsbG8=",
					},
				}},
			},
		},
	}

	messages := ToLLMMessages([]schema.SessionMessage{assistant}, runnerTestModel(), policy)

	var sawUserMedia bool
	for _, message := range messages {
		if message.Role != llmschema.RoleUser {
			continue
		}
		for _, part := range message.Content {
			if media, ok := part.(llmschema.MediaPart); ok && media.MediaType == "image/png" {
				sawUserMedia = true
			}
		}
	}

	if !sawUserMedia {
		data, _ := json.Marshal(messages)
		t.Fatalf("tool-result image should be delivered as a user media part: %s", data)
	}
}
