package client

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	agent "github.com/jiaweisky/go-agent-sdk/pkg/agent"
	"github.com/jiaweisky/go-agent-sdk/pkg/computer"
	"github.com/jiaweisky/go-agent-sdk/pkg/core"
	"github.com/jiaweisky/go-agent-sdk/pkg/mcp"
	"github.com/jiaweisky/go-agent-sdk/pkg/schema"

	"github.com/jiaweisky/go-agent-sdk/cmd/agentd/config"
	"github.com/jiaweisky/go-agent-sdk/cmd/agentd/modelinfo"
)

// Params is the set of options the agentd assembly uses when building an agent
// client. The static server builder and the dynamic project builder map their
// configuration onto this type so the assembly lives in one place.
type Params struct {
	Root             string
	WorkingDirectory string
	ConfigDirs       []string

	// Model is the default model id reported to the client.
	Model string
	// ModelRegistry resolves per-model metadata and credentials.
	ModelRegistry config.ModelRegistry

	MediaUploader  func(schema.ProviderID) schema.MediaUploader
	Media          *core.MediaPolicy
	MediaTranscode func(core.MediaTranscodeRequest) (core.MediaTranscodeResult, bool)
	// MediaFileHeaders carries provider file-reference headers per provider.
	MediaFileHeaders map[schema.ProviderID]map[string]string
	Store            schema.MediaStore

	MCP        []agent.MCPConfig
	References map[string]core.ReferenceSource

	// Peers are remote A2A agents registered as agents after the client starts.
	Peers            []config.A2APeer
	SubagentDepth    int
	TitleAuto        bool
	DropErroredTurns bool

	// Computer enables optional desktop-control tools. Nil keeps them disabled.
	Computer *config.ComputerConfig
	// ComputerBackend overrides the desktop backend (tests).
	ComputerBackend computer.Backend

	// Process is the command-execution seam; nil keeps the SDK default.
	Process core.AppProcess
	// FileReadGuard / FileWriteGuard enforce the sandbox policy on the in-process
	// file tools, which the process seam cannot see.
	FileReadGuard  core.FileReadGuard
	FileWriteGuard core.FileWriteGuard
	// SearchExcludes are ripgrep glob patterns the glob/grep tools omit (e.g. an
	// isolation view under the project).
	SearchExcludes []string
}

// New assembles an agent client from Params with a background startup context.
func New(p Params) (*agent.Client, error) {
	return NewContext(context.Background(), p)
}

// NewContext is New with a context that bounds startup work such as connecting
// MCP servers.
func NewContext(ctx context.Context, p Params) (*agent.Client, error) {
	if err := config.ValidateA2APeers(p.Peers); err != nil {
		return nil, err
	}

	if len(p.ModelRegistry.IDs()) == 0 {
		return nil, fmt.Errorf("model registry has no models")
	}

	opts := &agent.ClientOptions{
		Root:             p.Root,
		WorkingDirectory: p.WorkingDirectory,
		ConfigDirs:       p.ConfigDirs,
		Model:            p.Model,
		ModelInfo:        func(id string) (schema.ModelInfo, error) { return modelinfo.Resolve(p.ModelRegistry, id) },
		Credentials:      p.ModelRegistry.Credentials,
		MediaUploader:    p.MediaUploader,
		MediaPolicy:      p.Media,
		MediaStore:       p.Store,
		MediaTranscode:   p.MediaTranscode,
		MediaFileHeaders: p.MediaFileHeaders,
		MCP:              p.MCP,
		References:       p.References,
		DropErroredTurns: p.DropErroredTurns,
		Process:          p.Process,
		FileReadGuard:    p.FileReadGuard,
		FileWriteGuard:   p.FileWriteGuard,
		SearchExcludes:   p.SearchExcludes,
	}

	if p.SubagentDepth > 0 {
		opts.SubagentDepth = p.SubagentDepth
	}

	if p.TitleAuto {
		auto := true
		opts.Title = &agent.TitleConfig{Auto: &auto}
	}

	var controller *computer.Controller

	if p.Computer.EnabledComputer() {
		var err error

		controller, err = newComputerController(p)
		if err != nil {
			controller = nil

			if computer.Unavailable(err) {
				fmt.Fprintf(os.Stderr, "agentd: computer tools not registered: %v\n", err)
			} else {
				return nil, fmt.Errorf("computer: %w", err)
			}
		} else {
			opts.Plugins = append(opts.Plugins, computer.PluginWithOptions(computer.PluginID, controller,
				computer.PluginOptions{Instructions: p.Computer.Instructions}))
		}
	}

	client, err := agent.NewClientContext(ctx, opts)
	if err != nil {
		if controller != nil {
			_ = controller.Close()
		}

		return nil, err
	}

	if err := registerA2APeers(client, p.Peers); err != nil {
		_ = client.Close()

		if controller != nil {
			_ = controller.Close()
		}

		return nil, err
	}

	return client, nil
}

