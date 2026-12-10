package computer

import (
	"context"
	"strings"
	"testing"

	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
)

func TestLocateTextFallsBackToAccessibility(t *testing.T) {
	controller := newTestController(t, newFakeBackend())

	matches, err := controller.locateText(context.Background(), "save", 10)
	if err != nil {
		t.Fatalf("locateText: %v", err)
	}
	if len(matches) == 0 {
		t.Fatal("no matches for Save")
	}
	if matches[0].Ref == "" {
		t.Fatalf("match has no ref: %+v", matches[0])
	}
}

func TestClickTextPressesMatchedElement(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)

	result, err := controller.clickTextTool().Handler(context.Background(), clickTextInput{Query: "save"}, agent.ToolContext{})
	if err != nil {
		t.Fatalf("click_text: %v", err)
	}

	out, ok := result.(clickTextOutput)
	if !ok || !out.OK {
		t.Fatalf("result = %#v", result)
	}
	if out.Ref == "" {
		t.Fatalf("output has no ref: %+v", out)
	}

	found := false
	for _, performed := range backend.performed {
		if strings.HasSuffix(performed, ":press") {
			found = true
		}
	}
	if !found {
		t.Fatalf("click_text did not press the matched element: %v", backend.performed)
	}
}
