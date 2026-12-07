# go-agent-sdk — computer permissions, risk confirmation, and host interaction

> Status: **Proposed.**
> Scope:
> 1. agent markdown guidance for user interaction;
> 2. app/tool permissions plus runtime risk checks for GUI actions;
> 3. one-shot confirmation plus host-level `needs_user` information/manual handoff.
> Relationship: extends `pkg/computer` and `cmd/computer-mcp`; the existing
> `question` tool stays optional and text-only. `docs/DESIGN-COMPUTER-RUNTIME.md`
> owns execution mechanics; this document owns permission and interaction
> decisions.
> Convention: Go snippets are **illustrative only**; code comments must not
> reference section numbers or this document.

## Change log

| Date | Change |
|---|---|
| 2026-12-03 | First draft: risk classes, app confirmation profiles, one-shot confirmation, `needs_user`, no target selector DSL. |
| 2026-12-05 | Rename the host gate to `ConfirmationGate`; complete the gate interface; separate operator app discovery from runtime policy. |
| 2026-12-06 | Tighten policy/runtime boundaries; replace remaining approval terminology; bind grants to app/window. |
| 2026-12-06 | Correct `needs_user` semantics: it is missing information/manual action, not risk confirmation. |

## 1. Current code facts

- `pkg/computer/tools.go` exposes generic tools: `observe`, `find`,
  `element_at`, `activate`, `launch`, `screenshot`, `ocr`, `act`, `click_at`,
  `context_menu`, `drag_at`, `scroll_at`, `key`, `type`, `wait_for`, `routes`,
  `run_route`, `repair`, `profile`, and the CAPTCHA tools.
- App authorization is `cmd/computer-mcp/config` `computer.allow` /
  `computer.allowAll`; computer tools also carry `computer_read` /
  `computer_act` tool permissions.
- The permission engine already has `PermissionRule`, `allow` / `deny` / `ask`,
  permission handlers, hold mode and saved rules.
- `pkg/agent/tool.go` asserts a tool permission before the handler with
  `Resources = ["*"]`. GUI target identity is resolved later, inside the
  controller.
- The agent has a built-in `question` tool. It is optional, text/options-only,
  and can be disabled by tool allowlist or permission rules. Do not assume it is
  available. If it is disabled, there is no generic ask-the-user fallback;
  `needs_user` is not a replacement for `question`.
- `computer_screenshot` returns image content; there is no host-level
  `needs_user` attachment path today.
- There is no GUI target selector config and no `computer_request_user` tool.
  This design does not add them.
- No `RiskJudge`, `ApprovalPolicy`, `ConfirmationGate` or `NeedsUser` code
  exists yet. This document specifies the intended behavior and interfaces.

### 1.1 App identity and the allow list

`computer.allow` matches `Window.App` or `Window.BundleID`, case-insensitively.
It does not normally match the window title.

- **Windows:** `App` is the process executable base name without `.exe`
  (`WeChat`, `WXWork`, `wegame`, `devenv`, ...). UWP hosts and a few shell
  processes fall back to the window title.
- **macOS:** `App` is the AX application name; `BundleID` is used when the
  backend reports it.
- **Linux:** `App` comes from the X11/WM_CLASS or AT-SPI application name.

Typical examples (verify with the actual machine):

| Product | Usually in `allow` |
|---|---|
| WeChat | `WeChat` |
| WeCom / 企业微信 | `WXWork` |
| WeGame | `wegame` |
| Visual Studio 2022 | `devenv` |
| uGit | the observed process name |
| Kingsoft PowerWord | the observed process name |

`Profile.App`, `Profile.BundleID` and `Profile.Aliases` can map a friendly name
to the observed app identity. For example, a profile can define
`"app": "WXWork", "aliases": ["企业微信"]`, allowing the operator to write
`allow: ["企业微信"]`.

The best source of the exact name is the `app` field returned by
`computer_observe` (and the `app` field returned by `computer_activate` /
`computer_launch`). If the app is not allowed yet, use `allowAll` temporarily
for discovery, then replace it with the exact allow list.

### 1.2 App discovery is operator tooling

Do not add a model-facing `computer_apps` / `computer_windows` tool for the MVP:

- `observe`, `activate` and `launch` already return the resolved app name.
- App naming is an operator/configuration concern, not a task-time capability.
- A model-facing "list every running app" tool expands the privacy and
  permission surface without helping the actual GUI task.

App discovery is implemented as the operator-facing `computerctl apps` CLI,
not as an MCP tool. The CLI may use platform enumeration directly; it should not
require a temporary `allowAll` server. It is operator tooling, not policy
consumed by the runtime.

#### Implementation sketch

```text
computerctl apps [--json] [--running] [--installed] [<query>]
```

Default is both installed and running. `--running` lists only visible windows.
`--installed` lists the installed source only; it does not probe running state.

Both sources are merged by app identity:

```json
{
  "query": "企业微信",
  "matches": [
    {
      "name": "企业微信",
      "app": "WXWork",
      "bundleId": "",
      "executable": "WXWork.exe",
      "status": "running",
      "pids": [1234],
      "windows": ["企业微信"]
    }
  ]
}
```

If the app is installed but not running:

```json
{
  "name": "Visual Studio 2022",
  "app": "devenv",
  "executable": "devenv.exe",
  "status": "installed"
}
```

Implementation:

1. Add optional backend capabilities:

```go
type WindowLister interface {
    Windows(context.Context) ([]Window, error)
}

type InstalledAppLister interface {
    InstalledApps(context.Context) ([]InstalledApp, error)
}
```

2. Add operator-only controller/runtime methods that do **not** consult the
   allowlist:

```go
func (c *Controller) Windows(ctx context.Context) ([]Window, error)
func InstalledApps(ctx context.Context) ([]InstalledApp, error)
```

They are not registered as MCP tools.

3. Discovery sources:
   - Windows: Start Menu shortcuts, App Paths registry and executable paths;
     derive `app` from the executable base name. UWP entries may use the display
     name when the executable is not available.
   - macOS: `.app` bundles in `/Applications`, `~/Applications` and
     `/System/Applications`; read `Info.plist` for display name, bundle id and
     executable.
   - Linux: `.desktop` files in XDG application directories; read `Name`,
     `Exec`, `TryExec` and `StartupWMClass`.

4. Merge:
   - key by bundle id first, otherwise app/executable;
   - a running window upgrades the entry to `running`;
   - installed-only entries keep `launch` information;
   - do not guess when two entries are equally good.

5. Query matching, in order:
   - exact display name, alias, app, bundle id or executable;
   - case-insensitive prefix/contains;
   - profile aliases;
   - fuzzy score as a last resort.
   If several candidates remain, return all of them and mark the result
   ambiguous; never pick the first silently.

6. `cmd/computer-mcp/main.go`:
   - detect `os.Args[1] == "apps"` before the server flag set;
   - use a separate `flag.FlagSet` for `--json`, `--running`, `--installed`;
   - build a controller with no allow list and query installed apps separately;
   - print the selected entry or the candidate list;
   - exit non-zero on `ErrNoGUI` / `ErrUnsupported` or no match.

7. Security:
   - the command is local and read-only;
   - it does not register a model-facing tool;
   - it does not require `allowAll`;
   - it should not write window titles to logs or server output.

The command is deterministic; it does not use an LLM to choose the app. The
query may be a product name, Chinese alias, executable name or bundle id. If
the operator wants natural-language selection, the agent can form the query;
the CLI still returns candidates rather than guessing.

Tests:

- fake backend implementing `WindowLister`;
- fake installed-app lister;
- JSON output grouping/dedup;
- running + installed merge;
- query exact/alias/fuzzy/ambiguous;
- `--running` / `--installed` filters;
- no-GUI and no-match error paths;
- verify the command is absent from `Controller.Tools()`.

## 2. Requirements

### R1 — Agent behavior guidance

The agent should continue autonomously when tools can obtain the required facts
and the remaining choice is not user-owned. It may use `question` for user
intent, preference, a choice, missing textual information, or a textual
confirmation only when that optional tool is enabled. If `question` is disabled,
the agent has no generic ask-the-user fallback: it must proceed autonomously or
stop with a clear failure. `needs_user` is not a fallback for `question`; it is
used only when the task itself requires user-supplied information or a manual
action. This is delivered as agent markdown; no code is required to deploy that
part.

