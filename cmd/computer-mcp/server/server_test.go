package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/jiaweisky/go-agent-sdk/cmd/computer-mcp/config"
	"github.com/jiaweisky/go-agent-sdk/cmd/computer-mcp/session"
	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type echoInput struct {
	Text string `json:"text"`
}

type fakeProvider struct {
	lastSession string
	lastTool    string
	lastInput   any
}

func (p *fakeProvider) Definitions() []agent.Tool {
	return []agent.Tool{{
		Name:        "computer_echo",
		Description: "echo input",
		Parameters:  agent.SchemaForType(reflect.TypeOf(echoInput{})),
	}}
}

func (p *fakeProvider) Call(_ context.Context, sessionID, name string, input any) (any, error) {
	p.lastSession = sessionID
	p.lastTool = name
	p.lastInput = input

	return map[string]any{"session": sessionID, "tool": name, "input": input}, nil
}

func (p *fakeProvider) Status(_ context.Context, sessionID string) any {
	return map[string]any{"session": sessionID, "ok": true}
}

type bearerTransport struct {
	token string
	host  string
	base  http.RoundTripper
}

func (t bearerTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	clone := request.Clone(request.Context())
	clone.Header.Set("Authorization", "Bearer "+t.token)
	if t.host != "" {
		clone.Host = t.host
	}
	return t.base.RoundTrip(clone)
}

func TestMCPListsAndCallsTools(t *testing.T) {
	provider := &fakeProvider{}
	app, err := New(provider, "secret", "test", 0)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	httpServer := httptest.NewServer(app.Handler())
	defer httpServer.Close()

	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	transport := &sdk.StreamableClientTransport{
		Endpoint: httpServer.URL + "/mcp",
		HTTPClient: &http.Client{Transport: bearerTransport{
			token: "secret",
			base:  http.DefaultTransport,
		}},
		DisableStandaloneSSE: true,
	}

	ctx := context.Background()
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer session.Close()

	list, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}

	names := map[string]bool{}
	for _, tool := range list.Tools {
		names[tool.Name] = true
	}
	if !names["echo"] || !names["status"] {
		t.Fatalf("tools = %v, want echo and status", names)
	}

	result, err := session.CallTool(ctx, &sdk.CallToolParams{
		Meta:      sdk.Meta{sessionMetaKey: "sess-1"},
		Name:      "echo",
		Arguments: map[string]any{"text": "hi"},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if result.IsError || len(result.Content) == 0 {
		t.Fatalf("result = %+v", result)
	}

	text, ok := result.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("content = %T", result.Content[0])
	}
	if !strings.Contains(text.Text, `"session":"sess-1"`) || !strings.Contains(text.Text, `"text":"hi"`) {
		t.Fatalf("text = %s", text.Text)
	}
	if provider.lastSession != "sess-1" || provider.lastTool != "echo" {
		t.Fatalf("provider call = %q %q", provider.lastSession, provider.lastTool)
	}

	provider.lastTool = ""
	invalid, err := session.CallTool(ctx, &sdk.CallToolParams{Name: "echo", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("invalid CallTool: %v", err)
	}
	if !invalid.IsError || len(invalid.Content) == 0 {
		t.Fatalf("invalid result = %+v", invalid)
	}
	invalidText, ok := invalid.Content[0].(*sdk.TextContent)
	if !ok || !strings.Contains(invalidText.Text, "invalid_arguments") {
		t.Fatalf("invalid text = %#v", invalid.Content[0])
	}
	if provider.lastTool != "" {
		t.Fatalf("invalid call reached provider: %q", provider.lastTool)
	}

	unknown, err := session.CallTool(ctx, &sdk.CallToolParams{
		Name:      "echo",
		Arguments: map[string]any{"text": "hi", "unexpected": true},
	})
	if err != nil {
		t.Fatalf("unknown-property CallTool: %v", err)
	}
	if !unknown.IsError {
		t.Fatalf("unknown property result = %+v, want error", unknown)
	}
	if provider.lastTool != "" {
		t.Fatalf("unknown-property call reached provider: %q", provider.lastTool)
	}

	status, err := session.CallTool(ctx, &sdk.CallToolParams{Name: "status"})
	if err != nil {
		t.Fatalf("status CallTool: %v", err)
	}
	if status.IsError || len(status.Content) == 0 {
		t.Fatalf("status = %+v", status)
	}
}

func TestCatalogListsEveryComputerTool(t *testing.T) {
	manager, err := session.NewManager(config.Config{Computer: config.ComputerConfig{AllowAll: true}})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	app, err := New(manager, "", "test", 0)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	httpServer := httptest.NewServer(app.Handler())
	defer httpServer.Close()

	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	transport := &sdk.StreamableClientTransport{
		Endpoint:             httpServer.URL + "/mcp",
		DisableStandaloneSSE: true,
	}

	ctx := context.Background()
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer session.Close()

	list, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}

	names := map[string]bool{}
	for _, tool := range list.Tools {
		names[tool.Name] = true
	}

	if len(names) != len(manager.Definitions())+1 {
		t.Fatalf("tools = %d, want %d", len(names), len(manager.Definitions())+1)
	}
	for _, want := range []string{"observe", "act", "screenshot", "slider_solve", "pick_icons", "status"} {
		if !names[want] {
			t.Fatalf("missing tool %q in %v", want, names)
		}
	}
}

