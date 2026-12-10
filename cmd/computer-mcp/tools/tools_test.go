package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
	"github.com/jiaweisky/go-agent-sdk/pkg/computer"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type observeInput struct{}

func TestDefinitionStripsComputerPrefix(t *testing.T) {
	tool := agent.Tool{
		Name:        "computer_observe",
		Description: "observe",
		Parameters:  agent.SchemaForType(reflect.TypeOf(observeInput{})),
	}

	definition := Definition(tool)
	if definition.Name != "observe" {
		t.Fatalf("name = %q, want observe", definition.Name)
	}
	if definition.InputSchema == nil {
		t.Fatal("input schema is nil")
	}
}

type normalizeInput struct {
	Ref string `json:"ref" jsonschema:"Element ref from computer_observe or computer_find."`
}

func TestDefinitionNormalizesNestedDescriptions(t *testing.T) {
	definition := Definition(agent.Tool{
		Name:       "computer_act",
		Parameters: agent.SchemaForType(reflect.TypeOf(normalizeInput{})),
	})

	schema := definition.InputSchema.(map[string]any)
	properties := schema["properties"].(map[string]any)
	ref := properties["ref"].(map[string]any)
	description := ref["description"].(string)
	if strings.Contains(description, "computer_") {
		t.Fatalf("description still contains internal names: %q", description)
	}
}

func TestErrorNormalizesInternalNames(t *testing.T) {
	result := Error(fmt.Errorf("call computer_activate or use /computer allow"))
	text := result.Content[0].(*sdk.TextContent).Text
	if strings.Contains(text, "computer_activate") || strings.Contains(text, "/computer allow") {
		t.Fatalf("error text still contains internal names: %s", text)
	}
	if !strings.Contains(text, "call activate") {
		t.Fatalf("error text was not normalized: %s", text)
	}

	const path = `C:\tools\computer_mcp\routes.json`
	if got := normalizeText(path); got != path {
		t.Fatalf("normalizeText changed a path: %q", got)
	}
}

func TestErrorClassifiesComputerErrors(t *testing.T) {
	result := Error(computer.ErrAppNotAllowed)
	if !result.IsError || len(result.Content) == 0 {
		t.Fatalf("result = %+v", result)
	}

	text, ok := result.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("content = %T", result.Content[0])
	}

	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(text.Text), &body); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if body.Error.Code != "app_not_allowed" {
		t.Fatalf("code = %q, want app_not_allowed", body.Error.Code)
	}
}

func TestErrorClassifiesSurfaceErrors(t *testing.T) {
	cases := map[error]string{
		computer.ErrNeedsElevation: "needs_elevation",
	}

	for err, want := range cases {
		result := Error(err)
		text, ok := result.Content[0].(*sdk.TextContent)
		if !ok {
			t.Fatalf("%v: content = %T", err, result.Content[0])
		}

		var body struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if e := json.Unmarshal([]byte(text.Text), &body); e != nil {
			t.Fatalf("%v: decode: %v", err, e)
		}
		if body.Error.Code != want {
			t.Fatalf("%v: code = %q, want %q", err, body.Error.Code, want)
		}
	}
}

func TestResultScreenshotBecomesImageContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "screen.png")
	if err := os.WriteFile(path, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}

	result := Result(computer.ScreenshotResult{Path: path, MIME: "image/png"})
	if len(result.Content) != 2 {
		t.Fatalf("content = %d, want 2", len(result.Content))
	}

	image, ok := result.Content[1].(*sdk.ImageContent)
	if !ok || image.MIMEType != "image/png" || string(image.Data) != "png" {
		t.Fatalf("image content = %#v", result.Content[1])
	}

	missing := Result(computer.ScreenshotResult{Path: filepath.Join(t.TempDir(), "missing.png"), MIME: "image/png"})
	if !missing.IsError {
		t.Fatalf("missing screenshot result = %+v, want error", missing)
	}
}
