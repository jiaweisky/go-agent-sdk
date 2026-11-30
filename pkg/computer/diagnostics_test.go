package computer

import (
	"strings"
	"testing"
)

func TestSliderResultHint(t *testing.T) {
	result := &SliderResult{
		Piece:      Point{X: 10, Y: 20},
		Gap:        Point{X: 110, Y: 20},
		From:       Point{X: 30, Y: 40},
		To:         Point{X: 130, Y: 40},
		DeltaPx:    100,
		Gain:       0.5,
		Confidence: 0.9,
		Status:     CaptchaRejected,
	}

	hint := sliderResultHint(result)
	for _, want := range []string{
		"piece (10,20)", "gap (110,20)", "drag (30,40)->(130,40)",
		"delta=100", "gain=0.50", "confidence=0.90", "rejected", "to.x",
	} {
		if !strings.Contains(hint, want) {
			t.Fatalf("hint %q missing %q", hint, want)
		}
	}
}

func TestPickResultHint(t *testing.T) {
	result := &PickResult{
		Icons:      []Point{{X: 10, Y: 20}, {X: 30, Y: 40}},
		Scores:     []float64{0.9, 0.7},
		Confidence: 0.7,
		Confirm:    &Point{X: 50, Y: 60},
		Status:     CaptchaRejected,
	}

	hint := pickResultHint(result)
	for _, want := range []string{
		"confidence=0.70", "#1=(10,20) score=0.90", "#2=(30,40) score=0.70",
		"confirm=(50,60)", "rejected", "badges",
	} {
		if !strings.Contains(hint, want) {
			t.Fatalf("hint %q missing %q", hint, want)
		}
	}

	if got := pickResultHint(&PickResult{Status: CaptchaSolved}); got != "" {
		t.Fatalf("solved hint = %q, want empty", got)
	}
}
