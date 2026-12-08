package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/term"
)

// Raw-mode key codes (ASCII control codes) and escape-sequence finals.
const (
	keyCtrlA     = 1  // ^A: move to line start
	keyCtrlC     = 3  // ^C: reserved for terminal copy; do not consume
	keyCtrlD     = 4  // ^D: exit on empty line
	keyCtrlE     = 5  // ^E: move to line end
	keyCtrlH     = 8  // ^H: backspace
	keyCtrlU     = 21 // ^U: clear line
	keyCtrlV     = 22 // ^V: paste the system clipboard
	keyCtrlW     = 23 // ^W: delete word
	keyEsc       = 27 // ESC: exit (or start of a sequence)
	keyBackspace = 127
	keyEnter     = '\r'
	keyLF        = '\n'
	keySpace     = ' '

	keyUp    = 'A'
	keyDown  = 'B'
	keyRight = 'C'
	keyLeft  = 'D'
	keyEnd   = 'F'
	keyHome  = 'H'
	keyTilde = '~'

	// Numeric parameters of ESC[n~ sequences.
	seqHome   = '1'
	seqDelete = '3'
	seqEnd    = '4'
)

// Buffering and refresh intervals.
const (
	// stdinQueue is the rune buffer on each stdin stream: enough for typing
	// ahead, and never a blocking point for the reader.
	stdinQueue = 64
	// watchTick is the status-line refresh interval (spinner animation).
	watchTick = 100 * time.Millisecond
	// pasteDeliveryTimeout bounds a blocking paste send when no input consumer
	// is active, so stdin cannot wedge forever.
	pasteDeliveryTimeout = 2 * time.Second
	// interruptWindow is how long a first Esc stays armed, so that pressing Esc
	// again within it interrupts the turn.
	interruptWindow = 5 * time.Second
)

// console owns terminal input and output. On a TTY it runs a raw-mode,
// width-aware line editor so backspace/delete work for CJK as well as ASCII,
// independent of the terminal's erase character.
type console struct {
	mu       sync.Mutex
	promptMu sync.Mutex
	editor   *editor
	reader   *bufio.Reader
	// keys streams raw runes from stdin on a TTY so the turn loop can watch
	// for Esc while a turn is running. Nil on a non-TTY.
	keys chan rune
	// edit streams the runes typed while a line editor owns stdin (the main
	// prompt or a permission/question prompt). Non-nil exactly when keys is.
	edit chan rune
	// prompting is set while a line editor owns stdin, so incoming runes are
	// routed to the editor and the status line is not drawn over the prompt.
	prompting   atomic.Bool
	out         io.Writer
	focusMu     sync.Mutex
	focusWindow uintptr
	focusActive bool

	// status is the live status line drawn at the bottom (e.g. a spinner +
	// running subagents). statusDrawn tracks whether it is currently on screen;
	// lineStart tracks whether the cursor sits at column 0 so the status line
	// can be redrawn without clobbering a partial line.
	status      string
	statusDrawn bool
	lineStart   bool
	// pasteMu protects onPaste, which is installed after the stdin reader starts.
	pasteMu sync.Mutex
	// onPaste handles Ctrl+V and an empty bracketed paste by reading the
	// system clipboard (image or text). It is set once the chat exists.
	onPaste func()
	// draft is the steering input typed while a turn runs, shown in the status
	// line and submitted with Enter.
	draft []rune
}

