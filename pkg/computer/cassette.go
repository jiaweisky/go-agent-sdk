package computer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
)

// Cassette frame kinds.
const (
	frameFrontmost  = "frontmost"
	frameFind       = "find"
	frameActivate   = "activate"
	frameSnapshot   = "snapshot"
	frameElementAt  = "elementAt"
	frameSynthesize = "synthesize"
	framePerform    = "perform"
	frameScreenshot = "screenshot"
)

// Frame is one recorded Backend call. Record writes frames as JSON lines and
// Replay consumes them in order.
type Frame struct {
	Kind      string          `json:"kind"`
	App       string          `json:"app,omitempty"`
	PID       int             `json:"pid,omitempty"`
	X         int             `json:"x,omitempty"`
	Y         int             `json:"y,omitempty"`
	Ref       string          `json:"ref,omitempty"`
	Action    string          `json:"action,omitempty"`
	Args      map[string]any  `json:"args,omitempty"`
	Window    *Window         `json:"window,omitempty"`
	Scene     *Scene          `json:"scene,omitempty"`
	Node      *Node           `json:"node,omitempty"`
	Synthetic *SyntheticEvent `json:"synthetic,omitempty"`
	Bounds    *Rect           `json:"bounds,omitempty"`
	MIME      string          `json:"mime,omitempty"`
	Data      []byte          `json:"data,omitempty"`
	Err       string          `json:"err,omitempty"`
}

// Recorder records every Backend call to a cassette file, so a real session can
// be replayed later without a GUI.
type Recorder struct {
	backend Backend
	mu      sync.Mutex
	enc     *json.Encoder
	file    *os.File
	err     error
}

// Record wraps backend and writes its calls to path as JSON lines.
func Record(backend Backend, path string) (*Recorder, error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}

	return &Recorder{backend: backend, enc: json.NewEncoder(file), file: file}, nil
}

// Close releases the cassette file, the wrapped backend, and reports the first error.
func (r *Recorder) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	err := r.file.Close()
	if r.err != nil {
		err = r.err
	}

	if closer, ok := r.backend.(backendCloser); ok {
		if closeErr := closer.Close(); err == nil {
			err = closeErr
		}
	}

	return err
}

func (r *Recorder) write(frame Frame) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.err != nil {
		return
	}

	r.err = r.enc.Encode(frame)
}

func (r *Recorder) Frontmost(ctx context.Context) (*Window, error) {
	window, err := r.backend.Frontmost(ctx)
	r.write(Frame{Kind: frameFrontmost, Window: window, Err: errText(err)})

	return window, err
}

func (r *Recorder) Find(ctx context.Context, app string) (*Window, error) {
	window, err := r.backend.Find(ctx, app)
	r.write(Frame{Kind: frameFind, App: app, Window: window, Err: errText(err)})

	return window, err
}

func (r *Recorder) Activate(ctx context.Context, pid int) error {
	err := r.backend.Activate(ctx, pid)
	r.write(Frame{Kind: frameActivate, PID: pid, Err: errText(err)})

	return err
}

func (r *Recorder) activateWindow(ctx context.Context, window *Window) error {
	if window == nil {
		return ErrNoWindow
	}

	var err error
	if activator, ok := r.backend.(windowActivator); ok {
		err = activator.activateWindow(ctx, window)
	} else {
		err = r.backend.Activate(ctx, window.PID)
	}
	r.write(Frame{Kind: frameActivate, PID: window.PID, Err: errText(err)})

	return err
}

func (r *Recorder) Snapshot(ctx context.Context, w *Window, opts ScanOptions) (*Scene, error) {
	scene, err := r.backend.Snapshot(ctx, w, opts)
	r.write(Frame{Kind: frameSnapshot, Window: w, Scene: scene, Err: errText(err)})

	return scene, err
}

func (r *Recorder) ElementAt(ctx context.Context, pid, x, y int) (*Node, error) {
	node, err := r.backend.ElementAt(ctx, pid, x, y)
	r.write(Frame{Kind: frameElementAt, PID: pid, X: x, Y: y, Node: node, Err: errText(err)})

	return node, err
}

func (r *Recorder) Synthesize(ctx context.Context, pid int, event SyntheticEvent) error {
	err := r.backend.Synthesize(ctx, pid, event)
	r.write(Frame{Kind: frameSynthesize, PID: pid, Synthetic: &event, Err: errText(err)})

	return err
}

func (r *Recorder) synthesizeWindow(ctx context.Context, window *Window, event SyntheticEvent) error {
	if window == nil {
		return ErrNoWindow
	}

	var err error
	if synthesizer, ok := r.backend.(windowSynthesizer); ok {
		err = synthesizer.synthesizeWindow(ctx, window, event)
	} else {
		err = r.backend.Synthesize(ctx, window.PID, event)
	}
	r.write(Frame{Kind: frameSynthesize, PID: window.PID, Synthetic: &event, Err: errText(err)})

	return err
}

