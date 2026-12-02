//go:build linux

package main

import (
	"testing"
)

func TestParseTSV(t *testing.T) {
	data := []byte("level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext\n" +
		"1\t1\t0\t0\t0\t0\t0\t0\t640\t500\t-1\t\n" +
		"4\t1\t1\t1\t1\t0\t65\t41\t450\t30\t-1\t\n" +
		"5\t1\t1\t1\t1\t1\t65\t41\t46\t20\t96.063751\tThe\n" +
		"5\t1\t1\t1\t1\t2\t128\t42\t89\t24\t95.965691\t(quick)\n" +
		"5\t1\t1\t1\t1\t3\t235\t43\t95\t25\t-1\tignored\n" +
		"5\t1\t1\t1\t1\t4\t240\t44\t95\t25\t80\t\n")

	boxes, err := parseTSV(data)
	if err != nil {
		t.Fatalf("parseTSV: %v", err)
	}

	if len(boxes) != 2 {
		t.Fatalf("boxes = %+v, want 2", boxes)
	}

	first := boxes[0]
	if first.Text != "The" || first.X != 65 || first.Y != 41 || first.Width != 46 ||
		first.Height != 20 || first.Confidence < 0.96 || first.Confidence > 0.97 {
		t.Fatalf("first box = %+v", first)
	}

	if boxes[1].Text != "(quick)" {
		t.Fatalf("second box = %+v", boxes[1])
	}
}

func TestTesseractLanguage(t *testing.T) {
	cases := map[string]string{
		"en":       "eng",
		"en-US":    "eng",
		"zh-Hans":  "chi_sim",
		"zh_CN":    "chi_sim",
		"zh-Hant":  "chi_tra",
		"ja-JP":    "jpn",
		"chi_sim":  "chi_sim",
		"custom-x": "custom-x",
	}

	for input, want := range cases {
		if got := tesseractLanguage(input); got != want {
			t.Errorf("tesseractLanguage(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestLanguageList(t *testing.T) {
	t.Setenv("VISIONOCR_LANGUAGES", "")

	if got := languages(); got != "eng+chi_sim" {
		t.Fatalf("default languages = %q", got)
	}

	t.Setenv("VISIONOCR_LANGUAGES", "en-US, zh-Hans, deu")

	if got := languages(); got != "eng+chi_sim+deu" {
		t.Fatalf("languages = %q", got)
	}
}

func TestPSM(t *testing.T) {
	t.Setenv("VISIONOCR_PSM", "")

	if got := psm(); got != "11" {
		t.Fatalf("default psm = %q", got)
	}

	t.Setenv("VISIONOCR_PSM", "6")

	if got := psm(); got != "6" {
		t.Fatalf("psm = %q", got)
	}
}
