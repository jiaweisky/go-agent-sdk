package tool

import (
	"context"
	"testing"

	"github.com/jiaweisky/go-agent-sdk/pkg/jsonschema"
	"github.com/jiaweisky/go-agent-sdk/pkg/llm/schema"
)

func TestToModelOutputRawUsesRawOutput(t *testing.T) {
	type output struct {
		Name string `json:"name"`
	}

	def := Make(Config[map[string]any, output, any]{
		Output: jsonschema.Raw(map[string]any{}),
		Execute: func(context.Context, map[string]any, Context) (output, error) {
			return output{Name: "shot"}, nil
		},
		ToModelOutputRaw: func(_ map[string]any, out output) []Content {
			name := "shot.png"
			return []Content{
				TextContent{Text: "text:" + out.Name},
				FileContent{Data: "AAAA", MIME: "image/png", Name: &name},
			}
		},
	})

	settled, err := def.rt.settle(context.Background(), schema.ToolCallPart{Name: "t"}, Context{})
	if err != nil {
		t.Fatalf("settle: %v", err)
	}

	var (
		sawText bool
		sawFile bool
	)
	for _, item := range settled.Content {
		switch value := item.(type) {
		case schema.ToolTextContent:
			sawText = value.Text == "text:shot"
		case schema.ToolFileContent:
			sawFile = value.Mime == "image/png" && value.URI == "data:image/png;base64,AAAA"
		}
	}

	if !sawText || !sawFile {
		t.Fatalf("content = %+v, want text and file parts", settled.Content)
	}
}
