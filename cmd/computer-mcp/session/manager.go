package session

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/jiaweisky/go-agent-sdk/cmd/computer-mcp/config"
	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
	"github.com/jiaweisky/go-agent-sdk/pkg/computer"
)

// Manager owns one Controller per opencode session and serializes all desktop
// calls because the desktop is a single global resource.
type Manager struct {
	cfg         config.Config
	base        computer.Options
	vision      computer.Vision
	catalog     []agent.Tool
	maxSessions int
	toolMu      sync.Mutex
	mu          sync.Mutex
	sessions    map[string]*entry
	cancel      context.CancelFunc
	done        chan struct{}
}

type entry struct {
	controller *computer.Controller
	tools      map[string]agent.Tool
	err        error
	lastUsed   time.Time
}

// NewManager builds the shared Controller options without touching the desktop.
func NewManager(cfg config.Config) (*Manager, error) {
	maxSessions := cfg.Server.MaxSessions
	if maxSessions <= 0 {
		maxSessions = 64
	}

	manager := &Manager{
		cfg:         cfg,
		sessions:    map[string]*entry{},
		catalog:     (&computer.Controller{}).Tools(),
		maxSessions: maxSessions,
	}

	if len(cfg.Computer.Profiles) > 0 {
		profiles, err := computer.LoadProfiles(cfg.Computer.Profiles...)
		if err != nil {
			return nil, fmt.Errorf("load profiles: %w", err)
		}
		manager.base.Profiles = profiles
	}

	if cfg.Computer.Graph != "" {
		if dir := filepath.Dir(cfg.Computer.Graph); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return nil, fmt.Errorf("create graph directory: %w", err)
			}
		}

		graph, err := computer.OpenGraph(cfg.Computer.Graph)
		if err != nil {
			return nil, fmt.Errorf("open graph: %w", err)
		}
		manager.base.Graph = graph
	}

	helper := detectOCRHelper(cfg.Computer.OCRHelper)
	if helper != "" {
		info, err := os.Stat(helper)
		if err != nil {
			return nil, fmt.Errorf("ocr helper %s: %w", helper, err)
		}
		if info.IsDir() {
			return nil, fmt.Errorf("ocr helper %s: is a directory", helper)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
			return nil, fmt.Errorf("ocr helper %s: not executable", helper)
		}

		provider, err := computer.NewOCRProvider(helper)
		if err != nil {
			return nil, fmt.Errorf("ocr helper %s: %w", helper, err)
		}
		manager.vision = provider
		manager.base.Vision = provider
	}

	manager.cfg.Computer.Allow = cleanAllow(cfg.Computer.Allow)
	if !cfg.Computer.AllowAll {
		manager.base.Allow = append([]string(nil), manager.cfg.Computer.Allow...)
	}
	manager.base.ScreenshotDir = cfg.Computer.ScreenshotDir
	manager.base.ScreenMapDir = cfg.Computer.ScreenMapDir
	manager.base.MaxNodes = cfg.Computer.MaxNodes
	manager.base.MaxScan = cfg.Computer.MaxScan
	manager.startReaper()

	return manager, nil
}

// Definitions returns the full computer tool catalog.
func (m *Manager) Definitions() []agent.Tool {
	return m.catalog
}

// Call runs one tool for the opencode session.
func (m *Manager) Call(ctx context.Context, sessionID, name string, input any) (any, error) {
	if err := m.policyError(); err != nil {
		return nil, err
	}

	m.toolMu.Lock()
	defer m.toolMu.Unlock()

	session := m.session(sessionID)
	if session.err != nil {
		return nil, session.err
	}

	tool, ok := session.tools[name]
	if !ok {
		return nil, fmt.Errorf("computer: unknown tool %q", name)
	}

	return tool.Handler(ctx, input, agent.ToolContext{})
}

