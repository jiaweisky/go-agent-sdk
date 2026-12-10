package computer

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"os"
	"strings"
	"testing"

	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
)

type fakeGrounder struct {
	point Point
	err   error
}

func (f fakeGrounder) Ground(context.Context, []byte, int, int, string) (Point, error) {
	return f.point, f.err
}

func TestParseGroundPoint(t *testing.T) {
	cases := []struct {
		in   string
		x, y int
		ok   bool
	}{
		{"2072,1272", 2072, 1272, true},
		{"(1332, 87)", 1332, 87, true},
		{"x=10 y=20", 10, 20, true},
		{"there is no pair", 0, 0, false},
		{"9999,10", 0, 0, false},
	}
	for _, test := range cases {
		point, err := parseGroundPoint(test.in, 2400, 1350)
		if test.ok {
			if err != nil || point.X != test.x || point.Y != test.y {
				t.Fatalf("%q -> %+v, %v", test.in, point, err)
			}
		} else if err == nil {
			t.Fatalf("%q accepted: %+v", test.in, point)
		}
	}
}

func TestGroundTargetMapsThroughWindow(t *testing.T) {
	backend := newFakeBackend()
	backend.screenshotData = syntheticPNG(t, 800, 400, color.RGBA{R: 10, G: 10, B: 10, A: 255}, nil)
	backend.screenshotBounds = &Rect{W: 800, H: 400}

	controller, err := New(Options{
		Backend:  backend,
		Grounder: fakeGrounder{point: Point{X: 200, Y: 100}},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	point, err := controller.GroundTarget(context.Background(), "启动")
	if err != nil {
		t.Fatalf("GroundTarget: %v", err)
	}
	if point.X != 200 || point.Y != 100 {
		t.Fatalf("point = %+v, want 200,100", point)
	}
}

func TestFindTextGrounderFallback(t *testing.T) {
	backend := newFakeBackend()
	backend.screenshotData = syntheticPNG(t, 800, 400, color.RGBA{R: 10, G: 10, B: 10, A: 255}, nil)
	backend.screenshotBounds = &Rect{W: 800, H: 400}

	controller, err := New(Options{
		Backend:    backend,
		Recognizer: staticRecognizer{blocks: []TextBlock{{Text: "机十"}}},
		Grounder:   fakeGrounder{point: Point{X: 240, Y: 120}},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	controller.screenshotDir = t.TempDir()

	result, err := controller.findTextTool().Handler(context.Background(), findTextInput{Query: "机+酒"}, agent.ToolContext{})
	if err != nil {
		t.Fatalf("find_text: %v", err)
	}
	out, ok := result.(findTextOutput)
	if !ok || len(out.Matches) != 1 {
		t.Fatalf("result = %#v", result)
	}
	got := out.Matches[0]
	if got.Name != "机+酒" || got.Point.X != 240 || got.Point.Y != 120 {
		t.Fatalf("grounded candidate = %+v, want 机+酒 at 240,120", got)
	}
}

// TestKimiGroundFixtures checks the live Moonshot grounding on the fixtures.
// Gated by KIMI_E2E and MOONSHOT_API_KEY.
func TestKimiGroundFixtures(t *testing.T) {
	if os.Getenv("KIMI_E2E") == "" {
		t.Skip("set KIMI_E2E=1 to run against the live Kimi model")
	}
	key := os.Getenv("MOONSHOT_API_KEY")
	if key == "" {
		t.Skip("set MOONSHOT_API_KEY")
	}

	grounder, err := Kimi(key)
	if err != nil {
		t.Fatalf("Kimi: %v", err)
	}

	cases := []struct {
		fixture   string
		query     string
		wantX     int
		wantY     int
		tolerance int
	}{
		{"wegame.png", "启动按钮", 2095, 1272, 100},
		{"qunaer.png", "机+酒", 2505, 766, 160},
	}
	for _, test := range cases {
		data := readOCRFixture(t, test.fixture)
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s: %v", test.fixture, err)
		}
		point, err := grounder.Ground(context.Background(), data, cfg.Width, cfg.Height, test.query)
		if err != nil {
			t.Fatalf("%s: Ground: %v", test.fixture, err)
		}
		if point.X < test.wantX-test.tolerance || point.X > test.wantX+test.tolerance ||
			point.Y < test.wantY-test.tolerance || point.Y > test.wantY+test.tolerance {
			t.Fatalf("%s %q -> %+v, want ~ %d,%d", test.fixture, test.query, point, test.wantX, test.wantY)
		}
	}
}

func TestKimiReadFixture(t *testing.T) {
	if os.Getenv("KIMI_E2E") == "" {
		t.Skip("set KIMI_E2E=1 to run against the live Kimi model")
	}
	key := os.Getenv("MOONSHOT_API_KEY")
	if key == "" {
		t.Skip("set MOONSHOT_API_KEY")
	}

	client, err := Kimi(key)
	if err != nil {
		t.Fatalf("Kimi: %v", err)
	}

	data := readOCRFixture(t, "wegame.png")
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	text, err := client.Read(context.Background(), data, cfg.Width, cfg.Height, "")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !strings.Contains(text, "流放小铺") && !strings.Contains(text, "启动") {
		t.Fatalf("read text missing banner/button: %q", text)
	}
}