func newConsole() (*console, func(), error) {
	fd := int(os.Stdin.Fd())
	c := &console{out: os.Stdout, lineStart: true}
	if !term.IsTerminal(fd) {
		c.reader = bufio.NewReader(os.Stdin)
		return c, func() {}, nil
	}
	state, err := term.MakeRaw(fd)
	if err != nil {
		return nil, nil, err
	}
	// Ask the terminal to wrap pastes in ESC[200~ ... ESC[201~. The empty paste
	// case is how an image-only clipboard is delivered: terminals cannot put
	// image bytes in the paste stream.
	fmt.Fprint(os.Stdout, "\x1b[?2004h")
	c.keys = make(chan rune, stdinQueue)
	c.edit = make(chan rune, stdinQueue)
	go c.readStdin()
	c.editor = &editor{
		in:  &chanRuneReader{keys: c.edit},
		out: os.Stdout,
		width: func() int {
			if columns, _, err := term.GetSize(fd); err == nil {
				return columns
			}
			return 0
		},
	}
	c.out = crlfWriter{os.Stdout}
	c.editor.out = c.out
	return c, func() {
		fmt.Fprint(os.Stdout, "\x1b[?2004l")
		_ = term.Restore(fd, state)
	}, nil
}

// readStdin is the only goroutine that reads stdin, and it routes every rune to
// exactly one owner: the line editor while a prompt is active, the turn watcher
// otherwise. Handing out runes here — instead of letting both consumers read the
// same channel — is what stops the turn watcher from swallowing a keystroke that
// was meant for a prompt: a lost "n" reaches interactivePermission as an empty
// answer, which defaults to allow.
func (c *console) readStdin() {
	reader := bufio.NewReader(os.Stdin)
	for {
		r, _, err := reader.ReadRune()
		if err != nil {
			close(c.keys)
			close(c.edit)
			return
		}
		if r == keyEsc && consumePasteStart(reader) {
			c.readPaste(reader)
			continue
		}
		// Some terminals send ^V instead of a paste event. Read the clipboard
		// ourselves rather than dropping the key.
		if r == keyCtrlV {
			c.requestPaste()
			continue
		}
		// Alt+V is the explicit fast paste path on Windows terminals that
		// intercept Ctrl+V for text.
		if r == keyEsc && consumeAltPaste(reader) {
			c.requestPaste()
			continue
		}
		c.deliver(r)
	}
}

const (
	pasteStart = "[200~"
	pasteEnd   = "[201~"
	// pasteSequenceWait lets a terminal split ESC[200~ across writes. A lone
	// Esc still only waits this long before it is handed to the editor.
	pasteSequenceWait = 30 * time.Millisecond
)

// consumeAltPaste consumes the v of ESC v, the Windows fast-paste shortcut.
func consumeAltPaste(reader *bufio.Reader) bool {
	if reader.Buffered() < 1 {
		return false
	}
	prefix, err := reader.Peek(1)
	if err != nil || string(prefix) != "v" {
		return false
	}
	_, _ = reader.Discard(1)
	return true
}

// consumePasteStart consumes the rest of ESC[200~ after the leading Esc has
// already been read. The sequence usually arrives in one write, so checking the
// buffered bytes avoids delaying a lone Esc.
func consumePasteStart(reader *bufio.Reader) bool {
	if !waitBuffered(reader, 1) {
		return false
	}
	first, err := reader.Peek(1)
	if err != nil || first[0] != '[' {
		return false
	}
	if !waitBuffered(reader, len(pasteStart)) {
		return false
	}
	prefix, err := reader.Peek(len(pasteStart))
	if err != nil || string(prefix) != pasteStart {
		return false
	}
	_, _ = reader.Discard(len(pasteStart))
	return true
}

func waitBuffered(reader *bufio.Reader, n int) bool {
	deadline := time.Now().Add(pasteSequenceWait)
	for reader.Buffered() < n {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(time.Millisecond)
	}
	return true
}

// readPaste reads a bracketed paste body and dispatches it. Empty content is an
// image-only clipboard paste; text is inserted through the normal input path.
func (c *console) readPaste(reader *bufio.Reader) {
	var body strings.Builder
	for {
		r, _, err := reader.ReadRune()
		if err != nil {
			c.handlePaste(body.String())
			return
		}
		if r == keyEsc && consumePasteEnd(reader) {
			c.handlePaste(body.String())
			return
		}
		body.WriteRune(r)
	}
}

func consumePasteEnd(reader *bufio.Reader) bool {
	// We are already inside a paste, so waiting for the whole terminator is
	// safe even when it crosses a buffer boundary.
	prefix, err := reader.Peek(len(pasteEnd))
	if err != nil || string(prefix) != pasteEnd {
		return false
	}
	_, _ = reader.Discard(len(pasteEnd))
	return true
}

