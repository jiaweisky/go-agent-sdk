package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/jiaweisky/go-agent-sdk/pkg/schema"
)

var (
	chatErrorStatusRE    = regexp.MustCompile(`(?i)HTTP\s+(\d{3})`)
	chatErrorRequestIDRE = regexp.MustCompile(`(?i)\s*\(request_id:[^)]*\)`)
)

type chatProviderErrorBody struct {
	Error struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    string `json:"code"`
	} `json:"error"`
	Message string `json:"message"`
	Type    string `json:"type"`
	Code    string `json:"code"`
}

// formatChatError turns the event payloads chat receives into a readable one-line
// message. Provider failures carry a raw HTTP/JSON dump; those are summarized,
// while tool and interrupt messages pass through.
func formatChatError(value any) string {
	return formatChatErrorText(chatErrorText(value))
}

func formatToolError(value any) string {
	raw := strings.TrimSpace(chatErrorText(value))
	if raw == "" {
		return "failed"
	}

	return truncateRunes(raw, 500)
}

func chatErrorText(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case error:
		return v.Error()
	case schema.SessionMessageUnknownError:
		return v.Message
	case *schema.SessionMessageUnknownError:
		if v == nil {
			return ""
		}

		return v.Message
	case schema.SessionEventRetryError:
		return v.Message
	case *schema.SessionEventRetryError:
		if v == nil {
			return ""
		}

		return v.Message
	case map[string]any:
		if message, ok := v["message"].(string); ok && message != "" {
			return message
		}
	}

	return fmt.Sprint(value)
}

func formatChatErrorText(text string) string {
	raw := strings.TrimSpace(text)
	if raw == "" {
		return "failed"
	}

	lower := strings.ToLower(raw)
	status := chatErrorStatus(raw)
	detail := chatErrorDetail(raw)

	switch {
	case status == 402 || chatErrorContains(lower, "insufficient balance", "insufficient_quota", "quota exceeded"):
		return chatErrorWithDetail("Model provider balance is insufficient (HTTP 402)", detail,
			"Check the account balance or switch models with /model.")
	case status >= 500:
		return chatErrorWithDetail(fmt.Sprintf("Model provider is unavailable (HTTP %d)", status), detail,
			"Retry later.")
	case status == 401 || status == 403 ||
		chatErrorContains(lower, "invalid_api_key", "authentication", "unauthorized"):
		code := status
		if code == 0 {
			code = 401
		}

		return chatErrorWithDetail(fmt.Sprintf("Model provider authentication failed (HTTP %d)", code), detail,
			"Check the API key or model configuration.")
	case status == 429 || chatErrorContains(lower, "rate limit", "rate_limit"):
		return chatErrorWithDetail("Model provider rate limit reached (HTTP 429)", detail,
			"Retry later or switch models with /model.")
	case chatErrorContextOverflow(lower):
		return chatErrorWithDetail("The request exceeds the model context window", detail,
			"Use /compact or /new to continue.")
	case status >= 400:
		return chatErrorWithDetail(fmt.Sprintf("Model provider rejected the request (HTTP %d)", status), detail,
			"Check the model and inputs, or switch models with /model.")
	case detail != "":
		return "Model provider error: " + detail + "."
	default:
		return truncateRunes(raw, 500)
	}
}

func chatErrorStatus(text string) int {
	match := chatErrorStatusRE.FindStringSubmatch(text)
	if len(match) != 2 {
		return 0
	}

	status := 0
	for _, digit := range match[1] {
		status = status*10 + int(digit-'0')
	}

	return status
}

func chatErrorDetail(text string) string {
	start := strings.IndexByte(text, '{')
	if start < 0 {
		return ""
	}

	var body chatProviderErrorBody
	if err := json.NewDecoder(strings.NewReader(text[start:])).Decode(&body); err != nil {
		return ""
	}

	for _, candidate := range []string{
		body.Error.Message, body.Message,
		body.Error.Type, body.Type,
		body.Error.Code, body.Code,
	} {
		if candidate = strings.TrimSpace(chatErrorRequestIDRE.ReplaceAllString(candidate, "")); candidate != "" {
			return candidate
		}
	}

	return ""
}

func chatErrorWithDetail(prefix, detail, hint string) string {
	detail = strings.TrimRight(strings.TrimSpace(detail), ". ")
	if detail == "" {
		return prefix + ". " + hint
	}

	return prefix + ": " + detail + ". " + hint
}

func chatErrorContains(text string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return true
		}
	}

	return false
}

func chatErrorContextOverflow(lower string) bool {
	if chatErrorContains(lower, "context_length", "context length", "context window", "too many tokens") {
		return true
	}

	return strings.Contains(lower, "context") &&
		chatErrorContains(lower, "too long", "maximum", "overflow")
}
