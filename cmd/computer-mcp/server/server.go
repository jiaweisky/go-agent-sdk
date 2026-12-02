package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jiaweisky/go-agent-sdk/cmd/computer-mcp/tools"
	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
	"github.com/jiaweisky/go-agent-sdk/pkg/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	sessionMetaKey = "ai.opencode/sessionID"
	buildVersion   = "dev"
)

const instructions = `Use the computer tools exposed by this MCP server for GUI control.
The host may prefix these tool names with a server name; use the tool list instead of assuming a prefix.
Prefer observe, activate, launch, screenshot/ocr, act, click_at, context_menu, drag_at, scroll_at, key, type,
slider_solve, and pick_icons. Do not fall back to osascript, screencapture, PowerShell SendKeys, AutoHotkey, or
ad-hoc scripts unless the tools fail. Pass goal on actions for multi-step tasks so routes can be recorded.`

// Provider is the session-backed computer tool implementation.
type Provider interface {
	Definitions() []agent.Tool
	Call(ctx context.Context, sessionID, name string, input any) (any, error)
	Status(ctx context.Context, sessionID string) any
}

// Server exposes computer tools over MCP Streamable HTTP.
type Server struct {
	provider       Provider
	token          string
	server         *sdk.Server
	sessionTimeout time.Duration
}

// New builds the MCP server and registers the full computer tool catalog.
func New(provider Provider, token, version string, sessionTimeout time.Duration) (*Server, error) {
	if version == "" {
		version = buildVersion
	}

	server := &Server{
		provider:       provider,
		token:          token,
		sessionTimeout: sessionTimeout,
		server: sdk.NewServer(&sdk.Implementation{
			Name:    "computer",
			Version: version,
		}, &sdk.ServerOptions{Instructions: instructions}),
	}

	for _, tool := range provider.Definitions() {
		if err := server.addTool(tool); err != nil {
			return nil, err
		}
	}
	server.addStatusTool()

	return server, nil
}

// Handler returns the authenticated Streamable HTTP handler.
func (s *Server) Handler() http.Handler {
	mcpHandler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server {
		return s.server
	}, &sdk.StreamableHTTPOptions{
		MaxRequestBodyBytes:          4 << 20,
		PropagateRequestCancellation: true,
		SessionTimeout:               s.sessionTimeout,
		DisableLocalhostProtection:   s.token != "",
	})

	mux := http.NewServeMux()
	mux.Handle("/mcp", s.auth(mcpHandler))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	return mux
}

func (s *Server) addTool(tool agent.Tool) error {
	var validator interface {
		Validate(any) error
	}
	if tool.Parameters != nil {
		compiled, err := jsonschema.CompileValidation(tool.Parameters.Model())
		if err != nil {
			return fmt.Errorf("compile %s input schema: %w", tool.Name, err)
		}
		if compiled != nil {
			validator = compiled
		}
	}

	definition := tools.Definition(tool)
	s.server.AddTool(definition, func(ctx context.Context, request *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		input, err := decodeInput(request.Params.Arguments)
		if err != nil {
			return tools.InvalidArguments(err), nil
		}

		if validator != nil {
			if err := validator.Validate(input); err != nil {
				return tools.InvalidArguments(err), nil
			}
		}

		value, err := s.provider.Call(ctx, sessionID(request), definition.Name, input)
		if err != nil {
			return tools.Error(err), nil
		}

		return tools.Result(value), nil
	})

	return nil
}

func (s *Server) addStatusTool() {
	definition := &sdk.Tool{
		Name:        "status",
		Description: "Report the computer MCP platform, available tools, policy, OCR state, and current session target.",
		InputSchema: map[string]any{
			"type":                 "object",
			"properties":           map[string]any{},
			"additionalProperties": false,
		},
	}

	s.server.AddTool(definition, func(ctx context.Context, request *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		return tools.Result(s.provider.Status(ctx, sessionID(request))), nil
	})
}

func (s *Server) auth(next http.Handler) http.Handler {
	if s.token == "" {
		return next
	}

	return http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		header := request.Header.Get("Authorization")
		const prefix = "Bearer "
		if len(header) < len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) ||
			subtle.ConstantTimeCompare([]byte(header[len(prefix):]), []byte(s.token)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="computer-mcp"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		next.ServeHTTP(w, request)
	})
}

func decodeInput(raw json.RawMessage) (any, error) {
	if len(raw) == 0 {
		return map[string]any{}, nil
	}

	var input any
	if err := json.Unmarshal(raw, &input); err != nil {
		return nil, err
	}
	if input == nil {
		return map[string]any{}, nil
	}

	return input, nil
}

func sessionID(request *sdk.CallToolRequest) string {
	if request != nil && request.Params != nil {
		if id, ok := request.Params.GetMeta()[sessionMetaKey].(string); ok && id != "" {
			return id
		}
	}

	if request != nil && request.Extra != nil && request.Extra.Header != nil {
		if id := request.Extra.Header.Get("Mcp-Session-Id"); id != "" {
			return "mcp:" + id
		}
	}

	return "default"
}