func (c *console) handlePaste(text string) {
	if text == "" {
		c.requestPaste()
		return
	}
	c.pasteText(text)
}

// pasteText inserts text into whichever input owner is active. Unlike normal
// keystrokes, a paste must not be silently truncated when the 64-rune queue is
// full, so wait for the consumer to drain it. The timeout only matters when no
// prompt or turn is reading input.
//
// Line breaks fold to spaces: the editor treats Enter as submit, so a multi-line
// paste would otherwise submit early and orphan the rest of the text.
func (c *console) pasteText(text string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	for _, r := range text {
		if r == '\n' {
			r = ' '
		}
		if !c.deliverPaste(r) {
			return
		}
	}
}

func (c *console) deliverPaste(r rune) bool {
	ch := c.keys
	if c.prompting.Load() {
		ch = c.edit
	}
	select {
	case ch <- r:
		return true
	case <-time.After(pasteDeliveryTimeout):
		return false
	}
}

// setPasteHandler installs the clipboard reader used for Ctrl+V and image paste.
func (c *console) setPasteHandler(handler func()) {
	c.pasteMu.Lock()
	c.onPaste = handler
	c.pasteMu.Unlock()
}

func (c *console) requestPaste() {
	c.pasteMu.Lock()
	handler := c.onPaste
	c.pasteMu.Unlock()
	if handler == nil {
		return
	}
	// Run every paste off the stdin reader. A prompt can acquire console.mu
	// between this call and the handler's write, and the handler cannot be
	// allowed to block the only goroutine that feeds the prompt's editor.
	go handler()
}

// deliver routes one raw stdin rune to its owner.
func (c *console) deliver(r rune) {
	if c.prompting.Load() {
		enqueue(c.edit, r)
		return
	}
	enqueue(c.keys, r)
}

// enqueue queues r, dropping it when the queue is full: stdin must never block
// the reader, which would also stop interrupts from being delivered.
func enqueue(ch chan rune, r rune) {
	select {
	case ch <- r:
	default:
	}
}

// interruptAction is why watchInterrupt stopped watching a running turn.
type interruptAction int

const (
	// interruptNone: the turn finished on its own.
	interruptNone interruptAction = iota
	// interruptAbort: Esc was pressed twice; the turn was aborted and the chat
	// continues.
	interruptAbort
)

// watchInterrupt waits until done closes or the user interrupts the turn. A
// first Esc arms the interrupt and calls onArm(true) so the UI can prompt for a
// second press; a second Esc within interruptWindow aborts the turn and keeps
// the chat alive. Ctrl+C is reserved for the terminal copy shortcut. Text typed while
// the turn runs is buffered and submitted to steer on Enter. onTick (if non-nil)
// is called about every watchTick with a monotonically increasing frame counter,
// so callers can animate a spinner.
//
// Runes typed while a prompt owns stdin are routed to the editor by readStdin,
// so the watcher only ever sees keys meant for the turn it is watching.
func (c *console) watchInterrupt(
	done <-chan struct{},
	abort func(),
	steer func(string),
	onTick func(int),
	onArm func(bool),
) interruptAction {
	ticker := time.NewTicker(watchTick)
	defer ticker.Stop()
	frame := 0
	tick := func() {
		if onTick != nil {
			frame++
			onTick(frame)
		}
	}

	if c.keys == nil {
		for {
			select {
			case <-done:
				return interruptNone
			case <-ticker.C:
				tick()
			}
		}
	}

	watcher := newTurnWatcher(c, abort, steer, onArm)
	defer watcher.close()
	for {
		if r, ok := watcher.next(); ok {
			if action, stop := watcher.handle(r); stop {
				return action
			}
			continue
		}
		select {
		case <-done:
			return interruptNone
		case <-ticker.C:
			tick()
		case <-watcher.armTimeout:
			watcher.armTimeout = nil
			watcher.disarm()
		case r, ok := <-c.keys:
			if !ok {
				<-done
				return interruptNone
			}
			if action, stop := watcher.handle(r); stop {
				return action
			}
		}
	}
}

