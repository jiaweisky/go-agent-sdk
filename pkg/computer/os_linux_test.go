//go:build linux

package computer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/xgb/xproto"
)

func TestLXRole(t *testing.T) {
	multiline := lxStates{1 << lxStateMultiLine}

	cases := []struct {
		name  string
		state lxStates
		want  string
	}{
		{"push button", nil, "AXButton"},
		{"entry", nil, "AXTextField"},
		{"entry", multiline, "AXTextArea"},
		{"text", nil, "AXTextField"},
		{"text", multiline, "AXTextArea"},
		{"terminal", nil, "AXGroup"},
		{"label", nil, "AXStaticText"},
		{"page tab", nil, "AXTab"},
		{"spin button", nil, "AXSlider"},
		{"scroll pane", nil, "AXScrollArea"},
		{"frame", nil, "AXWindow"},
		{"something-new", nil, "AXUnknown"},
	}

	for _, test := range cases {
		if got := lxRole(test.name, test.state); got != test.want {
			t.Errorf("lxRole(%q) = %q, want %q", test.name, got, test.want)
		}
	}
}

func TestLXActions(t *testing.T) {
	if got := lxActions("AXButton"); len(got) != 1 || got[0] != "AXPress" {
		t.Fatalf("AXButton actions = %v", got)
	}

	combo := strings.Join(lxActions("AXComboBox"), ",")
	if combo != "AXPress,AXShowMenu" {
		t.Fatalf("AXComboBox actions = %q", combo)
	}

	if got := lxActions("AXWindow"); got != nil {
		t.Fatalf("AXWindow actions = %v, want nil", got)
	}
}

func TestLXParseCombo(t *testing.T) {
	combo, err := lxParseCombo("ctrl+shift+t")
	if err != nil {
		t.Fatalf("parse ctrl+shift+t: %v", err)
	}

	if combo.Key != 't' {
		t.Fatalf("key = %#x, want t", combo.Key)
	}

	if len(combo.Modifiers) != 2 || combo.Modifiers[0] != lxKeysymControl ||
		combo.Modifiers[1] != lxKeysymShift {
		t.Fatalf("modifiers = %v", combo.Modifiers)
	}

	combo, err = lxParseCombo("cmd+f5")
	if err != nil {
		t.Fatalf("parse cmd+f5: %v", err)
	}

	if len(combo.Modifiers) != 1 || combo.Modifiers[0] != lxKeysymControl {
		t.Fatalf("cmd modifiers = %v", combo.Modifiers)
	}

	if combo.Key != 0xffbe+4 {
		t.Fatalf("f5 key = %#x", combo.Key)
	}

	for _, bad := range []string{"", "ctrl+", "hyper+x", "ctrl+notakey"} {
		if _, err := lxParseCombo(bad); err == nil {
			t.Errorf("lxParseCombo(%q) succeeded, want error", bad)
		}
	}
}

func TestLXKeysymForRune(t *testing.T) {
	cases := map[rune]xproto.Keysym{
		'a':    'a',
		'A':    'A',
		' ':    0x20,
		'\n':   lxKeysymReturn,
		'\t':   lxKeysymTab,
		'\b':   lxKeysymBackspace,
		'\x01': 0,
		'中':    0x01000000 | '中',
	}

	for value, want := range cases {
		if got := lxKeysymForRune(value); got != want {
			t.Errorf("lxKeysymForRune(%q) = %#x, want %#x", value, got, want)
		}
	}
}

func TestLXMatchScore(t *testing.T) {
	info := lxWindow{App: "Gedit", BundleID: "org.gnome.gedit", Class: "Gedit", Title: "notes.txt - gedit"}

	cases := map[string]int{
		"gedit":             3,
		"org.gnome.gedit":   3,
		"notes.txt - gedit": 2,
		"notes":             1,
		"firefox":           0,
	}

	for query, want := range cases {
		if got := lxMatchScore(strings.ToLower(query), info); got != want {
			t.Errorf("lxMatchScore(%q) = %d, want %d", query, got, want)
		}
	}
}

func TestDesktopEntryScore(t *testing.T) {
	cases := []struct {
		query string
		file  string
		name  string
		want  int
	}{
		{"gedit", "org.gnome.gedit.desktop", "Text Editor", 2},
		{"text editor", "org.gnome.gedit.desktop", "Text Editor", 4},
		{"edit", "org.gnome.gedit.desktop", "Text Editor", 2},
		{"zzz", "org.gnome.gedit.desktop", "Text Editor", 0},
	}

	for _, test := range cases {
		if got := desktopEntryScore(test.query, test.file, test.name); got != test.want {
			t.Errorf("desktopEntryScore(%q, %q, %q) = %d, want %d",
				test.query, test.file, test.name, got, test.want)
		}
	}
}