func TestHTTPAuthAndHealth(t *testing.T) {
	app, err := New(&fakeProvider{}, "secret", "test", 0)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	httpServer := httptest.NewServer(app.Handler())
	defer httpServer.Close()

	response, err := http.Get(httpServer.URL + "/healthz")
	if err != nil {
		t.Fatalf("healthz: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("healthz status = %d", response.StatusCode)
	}

	request, err := http.NewRequest(http.MethodPost, httpServer.URL+"/mcp", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("unauthorized request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", response.StatusCode)
	}
}

func TestProxyHostAllowedWhenAuthenticated(t *testing.T) {
	app, err := New(&fakeProvider{}, "secret", "test", 0)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	httpServer := httptest.NewServer(app.Handler())
	defer httpServer.Close()

	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	transport := &sdk.StreamableClientTransport{
		Endpoint: httpServer.URL + "/mcp",
		HTTPClient: &http.Client{Transport: bearerTransport{
			token: "secret",
			host:  "mcp.example.com",
			base:  http.DefaultTransport,
		}},
		DisableStandaloneSSE: true,
	}

	ctx := context.Background()
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("Connect with proxy Host: %v", err)
	}
	defer session.Close()

	if _, err := session.ListTools(ctx, nil); err != nil {
		t.Fatalf("ListTools with proxy Host: %v", err)
	}
}

func TestSessionIDFallsBackToTransportSession(t *testing.T) {
	request := &sdk.CallToolRequest{
		Params: &sdk.CallToolParamsRaw{Name: "status"},
		Extra: &sdk.RequestExtra{Header: http.Header{
			"Mcp-Session-Id": []string{"transport-1"},
		}},
	}
	if got := sessionID(request); got != "mcp:transport-1" {
		t.Fatalf("sessionID = %q", got)
	}
}

func TestDecodeInput(t *testing.T) {
	input, err := decodeInput(json.RawMessage(`{"text":"hi"}`))
	if err != nil {
		t.Fatalf("decodeInput: %v", err)
	}
	if input.(map[string]any)["text"] != "hi" {
		t.Fatalf("input = %#v", input)
	}

	empty, err := decodeInput(nil)
	if err != nil {
		t.Fatalf("decodeInput(nil): %v", err)
	}
	if input, ok := empty.(map[string]any); !ok || len(input) != 0 {
		t.Fatalf("empty input = %#v", empty)
	}

	null, err := decodeInput(json.RawMessage(`null`))
	if err != nil {
		t.Fatalf("decodeInput(null): %v", err)
	}
	if input, ok := null.(map[string]any); !ok || len(input) != 0 {
		t.Fatalf("null input = %#v", null)
	}
}