### R2 — Existing permissions stay coarse

Keep:

- app allowlist (`computer.allow` / `allowAll`);
- tool permissions (`computer_read` / `computer_act`);
- permission `allow` / `deny` / `ask`.

Do not add user-configurable GUI selectors, window/scope rules or per-button
permission resources. Those are unstable across apps and versions.

### R3 — Runtime risk checks

The runtime must detect high-risk GUI actions:

- payment;
- destructive actions;
- sending/publishing;
- account/authentication actions;
- system/secure-desktop actions;
- unknown mutating targets in high-risk apps.

High-risk actions require a one-shot confirmation. The model cannot supply the
risk classification.

### R4 — Host interaction and confirmation availability

The host must expose whether it can ask the user:

- `available`: MCP elicitation, host UI, IM/Tether or a permission prompt;
- `unavailable`: no interactive channel (for example a pure chat client that
  cannot park and resume an action);
- `unknown`: not probed yet.

High-risk actions must fail closed when confirmation is unavailable. There is
no implicit downgrade and no automatic allow.

### Non-goals

- A generic GUI target selector language.
- Per-button or per-window user configuration.
- Extending `question` with images.
- A new auth/MFA-specific tool.
- Background execution, route replay, `do_steps` or task scheduling.
- Storing plaintext secrets in YAML.

## 3. Agent markdown instructions

```md
## User interaction

**Decision rule:** continue autonomously when existing tools and accessible
sources can obtain the required facts and the remaining choice is not
user-owned. When the next step needs user intent, a preference, a choice among
valid options, a missing textual value, or a textual confirmation, ask through
`question` only if that optional tool is enabled. If `question` is disabled,
there is no generic text fallback: proceed autonomously or stop with a clear
failure. `needs_user` is not a replacement for `question`; use it only when the
task itself requires user-supplied information or a GUI/manual action (for
example login credentials, OTP, QR scan, CAPTCHA, UAC/passkey). Do not use
`question` to compensate for a failed selector, action or script, and do not ask
to offload work the agent can do. `question` is text/options-only; it is not the
GUI image channel and not a substitute for `ConfirmationGate`.

- Authentication may be recursive. MFA is a common example: a step may itself
  require another authentication step. Apply these rules at every step and
  return to the previous step when it completes.
- If a value can be obtained from an accessible mailbox, phone bridge,
  authenticator, browser session or a stored credential permitted by host
  policy, use it. Do not ask by default.
- QR login or transaction: take `computer_screenshot`, then ask the user to scan
  the displayed image. If the host cannot display the image in the conversation,
  use the host's image/user channel or return `needs_user`.
- push, passkey/security key, UAC or password manager: ask the user to complete
  it and wait; use `question` only if a textual handoff is needed. Never capture
  a secure desktop.
- Payment: require explicit confirmation.
- If no available tool or source can provide the value/action, ask with
  `question` when enabled. If the blocker is user-only and `question` is
  unavailable, return `needs_user`/host handoff; never use that for mere
  clarification.
- If progress stalls, distinguish the cause:
  - your selector/action/script failed: fix it or try another approach; do not
    ask the user to solve your implementation problem;
  - a value was rejected or expired: obtain a fresh value/code or ask again;
  - a QR expired: refresh the screenshot/QR;
  - the blocker is genuinely missing user information or a human action: ask.
  Use a small bounded retry count. If the same blocker remains, return failure
  with the last screen/error rather than looping.
- CAPTCHA: use `computer_slider_solve` for sliders and `computer_pick_icons` for
  ordered icons. A verified solve needs no confirmation. For a prompt-based
  image grid, use a dedicated solver if one exists; otherwise ask the user to
  choose or confirm. `selection_unverified` or `unconfirmed` is not success.
- Do not quote, repeat, summarize or persist passwords/OTPs in assistant text,
  logs, profiles, routes or memory. Use them only to fill the target field;
  prefer host secret injection.
- If the user cancels or refuses, stop that path; do not retry or treat it as
  confirmation.
- After the user responds, re-observe the screen and continue from there.
```

The instructions are a preference order, not a closed checklist. Asking is for
a genuine blocker, not for the agent's own failed attempt.

### CAPTCHA behavior