func (r *Recorder) Perform(ctx context.Context, ref, action string, args map[string]any) error {
	err := r.backend.Perform(ctx, ref, action, args)
	r.write(Frame{Kind: framePerform, Ref: ref, Action: action, Args: args, Err: errText(err)})

	return err
}

func (r *Recorder) Screenshot(ctx context.Context, w *Window) ([]byte, string, *Rect, error) {
	data, mime, bounds, err := r.backend.Screenshot(ctx, w)
	r.write(Frame{Kind: frameScreenshot, Window: w, MIME: mime, Data: data, Bounds: bounds, Err: errText(err)})

	return data, mime, bounds, err
}

// Replay is a Backend backed by a recorded cassette.
type Replay struct {
	mu     sync.Mutex
	frames []Frame
	index  int
}

// ReplayFile loads a cassette written by Record.
func ReplayFile(path string) (*Replay, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	var frames []Frame
	decoder := json.NewDecoder(file)
	for {
		var frame Frame
		err := decoder.Decode(&frame)
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return nil, err
		}

		frames = append(frames, frame)
	}

	return &Replay{frames: frames}, nil
}

func (r *Replay) next(kind string) (Frame, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.index >= len(r.frames) {
		return Frame{}, fmt.Errorf("computer: cassette exhausted at %s", kind)
	}

	frame := r.frames[r.index]
	if frame.Kind != kind {
		return Frame{}, fmt.Errorf("computer: cassette expected %s, got %s at frame %d", kind, frame.Kind, r.index)
	}

	r.index++

	return frame, nil
}

func (r *Replay) Frontmost(context.Context) (*Window, error) {
	frame, err := r.next(frameFrontmost)
	if err != nil {
		return nil, err
	}

	return frame.Window, replayErr(frame)
}

func (r *Replay) Find(_ context.Context, app string) (*Window, error) {
	frame, err := r.next(frameFind)
	if err != nil {
		return nil, err
	}

	if frame.App != app {
		return nil, fmt.Errorf("computer: cassette find: app %q, want %q", frame.App, app)
	}

	return frame.Window, replayErr(frame)
}

func (r *Replay) Activate(_ context.Context, pid int) error {
	frame, err := r.next(frameActivate)
	if err != nil {
		return err
	}

	if frame.PID != pid {
		return fmt.Errorf("computer: cassette activate: pid %d, want %d", frame.PID, pid)
	}

	return replayErr(frame)
}

func (r *Replay) Snapshot(_ context.Context, w *Window, _ ScanOptions) (*Scene, error) {
	frame, err := r.next(frameSnapshot)
	if err != nil {
		return nil, err
	}

	if frame.Window != nil && w != nil && frame.Window.PID != w.PID {
		return nil, fmt.Errorf("computer: cassette snapshot: pid %d, want %d", frame.Window.PID, w.PID)
	}

	return frame.Scene, replayErr(frame)
}

func (r *Replay) ElementAt(_ context.Context, pid, x, y int) (*Node, error) {
	frame, err := r.next(frameElementAt)
	if err != nil {
		return nil, err
	}

	if frame.PID != pid || frame.X != x || frame.Y != y {
		return nil, fmt.Errorf("computer: cassette elementAt: (%d,%d,%d), want (%d,%d,%d)",
			frame.PID, frame.X, frame.Y, pid, x, y)
	}

	return frame.Node, replayErr(frame)
}

func (r *Replay) Synthesize(_ context.Context, pid int, event SyntheticEvent) error {
	frame, err := r.next(frameSynthesize)
	if err != nil {
		return err
	}

	if frame.PID != pid || frame.Synthetic == nil || *frame.Synthetic != event {
		return fmt.Errorf("computer: cassette synthesize mismatch for pid %d", pid)
	}

	return replayErr(frame)
}

func (r *Replay) Perform(_ context.Context, ref, action string, args map[string]any) error {
	frame, err := r.next(framePerform)
	if err != nil {
		return err
	}

	if frame.Ref != ref || frame.Action != action || !sameArgs(frame.Args, args) {
		return fmt.Errorf("computer: cassette perform mismatch for %s/%s", ref, action)
	}

	return replayErr(frame)
}

func sameArgs(a, b map[string]any) bool {
	left, err := json.Marshal(a)
	if err != nil {
		return false
	}

	right, err := json.Marshal(b)
	if err != nil {
		return false
	}

	return bytes.Equal(left, right)
}

func (r *Replay) Screenshot(_ context.Context, w *Window) ([]byte, string, *Rect, error) {
	frame, err := r.next(frameScreenshot)
	if err != nil {
		return nil, "", nil, err
	}

	if frame.Window != nil && w != nil && frame.Window.PID != w.PID {
		return nil, "", nil, fmt.Errorf("computer: cassette screenshot: pid %d, want %d", frame.Window.PID, w.PID)
	}

	return frame.Data, frame.MIME, frame.Bounds, replayErr(frame)
}

func errText(err error) string {
	if err == nil {
		return ""
	}

	return err.Error()
}

func replayErr(frame Frame) error {
	if frame.Err == "" {
		return nil
	}

	return errors.New(frame.Err)
}