// Status reports server and session state without requiring desktop access.
func (m *Manager) Status(_ context.Context, sessionID string) any {
	names := make([]string, 0, len(m.catalog))
	for _, tool := range m.catalog {
		names = append(names, strings.TrimPrefix(tool.Name, "computer_"))
	}

	routes := "disabled"
	if m.cfg.Computer.Graph != "" {
		routes = "shared"
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	status := map[string]any{
		"platform": runtime.GOOS,
		"arch":     runtime.GOARCH,
		"tools":    names,
		"sessions": len(m.sessions),
		"allow":    m.cfg.Computer.Allow,
		"allowAll": m.cfg.Computer.AllowAll,
		"policy":   m.cfg.Computer.PolicyEnabled(),
		"ocr":      m.vision != nil,
		"routes":   routes,
	}

	if session := m.sessions[sessionID]; session != nil {
		if session.err != nil {
			status["error"] = session.err.Error()
		} else if session.controller != nil {
			status["target"] = session.controller.Target()
		}
	}

	return status
}

// Close stops the session reaper and releases all session controllers.
func (m *Manager) Close() {
	if m.cancel != nil {
		m.cancel()
		<-m.done
	}

	m.toolMu.Lock()
	defer m.toolMu.Unlock()

	m.mu.Lock()
	sessions := make([]*entry, 0, len(m.sessions))
	for _, session := range m.sessions {
		sessions = append(sessions, session)
	}
	m.sessions = map[string]*entry{}
	m.mu.Unlock()

	closeEntries(sessions)
}

func (m *Manager) policyError() error {
	if m.cfg.Computer.PolicyEnabled() {
		return nil
	}

	return fmt.Errorf("%w: no apps allowed; pass --allow or --allow-all", computer.ErrAppNotAllowed)
}

func (m *Manager) startReaper() {
	if m.cfg.Server.SessionTTL.Value() <= 0 {
		return
	}

	interval := m.cfg.Server.SessionTTL.Value() / 2
	if interval < 5*time.Second {
		interval = 5 * time.Second
	}
	if interval > time.Minute {
		interval = time.Minute
	}

	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.done = make(chan struct{})

	go func() {
		defer close(m.done)

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				m.toolMu.Lock()
				m.mu.Lock()
				expired := m.expireLocked(now)
				m.mu.Unlock()
				closeEntries(expired)
				m.toolMu.Unlock()
			}
		}
	}()
}

func cleanAllow(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			out = append(out, value)
		}
	}

	return out
}

func (m *Manager) session(id string) *entry {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now()

	if existing := m.sessions[id]; existing != nil {
		existing.lastUsed = now
		return existing
	}
	if len(m.sessions) >= m.maxSessions {
		return &entry{err: fmt.Errorf("computer: too many active sessions (%d)", m.maxSessions)}
	}

	controller, err := computer.New(m.base)
	if err != nil {
		return &entry{err: err}
	}

	created := &entry{
		controller: controller,
		tools:      map[string]agent.Tool{},
		lastUsed:   now,
	}
	for _, tool := range controller.Tools() {
		created.tools[strings.TrimPrefix(tool.Name, "computer_")] = tool
	}

	m.sessions[id] = created
	return created
}

func (m *Manager) expireLocked(now time.Time) []*entry {
	if m.cfg.Server.SessionTTL.Value() <= 0 {
		return nil
	}

	var expired []*entry
	for id, session := range m.sessions {
		if now.Sub(session.lastUsed) > m.cfg.Server.SessionTTL.Value() {
			expired = append(expired, session)
			delete(m.sessions, id)
		}
	}

	return expired
}

func closeEntries(entries []*entry) {
	for _, session := range entries {
		if session.controller != nil {
			_ = session.controller.Close()
		}
	}
}

func detectOCRHelper(explicit string) string {
	if explicit != "" {
		if path, err := exec.LookPath(explicit); err == nil {
			return path
		}

		return explicit
	}

	var candidates []string
	if executable, err := os.Executable(); err == nil {
		dir := filepath.Dir(executable)
		candidates = append(candidates,
			filepath.Join(dir, "visionocr"),
			filepath.Join(dir, "visionocrwin"),
			filepath.Join(dir, "visionocr.exe"),
			filepath.Join(dir, "visionocrwin.exe"),
		)
	}
	candidates = append(candidates, "visionocr", "visionocrwin")

	for _, candidate := range candidates {
		if path, err := exec.LookPath(candidate); err == nil {
			return path
		}
	}

	return ""
}