| Shape | Current support | User confirmation |
|---|---|---|
| Slider / puzzle drag | `computer_slider_solve` detects, drags and verifies | Not needed after a verified solve |
| Ordered icon selection | `computer_pick_icons` matches title icons, selects in order and confirms | Not needed after a verified solve |
| Prompt-based image grid | No dedicated solver | Ask the user to choose or confirm |

`selection_unverified` and `unconfirmed` are not success. Prompt-based image
grids use host interaction (`needs_user`), not `question` attachments.

## 4. Permission layers

```text
app allowlist
  → tool permission
  → runtime RiskJudge
  → one-shot confirmation
  → needs_user: handoff and resume
  → execute
  → effect verification
```

### 4.1 App allowlist

`computer.allow` / `allowAll` remain the first gate. Unlisted apps are never
controlled.

### 4.2 Tool permission

`computer_read` / `computer_act` remain unchanged. Existing permission rules
can deny the whole tool or ask for it.

### 4.3 No target-level permission config

Do not add:

- `role` / `identifier` / `scope` policy config;
- window/menu selector configuration;
- permission resources that encode GUI targets.

Reason: target identity is unstable, app updates break it, and the model can
bypass element rules through coordinates, keys or OCR. Risk is handled by the
runtime instead of a selector DSL.

### 4.4 RiskJudge is not a permission rule

RiskJudge is a runtime classifier. It can trigger `ask`/handoff, but it is not a
user-configured `PermissionRule` and does not replace `computer_act` permission.

## 5. Risk model

```go
type RiskClass string

const (
    RiskRead        RiskClass = "read"
    RiskWrite       RiskClass = "write"
    RiskExternal    RiskClass = "external"
    RiskSend        RiskClass = "send"
    RiskDestructive RiskClass = "destructive"
    RiskPayment     RiskClass = "payment"
    RiskAuth        RiskClass = "auth"
    RiskSystem      RiskClass = "system"
    RiskUnknown     RiskClass = "unknown"
)

type RiskAssessment struct {
    Class                RiskClass
    Reasons              []string
    RequiresConfirmation bool
    Deny                 bool
    Confidence           float64
}
```

### 5.1 RiskJudge input

The controller fills the input; the model does not:

```go
type RiskInput struct {
    App        string
    BundleID   string
    Window     string
    ScreenID   string
    Node       *Node       // resolved target, if any
    Action     string      // press/setValue/key/click/drag
    Args       map[string]any
    Profile    *Profile    // host-owned app confirmation profile
    Foreground bool
}
```

The model may supply `ref`, coordinates, action and args. It cannot supply
`risk`, `requiresConfirmation`, `targetName`, `profile` or any other decision
field.

### 5.2 App confirmation profile

```json
{
  "app": "BankApp",
  "aliases": ["Bank"],
  "mode": "strict"
}
```

`mode` is one of:

- `relaxed`: confirm payment/destructive/auth only;
- `standard`: confirm payment/destructive/auth/send;
- `strict`: confirm all mutating actions; unresolved mutating targets are
  confirmed or denied.

No per-button config. If a specific app needs curated exceptions, keep them in
code with tests, not in user-configurable selectors.

### 5.3 Classification

Use:

- target role/name/identifier;
- app confirmation profile;
- action type;
- password/verification/account-security context;
- payment/destructive/send keywords;
- whether the target was resolved.

Default decisions:

| Class | Default |
|---|---|
| `read` | allow |
| `write` | allow for low/normal apps |
| `external` | allow; configurable to ask |
| `send` | ask |
| `destructive` | ask |
| `payment` | ask |
| `auth` | ask |
| `system` | handoff |
| `unknown` | ask for high-risk apps; normal write handling otherwise |

Rules:

- Highest risk wins.
- Explicit `deny` config can block a class.
- No default `deny`.
- Unresolved mutating target in a high-risk app: ask/deny, never allow.
- `Node.Value` may be shown in the confirmation (for example an amount), but is
  not used as the target identity.

## 6. One-shot confirmation