func TestSplitExec(t *testing.T) {
	got := splitExec(`/usr/bin/gedit --new-window "%U"`)
	want := []string{"/usr/bin/gedit", "--new-window", "%U"}

	if len(got) != len(want) {
		t.Fatalf("splitExec = %v, want %v", got, want)
	}

	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("splitExec = %v, want %v", got, want)
		}
	}
}

func TestLXPixelAndChannel(t *testing.T) {
	line := []byte{0x33, 0x22, 0x11, 0x44}

	pixel := lxPixel(line, 0, 32, true)
	if pixel != 0x44112233 {
		t.Fatalf("pixel = %#x", pixel)
	}

	if got := lxChannel(0x00ff0000, 0x00ff0000); got != 255 {
		t.Fatalf("red channel = %d", got)
	}

	if got := lxChannel(0x00008000, 0x0000ff00); got != 128 {
		t.Fatalf("green channel = %d", got)
	}

	if got := lxChannel(0x123456, 0); got != 0 {
		t.Fatalf("zero mask channel = %d", got)
	}
}

func TestRectanglesOverlap(t *testing.T) {
	if !rectanglesOverlap(Rect{X: 0, Y: 0, W: 100, H: 100}, Rect{X: 50, Y: 50, W: 100, H: 100}) {
		t.Fatal("expected overlap")
	}

	if rectanglesOverlap(Rect{X: 0, Y: 0, W: 10, H: 10}, Rect{X: 100, Y: 100, W: 10, H: 10}) {
		t.Fatal("expected no overlap")
	}

	if rectanglesOverlap(Rect{}, Rect{X: 1, Y: 1, W: 1, H: 1}) {
		t.Fatal("empty rect must not overlap")
	}
}

func TestTruncateText(t *testing.T) {
	if got := truncateText("abcdef", 3); got != "abc" {
		t.Fatalf("truncateText = %q", got)
	}

	if got := truncateText("abc", 10); got != "abc" {
		t.Fatalf("truncateText = %q", got)
	}
}

func TestLXDelta(t *testing.T) {
	if got := lxDelta(map[string]any{"delta": 3}); got != 3 {
		t.Fatalf("int delta = %d", got)
	}

	if got := lxDelta(map[string]any{"delta": float64(-2)}); got != -2 {
		t.Fatalf("float delta = %d", got)
	}

	if got := lxDelta(nil); got != 0 {
		t.Fatalf("missing delta = %d", got)
	}
}

func TestLXKeymapFindOnlyDirectLevels(t *testing.T) {
	km := &lxKeymap{
		min: 8,
		max: 9,
		per: 4,
		values: []xproto.Keysym{
			'a', 'A', 0, 0,
			0, 0, '@', 0,
		},
	}

	keycode, shift, ok := km.find('a')
	if !ok || keycode != 8 || shift {
		t.Fatalf("find(a) = %d shift=%v ok=%v", keycode, shift, ok)
	}

	keycode, shift, ok = km.find('A')
	if !ok || keycode != 8 || !shift {
		t.Fatalf("find(A) = %d shift=%v ok=%v", keycode, shift, ok)
	}

	if _, _, ok := km.find('@'); ok {
		t.Fatal("find(@) found a level-3 keysym; expected remap fallback")
	}
}

func TestLXStateCheckedBit(t *testing.T) {
	if !(lxStates{1 << 4}).has(lxStateChecked) {
		t.Fatalf("lxStateChecked = %d, want AT-SPI checked (4)", lxStateChecked)
	}

	if (lxStates{1 << 3}).has(lxStateChecked) {
		t.Fatalf("lxStateChecked = %d matches AT-SPI busy bit", lxStateChecked)
	}
}

func TestStartCommandSurvivesContextCancel(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, "alive.txt")
	script := filepath.Join(dir, "app.sh")

	body := "#!/bin/sh\nsleep 0.2\nprintf alive > " + output + "\n"
	if err := os.WriteFile(script, []byte(body), 0755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	if err := startCommand(ctx, script); err != nil {
		t.Fatalf("startCommand: %v", err)
	}
	cancel()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(output); err == nil && string(data) == "alive" {
			return
		}

		time.Sleep(50 * time.Millisecond)
	}

	t.Fatal("launched command was killed with its context")
}
