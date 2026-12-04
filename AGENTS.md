# go-agent-sdk — Coding Agent Reference

## Git: do not commit automatically

**Never commit automatically.** Run `git commit` only when the current request explicitly says to commit; otherwise leave the changes uncommitted (staged or unstaged) for review. Never `git push` unless explicitly asked.

## Project documentation

- **`docs/DESIGN.md`** — architecture design, detailed module design, MVP scope, SDK public API (**project scope and public API are governed by this document**)
- **`docs/DESIGN-AGENTD.md`** — the multi-transport `agentd` command design
- **`docs/DESIGN-COMPUTER-POLICY.md`** — computer permissions, risk confirmation, and host `needs_user` interaction
- **`docs/DESIGN-COMPUTER-RUNTIME.md`** — Mika-informed computer runtime: action gateway, batches, screen/route memory, scheduling
- **`docs/DESIGN-A2A.md`** — A2A protocol support
- **`docs/DESIGN-HTTP.md`** — HTTP/SSE server API
- **`docs/DESIGN-MEDIA.md`** — media delivery and hosting
- **`docs/DESIGN-MEDIA-PROVIDERS.md`** — proposed provider-aware media uploads and capability matrix
- **`docs/DESIGN-ISOLATION.md`** — per-project isolation
- **`docs/PORTING-STRATEGY.md`** and **`docs/PORTING-REFERENCE.md`** — **historical**: the opencode TypeScript/Effect → Go porting phase is complete. These documents are retained for provenance and for understanding past decisions; they are not active implementation plans.

## Confirmed Go-specific deviations

The code intentionally keeps deviations from the original upstream design. Do not revert them without discussing and confirming with the user:

- the `task` tool and child sessions;
- automatic title generation;
- no `websearch` tool in the MVP built-in set;
- the agent tool allowlist (`tools:` in agent definitions);
- the agent tool blacklist (`tools_exclude:` in agent definitions, applied after
  the allowlist);
- the operator-configured inbound media delivery policy;
- two media-hosting paths: provider-independent `MediaStore` and provider-bound `MediaUploader`.

The rationale and historical exception list are in `docs/PORTING-REFERENCE.md`.

## Go version

Go 1.27.1; the following features are safe to use:

- `iter.Seq` / `iter.Seq2` — stream/iterator replacement
- Generic methods — `func (List[E]) Map[R any](...)`
- Generic type aliases — `type StringMap[V any] = map[string]V`
- `weak` package — weak-reference caching
- `os.Root` — safe directory access
- `testing/synctest` — testing concurrent behavior
- `new(expression)` — `new(ReadParams{Name: "foo"})`

## Package architecture

The module is split by visibility: the **public API lives under `pkg/`**
(importable by external code) and the **engine internals live under `internal/`**
(importable only within this module). The module root is package-free.

