# go-agent-sdk

An embeddable Go SDK for building LLM agents. It originated as a Go port of
[opencode](https://github.com/anomalyco/opencode); the TypeScript/Effect → Go
porting phase is complete, and it is now maintained as a Go-native SDK.
Historical porting notes live in
[`docs/PORTING-REFERENCE.md`](docs/PORTING-REFERENCE.md).

`go-agent-sdk` packages a complete agent runtime behind a small public API: a
multi-protocol LLM layer, the tool-calling agent loop, a permission system,
subagents, MCP, and A2A. State lives in SQLite and everything is driven from Go
iterators, so it embeds cleanly in a CLI, a service, or a test.

## Features

- **Multi-protocol LLM layer** — OpenAI Chat, OpenAI Responses, OpenAI-compatible
  Chat, DeepSeek Chat, Anthropic Messages, Gemini, and Bedrock Converse, selected
  by protocol id.
- **Agent loop** — streaming tool-calling loop with step management, context
  overflow recovery, steer/queue input, and per-agent tool allowlists.
- **Built-in tools** — `read`, `write`, `edit`, `apply_patch`, `bash`, `glob`,
  `grep`, `webfetch`, `question`, `skill`, `todowrite`, plus `task`.
- **Desktop control** — optional `pkg/computer` tools for observing and driving
  macOS, Windows, and Linux GUI apps: clicks (left/right/middle), context menus,
  keyboard, drag/scroll, screenshots, OCR, app profiles, routes, and slider/icon
  captcha solving. The chat and agentd integrations are opt-in and default to no
  registered tools; when using `pkg/computer` directly, an empty `Allow` permits
  every app.
- **Permissions** — rule-based allow/deny/ask with per-session and per-agent rules,
  including derived rules for subagent sessions.
- **Subagents** — nested `task` delegation into independent child sessions.
- **Agents & skills from markdown** — loaded from explicit config directories,
  including each agent's `tools:` allowlist.
- **Media handling** — attach text/image/audio/video/file parts to a message; the
  SDK plans each part against the target protocol and can deliver it inline, as a
  URL, as a provider file reference, or spooled to disk. Hosts supply a
  provider-independent `MediaStore`, a provider-bound `MediaUploader`, and the
  operator-owned inbound `MediaPolicy`.
- **MCP integration** — native Model Context Protocol client (local and remote).
- **A2A protocol** — expose agents over A2A (`a2a/server`) and call remote agents
  (`a2a/client`), including human-in-the-loop resume, JSON-RPC/REST transports,
  push notifications, and signed agent cards.
- **Durable sessions** — snapshots, revert/redo, fork, automatic compaction, and
  optional automatic titles.
- **Execution seam & sandboxing** — `ClientOptions.Process` is the single injection
  point for every command the tools spawn (`bash`, `ripgrep`, `git`), so a host can
  run them under an OS sandbox; `FileWriteGuard` and `FileReadGuard` extend that
  boundary to file mutations and reads. `cmd/agentd` ships optional
  `bwrap`/`seatbelt`/`appcontainer` wrappers, per-project isolation, and sandbox
  policies.

## Requirements

Go 1.27.1 or newer.

## Install

```sh
go get github.com/jiaweisky/go-agent-sdk/pkg/agent
```

## Quick start

```go
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	agent "github.com/jiaweisky/go-agent-sdk/pkg/agent"
)

func main() {
	ctx := context.Background()

	// Root is required: the SDK never picks a state location for you. Keep it
	// stable — not os.TempDir(), which is shared and subject to pruning.
	home, err := os.UserHomeDir()
	if err != nil {
		panic(err)
	}
	client, err := agent.NewClient(&agent.ClientOptions{
		Root:        filepath.Join(home, ".local", "share", "go-agent-sdk"),
		Model:       "gpt-4o-mini",
		Protocol:    "openai-responses",
		Credentials: agent.APIKey(os.Getenv("OPENAI_API_KEY")),
	})
	if err != nil {
		panic(err)
	}
	defer client.Close()

	session, err := client.CreateSession(ctx, &agent.SessionConfig{Agent: "build"})
	if err != nil {
		panic(err)
	}
	defer session.Close()

	for event, err := range session.Send(ctx, agent.MessageOptions{
		Prompt: "List the Go files in this directory and summarize them.",
	}) {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			break
		}
		switch e := event.(type) {
		case agent.TextDelta:
			fmt.Print(e.Delta)
		case agent.ToolCalled:
			fmt.Printf("\n[tool: %s]\n", e.Name)
		}
	}
}
```

`Root` is mandatory by design: the SDK does not read `XDG_*` or other host
environment to locate state, so every instance is explicit and isolated.

## Public API

The public API lives in `pkg/agent` (`import "github.com/jiaweisky/go-agent-sdk/pkg/agent"`); internal engine code is under `internal/`.

| Type / function | Purpose |
|---|---|
| `agent.NewClient(*ClientOptions)` | Build a client and its backing runtime |
| `Client.CreateSession` / `ResumeSession` | Start or resume a durable session |
| `Client.ForkSession` / `DeleteSession` | Fork or delete a session |
| `Client.RegisterAgent` | Register a named agent |
| `Client.RegisterTools` | Add application tools at runtime |
| `Session.Send(ctx, MessageOptions)` | Run a turn, streaming `agent.Event`s |
| `Session.On(func(Event))` | Observe events out of band |
| `Session.Steer` / `Abort` / `Compact` | Interrupt, steer, or compact a turn |
| `Session.SetAgent` / `SetModel` / `SetTitle` | Reconfigure the current session |
| `Session.Messages` | Read the projected conversation history |
| `Session.RevertStage` / `RevertCommit` / `RevertClear` | Stage, commit, or clear a snapshot revert |
| `Client.Permission` / `Client.Question` | Resolve held permission/question requests out of band |
| `agent.DefineTool(name, desc, handler)` | Define a typed tool from a Go function |
| `SessionConfig.Hooks` | Intercept tool and session lifecycle |
| `SessionConfig.Permissions` / `OnPermissionRequest` | Permission rules and prompts |

`ClientOptions` is where you set the state `Root`, working directory, config
directories, the default `Model`/`Protocol`/`Credentials`, MCP servers, plugins,
references, compaction/title behavior, subagent depth, and the execution and
media seams (`Process`, `FileWriteGuard`, `FileReadGuard`, `SearchExcludes`,
`MediaStore`, `MediaUploader`, `MediaPolicy`, `MediaTranscode`).

## Protocols and providers

Select a wire protocol with `ClientOptions.Protocol`:

| Protocol id | Auth |
|---|---|
| `openai-responses` | bearer |
| `openai-chat` | bearer |
| `openai-compatible-chat` | bearer |
| `deepseek-chat` | bearer |
| `anthropic-messages` | `x-api-key` |
| `gemini` | `x-goog-api-key` |
| `bedrock-converse` | SigV4 |

To supply catalog metadata (endpoint, context/output limits, headers, variants),
set `ClientOptions.ModelInfo` — the SDK's narrow replacement for a models.dev
catalog — built with `agent.NewModelInfo`. Context/output limits enable automatic
compaction. `llm/provider` also offers convenience facades (openai,
openai-compatible, anthropic, openrouter, xai, azure, cloudflare,
github_copilot, google, amazon_bedrock) for callers that use the `llm` package
directly.

## Custom tools

```go
type statusInput struct {
	ID string `json:"id" jsonschema:"Identifier to look up"`
}

status := agent.DefineTool("status_lookup", "Look up a status value",
	func(in statusInput, _ agent.ToolContext) (string, error) {
		return fmt.Sprintf("status for %s: READY", in.ID), nil
	})

session, _ := client.CreateSession(ctx, &agent.SessionConfig{
	Agent: "build",
	Tools: []agent.Tool{status},
})
```

The input struct's JSON Schema is derived from its fields and `jsonschema` tags,
and is validated before the handler runs.

## Desktop control (`pkg/computer`)

`pkg/computer` is an optional GUI-automation layer. It implements a `Backend`
for macOS (Accessibility + screen capture), Windows (UI Automation + Win32
input), and Linux (AT-SPI over D-Bus + X11/XTEST). Linux tools require an X11
display; on a headless host, or when the X display cannot be opened, they are
skipped with a warning. GTK apps only expose their widget tree when
`org.gnome.desktop.interface toolkit-accessibility` is enabled; otherwise the
backend still provides a window-only scene for screenshots and coordinate
actions. The Linux E2E fixture (`testdata/fixtureapplinux/fixture.py`, GTK3 via
python3-gi) mirrors the main window and slider/icon captchas; run it with
`COMPUTER_E2E=1 go test -run TestLinux ./pkg/computer`.

The controller exposes 21 tools across three groups:

| Group | Tools |
|---|---|
| Inspect | `computer_observe`, `computer_find`, `computer_element_at`, `computer_screenshot`, `computer_ocr`, `computer_wait_for`, `computer_routes`, `computer_profile` |
| Act | `computer_activate`, `computer_launch`, `computer_act`, `computer_click_at`, `computer_context_menu`, `computer_drag_at`, `computer_scroll_at`, `computer_key`, `computer_type`, `computer_run_route`, `computer_repair` |
| Captcha | `computer_slider_solve`, `computer_pick_icons` |

`computer_click_at` accepts `button: "left"` (default), `"right"`, or `"middle"`.
`computer_act` supports `action: "showMenu"`, and `computer_context_menu` opens
a context menu by element ref or point and returns the AX menu items. The captcha
solvers auto-detect the puzzle layout: `computer_slider_solve` accepts optional
`dialog`/`piece`/`gap`/`track` overrides, while `computer_pick_icons` accepts
optional `dialog`/`icons`/`image`/`confirm` overrides when detection fails.

Embed it directly:

```go
controller, err := computer.New(computer.Options{
	Allow: []string{"Safari"}, // restrict the apps the controller may touch
})
if err != nil {
	return err
}

client, err := agent.NewClient(&agent.ClientOptions{
	// ... Root, Model, Protocol, Credentials ...
	Plugins: []agent.PluginConfig{
		computer.PluginWithOptions("computer", controller, computer.PluginOptions{
			Instructions: true, // append computer guidance to agent prompts
		}),
	},
})
```

Reads and actions use separate permission actions: `computer_read` covers
`computer_observe`, `computer_find`, `computer_element_at`, `computer_screenshot`,
`computer_ocr`, `computer_wait_for`, `computer_routes`, and `computer_profile`;
`computer_act` covers `computer_activate`, `computer_launch`, `computer_act`,
`computer_click_at`, `computer_context_menu`, `computer_drag_at`,
`computer_scroll_at`, `computer_key`, `computer_type`, `computer_run_route`,
`computer_repair`, `computer_slider_solve`, and `computer_pick_icons`. Hosts
should add allow/ask/deny rules for both. The controller also accepts optional
`ScreenshotDir`, `Graph`, `Profiles`, and `Vision` (OCR) options and enforces the
`Allow` app list: an empty list allows every app, so pass an explicit list unless
that is intended.

`computer_ocr` needs the platform helper: `make visionocr` builds the macOS
Vision helper on macOS, the Windows Media OCR helper on Windows, and on Linux a
small wrapper around the Tesseract CLI. Linux needs `tesseract-ocr` plus the
language packs you use (`tesseract-ocr-eng`, `tesseract-ocr-chi-sim`, ...).
`VISIONOCR_LANGUAGES` accepts an ordered comma list such as `en-US,zh-Hans` or
Tesseract names such as `eng+chi_sim`; Linux defaults to `eng+chi_sim`. Without
the helper (or, on Linux, Tesseract itself) OCR is unavailable; the rest of the
tools still work.

### Chat example

Computer tools are **off by default**. Enable them explicitly:

```sh
make chat-computer
# or restrict the App list:
make chat-computer COMPUTER_FLAGS='--computer --computer-allow "Safari"'
# Windows:
nmake chat-computer
```

Or run directly:

```sh
go run ./examples/chat --computer --computer-allow "Safari,WeCom"
go run ./examples/chat --computer --computer-allow-all   # explicit broad access
```

App names are platform-specific: for example `Safari` on macOS, `gnome-terminal`
on Linux, and `notepad` on Windows.

`--yolo` is independent and only controls permission prompts. On Linux without
`DISPLAY`/`WAYLAND_DISPLAY`, or when the X display cannot be opened, chat prints
a warning and continues without computer tools. Enable the GTK accessibility
bridge with
`gsettings set org.gnome.desktop.interface toolkit-accessibility true` to get
the full widget tree (screenshots and coordinate actions work without it).

### agentd

Computer tools are also enabled per server and are off by default:

```yaml
servers:
  - name: desktop
    # ... listen, root, workingDirectory, agents, models ...
    computer:
      enabled: true
      allow: ["Safari"]          # required unless allowAll: true
      allowAll: false
      permission: deny           # deny (default) | ask | allow
      # make/nmake visionocr writes bin/visionocr in the repo root. Use an
      # absolute path, or a path relative to workingDirectory.
      vision: "/path/to/go-agent-sdk/bin/visionocr"
      profiles: ["{WorkingDirectory}/.config/computer"]
      graph: "{Root}/computer-graph.json"
      screenshotDir: "{Root}/screenshots"
      instructions: true
```

The same client powers HTTP/SSE and A2A sessions, so both transports can use the
tools. `permission` applies to both `computer_read` and `computer_act`; the
default `deny` means enabling the block does not grant desktop access until the
operator explicitly widens it. The process must run in a logged-in macOS GUI
session with Accessibility and Screen Recording permission. On Linux the daemon
must run inside an X11 session; GTK apps need
`toolkit-accessibility` enabled to expose their widget tree, and without it the
backend falls back to screenshots plus coordinate actions. Windows needs an
interactive desktop session and no extra permission.

## Media

Pass attachments in `MessageOptions.Files` (base64 payloads or data URLs). Each
part is planned against the target protocol's descriptor — supported MIME types
and sources — and delivered inline, as a URL, as a provider file reference, or
spooled to disk. Hosts plug in `ClientOptions.MediaStore` for
provider-independent URL hosting and `MediaUploader(providerID)` for a provider's
Files API; `MediaPolicy` controls inbound delivery, and `MediaTranscode` handles
audio/video the SDK cannot encode itself. Images are always shrunk in process.
See [`docs/DESIGN-MEDIA.md`](docs/DESIGN-MEDIA.md).

## MCP and A2A

- **MCP** — declare servers in `ClientOptions.MCP`; their tools are exposed to
  every session (`mcp` package).
- **A2A (server)** — register an agent with `Expose`, build a handler with
  `agent.NewA2AFactory`, and serve it with `a2a/server`, with JSON-RPC or REST
  transports, push notifications, signed cards, and per-agent card metadata.
- **A2A (client)** — set an agent's `Backend` to the A2A backend to delegate to a
  remote agent; the same path is used by the `task` tool.
- **Server command** — `cmd/agentd` serves one agent client per configured
  server over HTTP/SSE and/or A2A, from a single YAML config (expanded first:
  `$VAR` / `${VAR}` / `${VAR:-default}`; an unset variable without a fallback is
  an error; no implicit environment reads), with an optional control API
  that creates isolated project instances at runtime, per-server command
  sandboxing / isolation, and media storage and provider-upload configuration.
  See [`docs/DESIGN-AGENTD.md`](docs/DESIGN-AGENTD.md) and
  [`docs/DESIGN-ISOLATION.md`](docs/DESIGN-ISOLATION.md).
- **Computer MCP server** — `cmd/computer-mcp` exposes the `pkg/computer` tool
  catalog over MCP Streamable HTTP for non-Go hosts, with per-session controller
  isolation, bearer auth, and allowlist policy.

## Package layout

```
go-agent-sdk/
├── pkg/          public API (importable by external code)
│   ├── agent/      high-level Client/Session API
│   ├── schema/     shared types
│   ├── llm/        LLM protocol layer
│   │   ├── schema/   request/event/error types
│   │   ├── route/    Route, Protocol, transport, auth
│   │   ├── protocols/ openai-chat, openai-responses, openai-compatible-chat,
│   │   │              deepseek-chat, anthropic-messages, gemini, bedrock-converse
│   │   └── provider/ provider facades
│   ├── core/       core engine types (agent, permission, media, location, event,
│   │               reference, snapshot, process) and the public
│   │               tool / skill / systemcontext packages
│   ├── mcp/        MCP client and tool adapter
│   ├── a2a/        A2A protocol: client, a2ago (a2a-go adapter), server
│   ├── server/     language-agnostic HTTP/SSE API
│   ├── computer/   optional desktop control: Scene, backends, tools, routes
│   ├── session/    public session-store interfaces (e.g. TurnStore)
│   └── jsonschema/ typed JSON Schema AST for tool schemas
├── internal/     engine internals (not importable outside this module)
│   ├── core/       session, session/runner, database, effect, util, project,
│   │               reference, ripgrep, installation, instructions, wire
│   ├── defs/       config and skill definitions loaded from markdown
│   └── llm/        LLM internals (utils, protocols/utils)
└── cmd/          commands
    ├── agentd/         multi-transport server + client, config, isolation, media,
    │                   modelinfo, sandbox, sandboxmode, sandboxpolicy, storage
    ├── computer-mcp/   HTTP-first MCP server for the computer tools
    ├── visionocr/      macOS Vision OCR helper
    ├── visionocrwin/   Windows Media OCR helper
    └── visionocrlinux/ Tesseract OCR helper
```

> The public API is `pkg/...`; everything under `internal/` is implementation
> detail and cannot be imported by other modules. An external probe module in
> `testdata/external` asserts the boundary.

## Examples

Runnable examples live under `examples/` — see [examples/README.md](examples/README.md).

| Example | What it shows |
|---|---|
| `examples/tool` | A custom tool plus a permission handler |
| `examples/chat` | Interactive multi-turn chat, media attachments, MCP, A2A, skills, subagents, optional desktop tools |
| `examples/a2a-embedded` | The SDK's A2A library API in-process: multi-turn + HITL with a stub model |
| `examples/agentd-client` | A client for `cmd/agentd` over both HTTP/SSE and A2A |
| `examples/adka2a` | A Google ADK agent over A2A for cross-implementation interop |
| `examples/notesmcp` | MCP notes server (stdio or streamable HTTP) used by `examples/chat` |
| `examples/weathermcp` | Local stdio MCP weather server backed by AMap, used by `examples/chat` |

```sh
export OPENAI_API_KEY=sk-...
go run ./examples/tool
```

## License

MIT — see [LICENSE](LICENSE). This software is a source port of opencode, whose
MIT notice is retained in [LICENSE-opencode](LICENSE-opencode). Third-party
attributions are in [NOTICE](NOTICE).
