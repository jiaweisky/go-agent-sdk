package util

import (
	"strings"
	"testing"
)

func TestTokenEstimate(t *testing.T) {
	cases := map[string]int{
		"":         0,
		"a":        0,
		"ab":       1,
		"abcd":     1,
		"abcde":    1,
		"abcdef":   2,
		"abcdefgh": 2,
		"你好":       2,
		"🙂":        1,
	}
	for input, want := range cases {
		if got := TokenEstimate(input); got != want {
			t.Fatalf("TokenEstimate(%q) = %d, want %d", input, got, want)
		}
	}
}

func TestTokenEstimateBase64DataURI(t *testing.T) {
	payload := strings.Repeat("A", 6_000)
	input := "data:image/png;base64," + payload

	if got, want := TokenEstimate(input), 4_006; got != want {
		t.Fatalf("TokenEstimate(base64) = %d, want %d", got, want)
	}

	plain := strings.Repeat("A", len(input))
	if TokenEstimate(input) <= TokenEstimate(plain) {
		t.Fatalf("base64 estimate %d should exceed plain estimate %d", TokenEstimate(input), TokenEstimate(plain))
	}
}