```go
type ConfirmationRequest struct {
    Action        string
    App           string
    Window        string
    Target        string // human-readable target summary, not config
    Class         RiskClass
    Reasons       []string
    Text          string
    Amount        string
    ScreenshotRef string
}

type ConfirmationGrant struct {
    Action    string
    App       string
    Window    string
    Target    string
    Text      string
    Amount    string
    ExpiresAt time.Time
    StepsLeft int
}

type ConfirmationGate interface {
    Confirm(ctx context.Context, req ConfirmationRequest) (ConfirmationGrant, error)
}
```

`ConfirmationGate` is implemented by the host. It may use the permission
handler, MCP elicitation or a desktop prompt. It must not depend on
the optional `question` tool.

Rules:

- One confirmation authorizes one matching action only.
- Bind action + app/window + target + typed text + amount.
- No `Always` for payment/destructive/auth/send.
- A mismatch, expiry, cancellation or refusal invalidates the grant.
- User refusal stops the path; do not retry.
- If no confirmation channel is available, do not execute.

## 7. Confirmation availability

`computer-mcp` must not assume it can ask. Report:

```json
{"confirmation": "available | unavailable | unknown"}
```

Behavior:

- low-risk action, confirmation unavailable: proceed (no confirmation needed);
- high-risk action, available: ask once;
- high-risk action, unavailable/unknown: return `confirmation_unavailable`, do
  not execute; `needs_user` is a separate missing-information flow;
- no implicit downgrade;
- no `allowUnconfirmed` default escape hatch.

A pure chat client that cannot park and resume a pending action is
`unavailable`. It can still run low-risk actions and read-only tasks, but not
high-risk ones.

The host should report this field to the model/runtime. If it reports
`unavailable` or `unknown`, high-risk actions must fail closed; the runtime must
not infer availability from the presence of `question`.

## 8. NeedsUser: missing information or manual action

`needs_user` is not an authorization prompt. It means the task cannot continue
until the user supplies information or performs an action. Risk confirmation is
a separate `ConfirmationGate` flow; the two may share a host transport but are
not the same semantic.

Core invariant: `needs_user` is a resumable host handoff for a task that would
otherwise dead-end. It is independent of whether the optional `question` tool is
enabled. It is not a fallback for `question`, not a confirmation gate, and not
just an error report: the host resolves the pending interaction and the same
task resumes from that point.

Behavior without `needs_user`:

- `question` enabled: the agent may ask and block, or still report that it cannot
  obtain the value;
- `question` disabled: the agent may stop or fail with a clear error;
- neither case preserves a pending task for later continuation.

`needs_user` must exist independently of `question`. With it, the host records
the pending dependency, resolves it, and resumes the same tool call or task step.

```go
type InteractionAttachment struct {
    URI         string
    MIME        string
    Name        *string
    Description *string
    MediaSource string
}

type NeedsUserField struct {
    Name     string
    Label    string
    Kind     string // text, password, otp, choice
    Required bool
    Secret   bool
}

type NeedsUser struct {
    ID          string
    SessionID   string
    ToolCallID  string
    Reason      string
    Prompt      string
    Fields      []NeedsUserField
    Attachments []InteractionAttachment
    ExpiresAt   time.Time
}

type NeedsUserResult struct {
    ID     string
    Action string // submitted, done, cancelled
    Values map[string]string
}

type NeedsUserGate interface {
    Need(ctx context.Context, req NeedsUser) (NeedsUserResult, error)
}
```

Uses:

- login or account information the agent does not have;
- QR scan;
- OTP or SMS verification;
- CAPTCHA image grid;
- UAC/passkey handoff;
- unresolved target takeover.

Secrets supplied through `Fields` or host secret injection must not be added to
the model context or logs. `question` remains optional text-only; it is not the
GUI image channel and is not required.

## 9. Execution pipeline

All mutating tools:

- `act`
- `click_at`
- `drag_at`
- `scroll_at`
- `key`
- `type`
- `context_menu`
- `slider_solve`
- `pick_icons`
- `run_route` each step

Pipeline:

```text
resolve target
  → app allowlist
  → tool permission
  → RiskJudge
  → allow: continue
  → ask: ConfirmationGate
  → needs_user: return NeedsUser; resume after user action
  → deny: stop

after allow or confirmation:
  → execute
  → effect verification
  → record
```

`click_at` resolves the point to an element before RiskJudge. If it cannot:

- high-risk app: ask/deny;
- low/normal app: treat as normal write;
- the model cannot declare the point safe.

## 10. Code changes

| File | Change |
|---|---|
| `pkg/computer/risk.go` | `RiskClass`, `RiskInput`, `RiskAssessment`, `Judge`. |
| `pkg/computer/profile.go` | `Profile.Risk` (`low`/`normal`/`high`). |
| `pkg/computer/controller.go` | Run RiskJudge after target resolution; inject `ConfirmationGate`. |
| `pkg/computer/tools.go` | Ensure every mutation path uses the controller risk check. |
| `pkg/computer/confirmation.go` | `ConfirmationRequest`, `ConfirmationGrant`, one-shot consumption. |
| `pkg/computer/scene.go` | Optional risk/danger marker for model visibility. |
| `cmd/computer-mcp/config` | `computer.approvals` app modes; no selector rules. |
| `cmd/computer-mcp/session` | Build profiles; implement `ConfirmationGate`. |
| `cmd/computer-mcp/tools` | Map `needs_user` / `confirmation_unavailable` / `risk_denied`. |
| Host | Render `needs_user` attachments and resume sessions. |

No changes to:

- `agent.Tool` permission resources;
- `PermissionRule` shape;
- `question` schema;
- `computer_request_user` (not added).

## 11. Configuration

```yaml
computer:
  allow: ["BankApp", "MailApp"]

  approvals:
    default: standard
    apps:
      BankApp:
        mode: strict
        deny: [payment]
      MailApp:
        mode: standard
        confirm: [send, external]
```

Rules:

- no `enabled` flag; RiskJudge always runs;
- no target selectors;
- no implicit confirmation downgrade;
- confirmation availability is detected/reported, not configured away.

## 12. Implementation order

### Stage 1 — agent markdown

- Add the §3 block to the intended agent markdown.
- No code change.

### Stage 2 — risk and confirmation

- Add RiskJudge and app confirmation modes.
- Add one-shot confirmation.
- Wire all mutation paths.
- Add confirmation availability to `computer-mcp`.
- Fail closed for high-risk actions without a channel.

### Stage 3 — host interaction

- Add `needs_user` with attachments.
- Render screenshots in the host UI/IM.
- Resume the session after user input.
- Keep `question` optional and text-only.

Acceptance criteria:

- `NeedsUser` exists independently of `question`;
- a pending interaction can be stored, answered by the host and resumed;
- secrets and attachments do not enter the model context;
- `ConfirmationGate` remains a separate authorization path.

## 13. Testing

- Risk classes and highest-risk-wins.
- App levels low/normal/high.
- Resolved and unresolved targets.
- Model cannot supply risk fields.
- One-shot grant match/mismatch/expiry/cancel/refusal.
- Confirmation available/unavailable/unknown.
- High-risk without channel fails; low-risk without channel succeeds.
- `question` denied/absent; needs_user still works.
- `click_at` unresolved coordinate behavior.
- All mutation tools pass through RiskJudge.
- Existing tests pass with default risk profile.

## 14. Decisions

- App/tool permissions remain coarse; no GUI selector config.
- Risk is runtime-classified; configuration is app-level only.
- Payment/destructive/auth/send default to ask; system to handoff.
- No implicit downgrade; no default `allowUnconfirmed`.
- One-shot confirmation; no `Always` for high-risk.
- `question` is optional text-only; `needs_user` owns GUI images/handoff.

## 15. Open questions

- Exact keyword/role tables for payment/destructive/send/auth.
- Whether `Amount` should be extracted automatically or only shown when
  supplied by the user/host.
- Which host is the first `needs_user` implementation.
- Whether code-owned app hints are needed beyond app-level
  `relaxed/standard/strict`.

## References

- `pkg/computer/tools.go`
- `pkg/computer/controller.go`
- `pkg/computer/profile.go`
- `pkg/computer/scene.go`
- `pkg/agent/tool.go`
- `pkg/schema/permission.go`
- `pkg/core/question.go`
- `pkg/core/tool/question.go`
- `pkg/agent/question.go`
- `cmd/computer-mcp`
- `cmd/computerctl`
- Runtime design: `docs/DESIGN-COMPUTER-RUNTIME.md`
