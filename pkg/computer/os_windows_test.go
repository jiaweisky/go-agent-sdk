//go:build windows

package computer

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestWindowsRoleMapping(t *testing.T) {
	cases := map[int32]string{
		50000: "AXButton",
		50004: "AXTextField",
		50009: "AXMenu",
		50011: "AXMenuItem",
		50019: "AXTab",
		50024: "AXRow",
		50032: "AXWindow",
		50033: "AXGroup",
	}

	for controlType, want := range cases {
		if got := winRole(controlType); got != want {
			t.Fatalf("winRole(%d) = %q, want %q", controlType, got, want)
		}
	}
}

func TestWindowsParseCombo(t *testing.T) {
	strokes, err := winParseCombo("ctrl+shift+a")
	if err != nil {
		t.Fatalf("winParseCombo: %v", err)
	}

	if len(strokes) != 6 {
		t.Fatalf("strokes = %d, want 6", len(strokes))
	}

	want := []winKeyStroke{
		{vk: 0x11},
		{vk: 0x10},
		{vk: 'A'},
		{vk: 'A', up: true},
		{vk: 0x10, up: true},
		{vk: 0x11, up: true},
	}

	for i := range want {
		if strokes[i] != want[i] {
			t.Fatalf("stroke %d = %+v, want %+v", i, strokes[i], want[i])
		}
	}
}

func TestWindowsMatchScore(t *testing.T) {
	if score := winMatchScore("notepad", "notepad", `C:\Windows\notepad.exe`, "Untitled - Notepad"); score != 3 {
		t.Fatalf("exact score = %d, want 3", score)
	}

	if score := winMatchScore("Notepad", "notepad", `C:\Windows\notepad.exe`, "Untitled"); score != 3 {
		t.Fatalf("case-insensitive score = %d, want 3", score)
	}

	if score := winMatchScore("Untitled", "notepad", `C:\Windows\notepad.exe`, "Untitled - Notepad"); score != 1 {
		t.Fatalf("title score = %d, want 1", score)
	}
}

func TestWindowsCandidatePrefersPresentableWindow(t *testing.T) {
	// A CEF proxy helper (wegame.exe) matches the requested name exactly but has
	// an empty accessibility root; the composited host (browser.exe) only matches
	// by title yet owns real pixels. The host must win.
	proxy := winCandidate{score: 3, area: 2400 * 1350, presentable: false}
	host := winCandidate{score: 2, area: 2400 * 1350, presentable: true}

	if !winCandidateBetter(host, proxy) {
		t.Fatal("presentable host should beat a non-presentable proxy")
	}

	if winCandidateBetter(proxy, host) {
		t.Fatal("non-presentable proxy should not beat a presentable host")
	}

	// When both are presentable, the stronger name match wins.
	exact := winCandidate{score: 3, area: 100, presentable: true}
	title := winCandidate{score: 2, area: 5000, presentable: true}

	if !winCandidateBetter(exact, title) {
		t.Fatal("higher match score should win among presentable windows")
	}

	// Same score: the foreground window wins, then the larger one.
	foreground := winCandidate{score: 2, area: 100, foreground: true}
	background := winCandidate{score: 2, area: 9000}

	if !winCandidateBetter(foreground, background) {
		t.Fatal("foreground window should win a score tie")
	}

	larger := winCandidate{score: 2, area: 9000}
	smaller := winCandidate{score: 2, area: 100}

	if !winCandidateBetter(larger, smaller) {
		t.Fatal("larger window should win a foreground tie")
	}
}

func TestWindowsLiveBackend(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the Windows desktop integration test")
	}

	backend, err := NewOSBackend()
	if err != nil {
		t.Fatalf("NewOSBackend: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	window, err := backend.Frontmost(ctx)
	if err != nil {
		t.Fatalf("Frontmost: %v", err)
	}

	if window.PID == 0 {
		t.Fatal("Frontmost returned pid 0")
	}

	scene, err := backend.Snapshot(ctx, window, ScanOptions{})
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	if scene.Count() == 0 {
		t.Fatalf("Snapshot returned no nodes for %q", window.App)
	}

	var target *Node

	scene.Walk(func(node *Node) {
		if target == nil && node.Bounds.W > 0 && node.Bounds.H > 0 && node.Name != "" {
			target = node
		}
	})

	if target != nil {
		hit, hitErr := backend.ElementAt(ctx,
			window.PID,
			int(target.Bounds.X+target.Bounds.W/2),
			int(target.Bounds.Y+target.Bounds.H/2))
		if hitErr != nil {
			t.Fatalf("ElementAt: %v", hitErr)
		}

		if hit.ID == "" {
			t.Fatal("ElementAt returned an empty ref")
		}
	}

	if err := backend.Synthesize(ctx, window.PID, SyntheticEvent{Kind: "key", Combo: "shift"}); err != nil {
		t.Fatalf("Synthesize key: %v", err)
	}

	data, mime, bounds, err := backend.Screenshot(ctx, window)
	if err != nil {
		t.Fatalf("Screenshot: %v", err)
	}

	if len(data) == 0 || mime != "image/png" || bounds == nil {
		t.Fatalf("screenshot = %d bytes, mime=%q bounds=%+v", len(data), mime, bounds)
	}
}

func TestWindowsIntegrityOfSelf(t *testing.T) {
	rid, ok := winIntegrityRID(uint32(os.Getpid()))
	if !ok {
		t.Fatal("winIntegrityRID(self) failed")
	}
	if rid < 0x1000 {
		t.Fatalf("self integrity rid = %#x, want at least Low (0x1000)", rid)
	}

	if err := winElevationBlocked(uint32(os.Getpid())); err != nil {
		t.Fatalf("self must never be elevation-blocked: %v", err)
	}
}

func TestWindowsSystemMetricSignExtend(t *testing.T) {
	cases := []struct {
		raw  uintptr
		want int
	}{
		{1920, 1920},
		{0xFFFFF880, -1920},
		{0, 0},
	}

	for _, tc := range cases {
		if got := winSignExtendMetric(tc.raw); got != tc.want {
			t.Fatalf("winSignExtendMetric(%#x) = %d, want %d", tc.raw, got, tc.want)
		}
	}
}

func TestWindowsShortcutScore(t *testing.T) {
	cases := []struct {
		query string
		base  string
		want  int
	}{
		{"金山词霸", "金山词霸2022", 3},
		{"金山词霸2022", "金山词霸", 1},
		{"Chrome", "Google Chrome", 2},
		{"chrome", "Google Chrome", 2},
		{"Notepad", "Calculator", 0},
	}

	for _, tc := range cases {
		if got := windowsShortcutScore(tc.query, tc.base); got != tc.want {
			t.Fatalf("windowsShortcutScore(%q, %q) = %d, want %d", tc.query, tc.base, got, tc.want)
		}
	}
}
