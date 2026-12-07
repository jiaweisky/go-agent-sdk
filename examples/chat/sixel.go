package main

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"strings"

	"golang.org/x/term"
)

const sixelLevels = 6

func supportsSixel() bool {
	if !term.IsTerminal(int(os.Stdout.Fd())) {
		return false
	}

	return osGetenv("WT_SESSION") != "" || strings.Contains(strings.ToLower(osGetenv("TERM")), "sixel")
}

var osGetenv = func(key string) string {
	return os.Getenv(key)
}

func renderSixel(img image.Image) string {
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 {
		return ""
	}

	var out strings.Builder
	out.WriteString("\x1bPq")
	fmt.Fprintf(&out, "\"1;1;%d;%d", width, height)
	for index := 0; index < sixelLevels*sixelLevels*sixelLevels; index++ {
		r, g, b := sixelPaletteColor(index)
		fmt.Fprintf(&out, "#%d;2;%d;%d;%d", index, r, g, b)
	}

	for top := 0; top < height; top += 6 {
		colors := make(map[int][]byte)
		for x := 0; x < width; x++ {
			for y := 0; y < 6; y++ {
				py := top + y
				if py >= height {
					continue
				}

				index := sixelIndex(img.At(bounds.Min.X+x, bounds.Min.Y+py))
				row, ok := colors[index]
				if !ok {
					row = make([]byte, width)
					colors[index] = row
				}
				row[x] |= 1 << y
			}
		}

		keys := make([]int, 0, len(colors))
		for index := range colors {
			keys = append(keys, index)
		}
		sortInts(keys)

		for _, index := range keys {
			row := colors[index]
			fmt.Fprintf(&out, "#%d", index)
			writeSixelRow(&out, row)
			out.WriteByte('$')
		}
		out.WriteByte('-')
	}
	out.WriteString("\x1b\\")

	return out.String()
}

func sixelPaletteColor(index int) (int, int, int) {
	b := index % sixelLevels
	g := (index / sixelLevels) % sixelLevels
	r := index / (sixelLevels * sixelLevels)

	value := func(level int) int {
		return level * 100 / (sixelLevels - 1)
	}

	return value(r), value(g), value(b)
}

func sixelIndex(c color.Color) int {
	nrgba := color.NRGBAModel.Convert(c).(color.NRGBA)
	alpha := uint32(nrgba.A)
	blend := func(value uint8) uint8 {
		return uint8((uint32(value)*alpha + 255*(255-alpha)) / 255)
	}

	level := func(value uint8) int {
		return int(uint32(value) * (sixelLevels - 1) / 255)
	}

	return level(blend(nrgba.R))*sixelLevels*sixelLevels +
		level(blend(nrgba.G))*sixelLevels +
		level(blend(nrgba.B))
}

func writeSixelRow(out *strings.Builder, row []byte) {
	last := len(row) - 1
	for last >= 0 && row[last] == 0 {
		last--
	}
	if last < 0 {
		return
	}

	for x := 0; x <= last; {
		ch := byte('?') + row[x]
		run := 1
		for x+run <= last && byte('?')+row[x+run] == ch {
			run++
		}
		if run > 1 {
			fmt.Fprintf(out, "!%d%c", run, ch)
		} else {
			out.WriteByte(ch)
		}
		x += run
	}
}

func sortInts(values []int) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}