```
go-agent-sdk/
├── pkg/            public API (external code imports pkg/...)
│   ├── agent/      high-level public API: Client / Session / Send / On /
│   │               DefineTool / Hooks / Permission
│   ├── schema/     shared data types and IDs
│   ├── llm/        LLM protocol layer
│   │   ├── schema/    LLMRequest, LLMEvent, LLMError, ID types
│   │   ├── route/     Route, Protocol, Endpoint, Auth, Framing, Executor, Transport
│   │   ├── protocols/ per-provider wire protocols (flat: openai_chat.go, ...)
│   │   └── provider/  provider facades (openai, anthropic, openrouter, ...)
│   ├── core/       public core types
│   │   ├── tool/      tool framework (tool, registry, write, ...)
│   │   ├── skill/     skill discovery
│   │   └── systemcontext/ agent system context
│   ├── mcp/        MCP client + adapter
│   ├── a2a/        A2A (Agent2Agent) support
│   │   ├── client/    outbound thin interface (does not leak a2a-go)
│   │   ├── a2ago/     outbound a2a-go adapter
│   │   └── server/    inbound: AgentExecutor + taskstore.Store + AgentCard + http.Handler
│   ├── computer/   desktop control: Scene, platform backends, agent tools
│   ├── server/     HTTP/SSE API for non-Go hosts
│   ├── jsonschema/ typed JSON Schema AST for tool schemas
│   └── session/    public session-store interfaces (e.g. TurnStore)
├── internal/       engine internals (not importable outside this module)
│   ├── core/       session engine, database, effect utilities, project/reference helpers
│   │   ├── session/ session engine (+ session/runner)
│   │   ├── database/ SQLite + migrations
│   │   ├── effect/  keyed-mutex and other runtime utilities
│   │   ├── util/    wildcard, hash, glob
│   │   ├── project/ project resolution + directories
│   │   └── reference/ ripgrep / installation / wire
│   ├── defs/       load agent/skill definitions from explicit ConfigDirs
│   │   ├── config/  parse {agent,agents}/**/*.md, {mode,modes}/*.md
│   │   └── skill/   scan {skill,skills}/**/SKILL.md
│   └── llm/        LLM internals
│       ├── utils/   record and shared helpers
│       └── protocols/utils/ protocol shared utilities
└── cmd/            standalone commands
    ├── agentd/     multi-transport server and its packages
    ├── computer-mcp/ HTTP-first MCP server for the computer tools
    ├── computerctl/ operator CLI for running/installed app discovery
    ├── visionocr/      macOS Vision OCR helper
    ├── visionocrwin/   Windows Media OCR helper
    └── visionocrlinux/ Tesseract OCR helper
```

- **Visibility rule (enforced):** no exported `pkg/...` symbol may reference an
  `internal/...` type. `make check-boundary` runs an AST check
  (`testdata/boundarycheck.go`) and builds `testdata/external` (a separate
  module that imports only `pkg/...`). A type referenced by the public API must
  live in `pkg/...`; only code used solely within the module goes to
  `internal/...`.
- Public vs internal is decided by **who must name the type**: a type exposed by
  the public API goes to `pkg/...`; a pure engine type goes to `internal/...`.
- `jsonschema/` is a Go-specific typed JSON Schema AST, used by `core/tool` to
  define tool schemas.
- `a2a/` is a Go-specific capability. It depends only on
  `github.com/a2aproject/a2a-go/v2`, and a2a-go types do not cross the
  `a2a/a2ago/` and `a2a/server/` boundaries into the public API.
- `server/` is a Go-specific HTTP/SSE API. It uses `net/http` with plain Go
  structs, keeps `jsonschema` confined to `core/tool`, and deliberately does
  **not** use schema-first/OpenAPI codegen.
- `computer/` is the desktop-control layer. It exposes a `Scene` the agent
  reads, a platform `Backend`, `computer_*` tools, a locator/route graph,
  per-app profiles, and optional OCR grounding; the macOS backend uses the
  Accessibility API and falls back to window capture, the Windows backend uses
  UI Automation for the scene and Win32 input for actions, and the Linux backend
  uses AT-SPI over D-Bus for the scene and X11/XTEST for windows, capture, and
  input.