func newComputerController(p Params) (*computer.Controller, error) {
	settings := p.Computer

	if !settings.AllowAll && len(settings.Allow) == 0 {
		return nil, fmt.Errorf("computer.allow must not be empty (or set computer.allowAll: true)")
	}

	if p.ComputerBackend == nil {
		if err := computer.CheckGUI(); err != nil {
			return nil, err
		}
	}

	options := computer.Options{
		Backend:       p.ComputerBackend,
		MaxNodes:      settings.MaxNodes,
		MaxScan:       settings.MaxScan,
		ScreenshotDir: resolveComputerPath(settings.ScreenshotDir, p),
		ScreenMapDir:  resolveComputerPath(settings.ScreenMapDir, p),
	}

	if !settings.AllowAll {
		options.Allow = settings.Allow
	}

	if settings.Graph != "" {
		path := resolveComputerPath(settings.Graph, p)

		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("graph %s: %w", path, err)
		}

		graph, err := computer.OpenGraph(path)
		if err != nil {
			return nil, fmt.Errorf("graph %s: %w", path, err)
		}

		options.Graph = graph
	}

	if len(settings.Profiles) > 0 {
		dirs := make([]string, 0, len(settings.Profiles))
		for _, dir := range settings.Profiles {
			dirs = append(dirs, resolveComputerPath(dir, p))
		}

		profiles, err := computer.LoadProfiles(dirs...)
		if err != nil {
			return nil, fmt.Errorf("profiles: %w", err)
		}

		options.Profiles = profiles
	}

	if settings.Vision != "" {
		path := resolveComputerPath(settings.Vision, p)

		if _, err := os.Stat(path); err != nil {
			return nil, fmt.Errorf("vision %s: %w", path, err)
		}

		provider, err := computer.NewOCRProvider(path)
		if err != nil {
			return nil, fmt.Errorf("vision %s: %w", path, err)
		}

		options.Vision = provider
	}

	return computer.New(options)
}

func resolveComputerPath(value string, p Params) string {
	if value == "" {
		return ""
	}

	value = strings.ReplaceAll(value, "{Root}", p.Root)
	value = strings.ReplaceAll(value, "{WorkingDirectory}", p.WorkingDirectory)
	if filepath.IsAbs(value) {
		return filepath.Clean(value)
	}

	base := p.WorkingDirectory
	if base == "" {
		base = p.Root
	}

	return filepath.Clean(filepath.Join(base, value))
}

// MCPConfigs validates configured MCP servers and converts them into SDK client
// configs, with parsed timeouts.
func MCPConfigs(servers []config.MCPServer) ([]agent.MCPConfig, error) {
	entries, err := config.ValidateMCPConfigs(servers)
	if err != nil {
		return nil, err
	}

	if len(entries) == 0 {
		return nil, nil
	}

	result := make([]agent.MCPConfig, 0, len(entries))
	for _, entry := range entries {
		server := entry.Server
		result = append(result, agent.MCPConfig{
			Name: server.Name,
			Server: mcp.ServerConfig{
				Type:        string(server.Type),
				Command:     server.Command,
				Cwd:         server.Cwd,
				Environment: server.Environment,
				URL:         server.URL,
				Headers:     server.Headers,
				Enabled:     server.Enabled,
				Timeout:     entry.Timeout,
			},
		})
	}

	return result, nil
}

// ModelInfos resolves every registry model's metadata for discovery.
func ModelInfos(registry config.ModelRegistry) ([]schema.ModelInfo, error) {
	return modelinfo.List(registry)
}