// write appends normal output above the status line.
// setFocusWindow records the window to restore at the end of a turn.
func (c *console) setFocusWindow(window uintptr) {
	c.focusMu.Lock()
	defer c.focusMu.Unlock()

	c.focusWindow = window
	c.focusActive = true
}

// restoreFocus returns to the recorded window while a turn is active.
func (c *console) restoreFocus() {
	c.focusMu.Lock()
	window := c.focusWindow
	active := c.focusActive
	c.focusMu.Unlock()

	if active {
		restoreFocusWindow(window)
	}
}

// clearFocusWindow stops restoring a window after the turn ends.
func (c *console) clearFocusWindow() {
	c.focusMu.Lock()
	defer c.focusMu.Unlock()

	c.focusActive = false
	c.focusWindow = 0
}

func (c *console) write(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.eraseStatusLocked()
	if c.prompting.Load() && c.editor != nil && c.editor.notify(s) {
		return
	}
	fmt.Fprint(c.out, s)
	if s != "" {
		c.lineStart = strings.HasSuffix(s, "\n")
	}
	c.drawStatusLocked()
}

// setStatus updates the bottom status line in place. An empty string clears it.
func (c *console) setStatus(status string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if status == c.status && (c.statusDrawn || status == "") {
		return
	}
	c.eraseStatusLocked()
	c.status = status
	c.drawStatusLocked()
}

func (c *console) eraseStatusLocked() {
	if c.statusDrawn {
		fmt.Fprint(c.out, "\r\x1b[2K")
		c.statusDrawn = false
	}
}

// drawStatusLocked redraws the status line, but only when it is safe: on a TTY,
// at the start of a line, and not while a prompt owns the line. The steering
// draft, if any, is appended so the user sees what will be sent on Enter.
func (c *console) drawStatusLocked() {
	if !c.lineStart || c.editor == nil || c.prompting.Load() {
		return
	}
	line := c.status
	if len(c.draft) > 0 {
		label := "steer: " + string(c.draft)
		if line == "" {
			line = dim + label + reset
		} else {
			line += dim + " · " + label + reset
		}
	}
	if line == "" {
		return
	}
	fmt.Fprint(c.out, line)
	c.statusDrawn = true
}

// prompt reads one line of input with the line editor. The returned line is
// trimmed (on both the TTY and the piped path), so callers can compare it to a
// command or test it for emptiness.
func (c *console) prompt(prompt string) (string, error) {
	// Serialize prompts without holding c.mu while the editor waits for input:
	// console.write must remain available so a clipboard notice can be printed
	// above the prompt and the prompt redrawn.
	c.promptMu.Lock()
	c.prompting.Store(true)

	c.mu.Lock()
	c.eraseStatusLocked()
	c.mu.Unlock()

	defer func() {
		c.prompting.Store(false)

		c.mu.Lock()
		// The editor wrote directly to the terminal; the next status update
		// redraws from a clean line.
		c.statusDrawn = false
		c.lineStart = true
		c.mu.Unlock()

		c.promptMu.Unlock()
	}()

	if c.editor != nil {
		line, err := c.editor.readLine(prompt)
		return strings.TrimSpace(line), err
	}
	fmt.Fprint(c.out, prompt)
	line, err := c.reader.ReadString('\n')
	return strings.TrimSpace(line), err
}

// crlfWriter converts bare newlines to CRLF for raw-mode output.
type crlfWriter struct{ w io.Writer }

func (w crlfWriter) Write(p []byte) (int, error) {
	out := make([]byte, 0, len(p)+8)
	for _, b := range p {
		if b == '\n' {
			out = append(out, '\r', '\n')
		} else {
			out = append(out, b)
		}
	}
	if _, err := w.w.Write(out); err != nil {
		return 0, err
	}
	return len(p), nil
}