- `cmd/visionocr/` is a macOS-only Swift helper used by `computer_ocr`;
  `cmd/visionocrwin/` is the Windows helper built on Windows.Media.Ocr;
  `cmd/visionocrlinux/` wraps the Tesseract CLI and parses its TSV word boxes.
  `make visionocr` builds the host helper. Windows needs an OCR language pack
  (installed with the language's "Basic typing" feature); Linux needs
  `tesseract-ocr` plus language packs such as `tesseract-ocr-eng` and
  `tesseract-ocr-chi-sim`. Set `VISIONOCR_LANGUAGES` to an ordered comma list
  such as `en-US,zh-Hans` (Linux also accepts Tesseract names like `eng+chi_sim`;
  its default is `eng+chi_sim`) to choose the engine. The Linux E2E test runs its OCR
  assertions when `tesseract` and `eng` are installed, and skips them otherwise.
  None of these helpers is part of the library build.
- The Windows E2E fixture is `testdata/fixtureappwin/fixture.ps1`; run the
  desktop tests with `COMPUTER_E2E=1 go test ./pkg/computer`.
- `examples/chat` computer tools are **off by default**. Enable them with
  `--computer` plus `--computer-allow <apps>` (or `--computer-allow-all`).
- `cmd/agentd` computer tools are also **off by default**; enable per server with
  the `computer:` block (explicit app allowlist and permission policy), and
  grant the daemon Accessibility + Screen Recording on macOS. On Windows the
  daemon must run in an interactive desktop session; it needs no extra OS
  permission. Windows allow-list entries match the executable name (for example
  `notepad`); UWP host processes are reported by window title.
- On Linux, computer tools require an X11 session: the backend reads windows,
  captures the screen, and injects input through X11/XTEST, and reads the widget
  tree through AT-SPI over D-Bus. Tools are skipped with a warning when no GUI
  session is present (`DISPLAY` and `WAYLAND_DISPLAY` unset) or when the X
  display cannot be opened. GTK apps only publish an accessible tree when
  `org.gnome.desktop.interface toolkit-accessibility` is true
  (`gsettings set org.gnome.desktop.interface toolkit-accessibility true`);
  otherwise the backend falls back to a window-only scene that still supports
  screenshots and coordinate actions. Input synthesis has no extra OS
  permission. The Linux E2E fixture is
  `testdata/fixtureapplinux/fixture.py` (GTK3 via python3-gi); it supports
  `--captcha`, `--icon-captcha`, `--same-title`, and `--title`. Run the aligned
  suite with `COMPUTER_E2E=1 go test -run TestLinux ./pkg/computer`.
- `cmd/` holds standalone commands. `cmd/agentd` is the multi-transport server
  (HTTP/SSE and/or A2A, one client per configured server) with shared packages
  `cmd/agentd/config` (DTOs + validation), `client` (assembly), `media`,
  `storage`, `modelinfo`, `sandbox`, `sandboxmode`, `sandboxpolicy`.
- `cmd/computer-mcp` is the HTTP-first MCP Streamable HTTP server exposing the
  full `pkg/computer` tool catalog to non-Go hosts. It keeps one Controller per
  opencode session, serializes desktop actions, isolates scene refs per session,
  and shares the route graph across sessions when `--graph` is configured.
- `cmd/computerctl` is the operator CLI for app discovery (`computerctl apps`).
  It lists installed and running apps and resolves a query to app identity; it is
  not exposed as an MCP tool.
- Dependency injection is constructor-based; there is no DI container.

## Same-package symbol naming

When several source modules or protocol files are flattened into one Go
package, distinguish same-named symbols with a module/protocol prefix:

- exported: **PascalCase prefix** — `OpenAIChatProtocol`,
  `OpenAIResponsesHTTPRoute`, `FileMutationTarget`, `LocationMutationTarget`;
- unexported: **camelCase prefix** — `openaiChatBody`,
  `openaiResponsesParserState`, `anthropicMessagesImageMIMEs`.

Symbols that already carry a prefix do not get another one (e.g.
`OpenAIChatDefaultBaseURL`).

## Time and unit suffixes

- A time value stored as a **bare integer** must carry an explicit unit suffix:
  `Seconds` for seconds, `Millis` for milliseconds. Do **not** use `Secs` or
  `MS`.
- Prefer `time.Duration` for in-memory time values, and duration strings (for
  example `"15s"`) for config fields parsed with `time.ParseDuration`; those
  field names do not need a unit suffix (`Timeout`, `KeepAlive`, `PresignTTL`).
- Byte-sized fields follow the same principle where the unit is not obvious
  from the type or surrounding block (for example `MaxBodyBytes`).

## Code that breathes

Write code that can be read at a glance: leave a blank line between logical
blocks instead of packing them into a dense wall.

- Separate declarations, early-return guards, loops, and the final `return`.
- Separate independent steps inside a function (setup, work, cleanup).
- Keep one blank line between top-level declarations (types, functions).
- Apply the same rule inside comments that contain code, such as a cgo C
  preamble; it is code, not prose.
- Do not scatter blank lines inside a single expression, and do not leave a
  lone blank line before every one-line `return` when it hurts more than helps.
