package util

import (
	"math"
	"strings"
)

const (
	charsPerToken       = 4
	base64CharsPerToken = 1.5
	base64Marker        = ";base64,"
)

// TokenEstimate estimates the tokens in input. ASCII text is counted at four
// characters per token; each non-ASCII rune counts as one token, which is a
// closer approximation for CJK and other scripts than a flat four characters.
// Base64 payloads in data URIs use a denser ratio because tokenizers split
// them into far more tokens than ordinary ASCII text.
func TokenEstimate(input string) int {
	ascii := 0
	other := 0
	base64 := 0

	for input != "" {
		index := strings.Index(input, "data:")
		if index < 0 {
			a, o := countText(input)
			ascii += a
			other += o
			break
		}

		a, o := countText(input[:index])
		ascii += a
		other += o
		input = input[index:]

		marker := strings.Index(input, base64Marker)
		if marker < 0 {
			a, o := countText(input)
			ascii += a
			other += o
			break
		}

		payloadStart := marker + len(base64Marker)
		a, o = countText(input[:payloadStart])
		ascii += a
		other += o

		payloadEnd := payloadStart
		for payloadEnd < len(input) && isBase64Char(input[payloadEnd]) {
			payloadEnd++
		}
		base64 += payloadEnd - payloadStart
		input = input[payloadEnd:]
	}

	estimated := float64(ascii)/charsPerToken + float64(other) + float64(base64)/base64CharsPerToken

	return int(math.Max(0, math.Round(estimated)))
}

func countText(input string) (ascii, other int) {
	for _, r := range input {
		if r < 0x80 {
			ascii++
		} else {
			other++
		}
	}

	return ascii, other
}

func isBase64Char(b byte) bool {
	return b >= 'A' && b <= 'Z' ||
		b >= 'a' && b <= 'z' ||
		b >= '0' && b <= '9' ||
		b == '+' || b == '/' || b == '=' ||
		b == '-' || b == '_'
}
