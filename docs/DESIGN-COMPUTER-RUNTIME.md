# go-agent-sdk — computer runtime design (Mika-informed)

> Status: **Proposed.**
> Scope: the runtime around the existing `pkg/computer` tools: a single action
> gateway, batched steps, screen/route memory, and task scheduling for desktop
> control; web tasks run through a separate CDP executor, and native isolation is
> a deployment choice (VM/Sandbox/separate session).
> Relationship: this is the runtime design. Authentication, risk confirmation
> and host interaction are specified in `docs/DESIGN-COMPUTER-POLICY.md`; this
> runtime consumes the policy's risk and confirmation decisions and surfaces
> `NeedsUser` handoffs. The `question` tool is optional and text-only, not a
> runtime dependency.
> Source material: Mika ([wangzan101/Mika](https://github.com/wangzan101/Mika)),
> analysed at commit `d998e0f`.
> Convention: Go snippets are **illustrative only**; code comments must not
> reference section numbers or this document.

## Change log

| Date | Change |
|---|---|
| 2026-12-03 | First draft: Mika-informed runtime layers, action gateway, batches, screen/route memory, scheduling, rollout. |
| 2026-12-05 | Align risk confirmation and `needs_user` with the policy document; remove the duplicate approval interface; clarify batch and tool boundaries. |
| 2026-12-06 | Tighten the policy/runtime boundary; replace remaining approval terminology with confirmation. |
| 2026-12-09 | Drop same-desktop `background`/`auto` execution: Windows has one foreground window per session and CEF/Electron ignore posted input. Keep `foreground` (default) and reserve `isolated`; add a separate web executor over CDP for browser tasks. |
| 2026-12-09 | Remove `isolated` as a controller surface too. Native isolation is a deployment choice (Hyper-V VM / Windows Sandbox / separate logon session); `pkg/computer` keeps only `foreground`, and web tasks use the CDP executor. |

## 1. Why this document exists

`pkg/computer` already exposes generic desktop primitives:

`observe`, `find`, `element_at`, `activate`, `launch`, `screenshot`, `ocr`,
`act`, `click_at`, `context_menu`, `drag_at`, `scroll_at`, `key`, `type`,
`wait_for`, `routes`, `run_route`, `repair`, `profile`, and the CAPTCHA tools.

Those tools do not know whether the user is logging in, completing MFA, paying,
or editing a document. That is correct and should stay. The agent decides from
the screen; the tools execute UI actions.

The gap is not authentication. The gap is the runtime around those tools:

- actions do not have a single, guarded execution pipeline with an explicit
  effect classification;
- there is no batch tool for known sequences;
- route memory exists but has no screen identity, outcome gate, or reliable
  replay/divergence model;
- `computer-mcp` serializes every session with one global mutex;
- there is no task queue, per-app ownership, or user-takeover state machine.

Mika solves these runtime problems well on Android. This document extracts the
portable parts.

## 2. Goals and non-goals

### Goals

- Keep the existing generic computer tools and their scenario-agnostic surface.
- Make every UI-changing action pass through one action executor.
- Classify what an action actually did, instead of equating "tool returned" with
  "the UI changed".
- Add bounded `do_steps` batches with per-step expectations.
- Add screen maps and route replay as an optimization, never an authority.
- Only learn routes after a task is actually successful.
- Support same-app serialization, cross-app concurrency, cancellation, and user
  takeover.
- Keep the `foreground` path as the only native execution surface. True background
  is delegated to a separate web executor (CDP) for pages; native isolation is a
  deployment choice (VM/Sandbox/separate session), not a same-desktop input mode.

### Non-goals

- Adding login/MFA/auth policy or a dedicated auth tool.
- Porting Android virtual displays, ADB pairing, shell helpers, or
  AccessibilityService.
- Reproducing every Mika feature (voice, calls, mini-apps, sandbox, remote
  relay).
- Replacing the agent loop or `question` tool.
- Same-desktop background **input** on Windows: there is one foreground window
  per session and CEF/Electron ignore posted input, so it is out of scope.
- Promising that every desktop app can run fully in the same-desktop background.

## 3. Current Go state

| Area | Current implementation | Gap |
|---|---|---|
| Tools | `pkg/computer/tools.go` exposes 21 generic tools today. | No batch tool; limited tool metadata. This design adds `computer_do_steps` and `computer_screens`. |
| Action | `Controller.act` calls `Perform`, re-observes, returns `ActResult.Diff`. | No effect classification, guards, pacing, or policy risk confirmation. |
| Execution | `Act`, `Synthesize`, `RunRoute` run on the foreground surface (activate + real input). | Web tasks need a separate CDP executor; native isolation is a deployment concern. |
| Routes | `pkg/computer/graph.go` has transitions, routes, `RunRoute`, `Repair`; `Scene.Fingerprint` exists. | No semantic screen nodes/IDs, success gate, miss counters, slots, or replay divergence. |
| App knowledge | Static `Profile`/`Region` from JSON. | No learned app knowledge or screen maps. |
| Scheduling | `cmd/computer-mcp/session.Manager` has one global `toolMu` (compatibility baseline). | No per-app lock, queue, seat limit, or takeover. |
| User input | Permission handler / host `needs_user`; `question` is an optional text channel. | Runtime must not depend on `question`; confirmation availability is explicit. |
| Observation | `Scene`, `Node`, `ScreenshotResult`, `ActResult.Diff`. | No evidence ledger or normalized screenshot contract. |

## 4. Design principles

1. **Tools stay generic.**
   Do not add login/MFA/business-specific tools. The agent recognizes the screen
   and chooses tool calls.

2. **One mutation gateway.**
   Every UI-changing operation goes through the action executor. Tool choice
   cannot bypass guards, risk confirmation, pacing, verification, or recording.

3. **Effects are explicit.**
   An action returns `done`, `small_change`, `no_effect`, or `place_changed`.
   The model and the guard state machine consume that result.

4. **Batches are orchestration, not a shortcut.**
   Each batch step still enters the same executor.

5. **Replay is an optimization.**
   A host may try a route before the first model turn when preconditions match.
   Any doubt stops the replay and hands the current screen back to the model.

6. **Learn only from success.**
   Routes, screen maps, and learned knowledge are promoted only after the task
   outcome is known to be successful.

7. **Same app, one owner.**
   Two runs may not drive the same app at the same time. Different apps may run
   concurrently when the backend supports it.

8. **User takeover is a state, not an error.**
   A task can wait for a human and resume from the current screen.

## 5. Target architecture

```text
computer-mcp / host
├── Run/Task Manager
│   ├── global run capacity
│   ├── per-session queue
│   ├── desktop seats
│   └── per-app ownership
├── Computer Runtime
│   ├── Surface        foreground (real input)
│   ├── WebExecutor    CDP browser (dedicated instance, no OS focus)
│   ├── Observer       scene, screenshot, OCR, frame diff
│   ├── ActionExecutor guards, confirmation gate, pacing, execute, verify
│   ├── ScreenMap      screen nodes, anchors, transitions
│   ├── RouteMemory    routes, replay, miss counters, staleness
│   └── EvidenceLedger observations and sources
└── Tools
    ├── existing computer_* tools
    ├── computer_do_steps
    └── computer_screens
```

The runtime lives under `pkg/computer` where it belongs to the public computer
API. Queueing/seat policy may live in `cmd/computer-mcp` or another host.

## 6. Execution: foreground and a separate web executor

There is one native execution surface today, `foreground`, plus an independent
web executor. They are complementary and chosen per task.

| Executor | Drives | Focus | Use |
|---|---|---|---|
| `foreground` | any native window via UIA/AX/AT-SPI + real input | activates the target | native control |
| Web (CDP) | pages via the Chrome DevTools Protocol | none (headless or a dedicated instance) | web tasks without stealing focus |

Rules:

- **Same-desktop background input is not implemented.** Windows has a single
  foreground window per session, and CEF/Electron ignore posted input, so driving
  a hidden same-desktop window reliably is not possible. Do not promise it.
- `foreground` activates the target and uses real input; it works for any native
  app (including WeGame, once the agent runs elevated).
- **Isolation is a deployment choice, not a controller surface.** To run native
  apps with their own focus and without disturbing the user, run the whole agent
  in a separate environment: a Hyper-V VM, Windows Sandbox, or a separate logon
  session. Inside that environment the foreground surface is already isolated;
  `pkg/computer` needs no extra mode for it.
- Web tasks use the CDP executor regardless of the desktop: launch or attach to a
  browser with a dedicated `--user-data-dir`, then navigate, read the DOM, click,
  type, and screenshot without touching the user's window.

Backends report what they can do on the foreground surface:

```go
type SurfaceCapabilities struct {
    SemanticActions bool
}
```

Implementation mapping:

- `ObserveApp` already supports non-frontmost observation.
- `Act`, `Synthesize`, and `RunRoute` run on `foreground` (activate + real input).
- Web pages are driven by a separate `browser` package over CDP, not by the
  desktop tools.
- Windows: UIA patterns for reads, real input (SendInput) for actions.
- macOS: AX actions for reads, CGEvent for foreground input; keep Screen
  Recording/Accessibility permission checks.
- Linux: AT-SPI and X11/XTEST on the foreground surface.

### 6.1 Web executor (CDP)

Web tasks are not a desktop surface. The runtime drives pages through the Chrome
DevTools Protocol on a dedicated browser instance:

- launch Chrome/Chromium/Edge with `--remote-debugging-port` and a dedicated
  `--user-data-dir` (so logins persist without touching the user's profile), or
  attach to a user-started debugging endpoint;
- prefer `headless=new` for invisible work, or a dedicated visible window when
  the user must watch;
- tools: `browser_open`, `browser_read` (DOM text, links, structure),
  `browser_click`, `browser_type`, `browser_screenshot`, `browser_eval`,
  `browser_download`;
- no OS focus is involved, so navigation and text entry are reliable where
  same-desktop background input is not.

The web executor and the native executors cooperate through shared files and the
evidence ledger (for example, a page download that is then uploaded by a native
app in an isolated session).

## 7. ActionExecutor

### 7.1 Request and result

```go
type ActionRequest struct {
    App        string
    Window     string
    SnapshotID string
    Ref        string // snapshot-scoped; only valid for the current observation
    Target     *Locator // durable selector; preferred for batch and route
    Action     string
    Args       map[string]any
    Goal       string
    Origin     string // model, batch, route, script
}

type ActionEffect string

const (
    EffectDone         ActionEffect = "done"
    EffectSmallChange  ActionEffect = "small_change"
    EffectNoEffect     ActionEffect = "no_effect"
    EffectPlaceChanged ActionEffect = "place_changed"
)

type ActionResult struct {
    OK           bool
    Verified     bool
    Effect       ActionEffect
    Diff         Diff
    Hint         string
    ErrorCode    string
    ErrorMessage string
}
```

The executor also returns a Go `error` for control flow; `ActionResult` carries
stable strings for tool/model output and must not expose an `error` field over
the wire.

`Ref` is only valid for the current `SnapshotID`; batch and route execution use
`Target` so a later step does not depend on a stale node id. `Scene` needs a
snapshot/generation id (a monotonically increasing counter or the fingerprint
plus a sequence) so the executor can reject a stale ref.

Resolution order:

1. `Target` is set: resolve it against the current scene; it must match exactly
   one node. Multiple matches return `ErrAmbiguousTarget`.
2. `Target` is empty and `Ref` is set: `SnapshotID` must match the current
   scene; otherwise return `ErrStaleRef`.
3. Neither is set: the action is rejected for an element action. A synthetic
   coordinate action uses its explicit `x`/`y` args instead.

`ErrAmbiguousTarget` is implemented today. `ErrStaleRef` (snapshot-id staleness),
`ErrNeedsForeground` (background surface), and `ErrRiskDenied` are future sentinels
for the ActionExecutor; the MCP layer maps the errors it can actually receive to
stable tool error codes.

The existing `Controller.Act` and `ActResult` can evolve into this shape rather
than introducing a parallel API.

### 7.2 Fixed order

```text
resolve target
  → app/window policy
  → pre-action guards
  → lock / screen gate
  → risk confirmation
  → pacing
  → execute
  → settle / re-observe
  → effect classification
  → guard update
  → record transition
  → return result
```

This mirrors Mika `ActionExecutor.kt:47-78,130-218`.

All mutating tools must enter this pipeline. That includes `computer_act`,
`click_at`, `drag_at`, `scroll_at`, `key`, `type`, `context_menu`,
`slider_solve`, `pick_icons`, and route/batch execution. If only
`Controller.Act` is wrapped, the other tools still bypass guards and effect
verification.

`computer_activate` and `computer_launch` are lifecycle operations, not element
actions. They must still pass app/window authorization and Surface policy, but
may return a lifecycle result rather than an `ActionEffect`; they must not
bypass the app allow list or surface fallback rules.

Use an internal capability token to enforce the boundary:

```go
type actionPass struct{ _ [0]struct{} }

func (c *Controller) execute(ctx context.Context, pass actionPass, req ActionRequest) (ActionResult, error)
```

The token is created only inside the executor package. Public convenience
methods (`Act`, `Synthesize`, `ClickAt`, etc.) construct a request and call
`execute`; they do not perform UI changes themselves.

### 7.3 Effect classification

Use evidence already available in Go:

- before/after `Scene` fingerprints;
- added/removed/changed nodes and values;
- foreground app/window change;
- typed-text readback for `setValue`;
- screenshot/frame-grid diff only when the tree is thin.

Do not silently report success when the tree did not change. A no-effect action
is a first-class result.

### 7.4 Guards and pacing

Keep pure ladders:

- repeated no-effect actions;
- same screen visited too many times;
- reread loops;
- repeated failures;
- app leaving the foreground;
- step/action budget.

Pacing is clock-injected and cancellable. It belongs in the executor, not in each
tool handler.

### 7.5 Risk confirmation

The runtime does not define its own confirmation UI or a second confirmation
model. Risk classification and one-shot confirmation live in
`docs/DESIGN-COMPUTER-POLICY.md`; the executor consumes that decision.

```text
resolve target
  → policy risk decision
  → allow: execute
  → ask: host ConfirmationGate
  → deny: stop
```

Rules:

- The grant is one-shot and bound to action, app/window, target, typed text and
  amount.
- No `Always` for high-risk actions.
- A mismatch, expiry, cancellation or refusal invalidates the grant.
- If confirmation is unavailable, the action fails closed.
- The runtime must not depend on `question`; `question` is only an optional
  text channel.
- If a native task needs isolation (its own focus, no disturbance), the host runs
  the whole agent in a VM/Sandbox/separate session; this is a deployment choice,
  not a separate confirmation mechanism.
- Tool permission and risk confirmation are additive: both must allow the
  action.

## 8. `computer_do_steps`

Add one generic batch tool:

```json
{
  "goal": "fill the form",
  "steps": [
    {
      "target": {"identifier": "save"},
      "action": "press"
    },
    {
      "target": {"role": "AXTextField", "name": "Name"},
      "action": "setValue",
      "args": {"value": "Mika"},
      "expect": {"type": "text_present", "text": "Saved"},
      "timeoutMillis": 5000
    },
    {
      "action": "wait",
      "expect": {"type": "element_present", "name": "Done"},
      "timeoutMillis": 8000
    }
  ]
}
```

Each step is either one action plus an optional post-action expectation, or a
`wait` step with an expectation. The P0 batch surface supports only
`computer_act` actions (`press`, `focus`, `setValue`, `scroll`, `showMenu`) and
`wait`; `click_at`, `drag_at`, `key`, and `type` remain separate tool calls.

Schema:

| Field | Meaning |
|---|---|
| `target` | Durable `Locator` (`identifier` preferred, then role/name); required for non-`wait` steps. |
| `ref` | Snapshot-scoped ref; allowed only for a single-step batch or the first step with a pinned snapshot. If both `target` and `ref` are set, `target` wins. |
| `action` | `computer_act` action or `wait`. |
| `args` | Action arguments, including `value` for `setValue`. |
| `expect` | Optional condition after the action: `text_present`, `text_gone`, `app`, `element_present`, `element_gone`. |
| `timeoutMillis` | Wait budget for the expectation; default 8000, max 20000. |

Expectation semantics:

| Result | No expectation | With expectation |
|---|---|---|
| `done` | continue | continue only if expectation passes |
| `small_change` | continue | continue only if expectation passes |
| `no_effect` | stop | stop |
| `place_changed` | stop | continue only if expectation is `app` and matches |

Rules:

- 1–20 steps, bounded.
- Every action step goes through `ActionExecutor`; `wait` does not mutate.
- A batch must stay on one app/window surface; a step that switches app is a
  stop, not a continuation.
- A durable locator must resolve to exactly one target; multiple matches stop
  the batch and ask for a more specific selector.
- Stop on expectation mismatch, app switch, guard stop, or a user message.
- If the next step requires risk confirmation, stop before executing it. A batch
  step does not consume or extend a high-risk grant.
- Return `stoppedAt`, the current scene summary, and a compact list of completed
  steps.
- A batch is not a transaction; report exactly how far it got.

Mika reference: `BatchRunner.kt:99-212` (validation, one surface, settle between
steps, stop conditions, per-step waits, no confirmation-consuming steps).

## 9. ScreenMap and route memory

### 9.1 ScreenMap

```go
type Screen struct {
    ID         string // deterministic opaque id
    Label      string // human-readable alias, not used as identity
    App        string
    Signature  string // normalized stable anchors
    Anchors    []Anchor
    Visits     int
    Status     string // provisional | confirmed
    ObservedAtSeconds int64
    AppVersion string
}

type ScreenEdge struct {
    From       string
    To         string
    Action     string
    Target     Locator
    Count      int
    Misses     int
    LastSeenSeconds int64
    AppVersion string
}
```

Screen IDs are deterministic and opaque; the human-readable name is a separate
`Label`/alias, not the identity. Derive the ID from app + a normalized stable
anchor signature, never from a window title or user data. Anchors should be
richer than Mika's three strings: use role, identifier, stable label, and a
layout bucket. If a user wants `wecom/settings/account-security`, store that as
an alias while the ID remains stable.

Discovery tool:

```json
{"app": "WeCom", "current": false}
```

It returns screen records with `id`, `label`, `app`, `anchors`, `visits`,
`status`, `observedAtSeconds`, and `appVersion`. `current: true` returns only
the screen currently observed by the controller. The tool is read-only.

`computer_screens` is an MCP read tool for the ScreenMap. App discovery is a
separate operator-only CLI, `computerctl apps`; it is not exposed to the model.
Do not merge these two capabilities.

Recognition is model-free:

- match anchors against the current scene;
- score coverage × rarity;
- return `unknown` below a confidence threshold;
- never guess a screen just because one anchor matched;
- down-rank or expire a screen when `AppVersion` changes or `ObservedAtSeconds` is
  older than the configured TTL.

Signature construction: take stable node identifiers/resource ids, otherwise
role + normalized name; drop values, typed text, dynamic list contents, and
digits/currency; sort; include a coarse layout bucket. Hash the result for `ID`.
`Label` is operator-provided and must not contain chat names, file names,
document titles, or other user data.

Store one JSON file per app under `screenMapDir`, written with a temporary file
and atomic rename. A corrupt file is ignored/quarantined, not overwritten. An
`AppVersion` mismatch marks the screen stale; a TTL expiry forces re-observation
before the screen is used for replay.

Mika references: `ScreenRecognizer.kt:15-44`, `ScreenNode.kt:43-53`,
`ScreenGraph.kt:13-49`, `ScreenMapBuilder.kt`.

### 9.2 Route

Extend `Route` with the fields Mika has and Go lacks:

```go
type Route struct {
    ID           string
    App          string
    Goal         string
    Template     string   // goal with slot values replaced by {n}
    Slots        int      // number of slots, matching Mika
    SlotNames    []string // optional labels for diagnostics
    Run          string   // run that produced the candidate
    From         string   // starting screen fingerprint/id
    To           string   // final screen fingerprint/id
    Steps        []Step
    Successes    int
    Misses       int
    MissStep     int
    Disabled     bool
    AppVersions  map[string]string
    LastVerifiedSeconds int64
    Stale        bool
}
```

Recording rules:

- Only record actions that produced a real effect.
- Do not record protected/secret actions or actions requiring takeover.
- Parameterize values that came from the goal; never store typed secrets.
- Do not save/route-promote until the task outcome is success (`LearnGate`).

Recording is two-phase:

1. `RecordTransition` may persist a verified transition immediately for
   diagnostics and crash recovery.
2. `PromoteRun(runID)` builds or updates a `Route` only after `LearnGate.Done`.
   A failed or canceled run leaves transitions but no reusable route.

`pkg/computer` does not know the task outcome. The host calls `PromoteRun` after
its own success determination; `Graph.Record` must not chain a `Route` merely
because an action was verified.

Replay rules:

- Match app + goal/slots before the first model call.
- Verify app/window and at least the expected anchors.
- Resolve each step against a fresh scene.
- Stop on the first mismatch; return expected vs seen and the current scene.
- Disable a route after two consecutive misses at the same step.
- Check app version and last-verified time before replay.

App version comes from the backend/profile metadata and is stored on
`Transition.Version` (the existing field) and `Route.AppVersions`. If both the
route and current app expose a version and they differ, skip/disable the route.
If either side is unknown, allow replay only with full anchor checks and mark
the result `version_unchecked`; do not silently treat an unknown version as
matching.

Mika references: `Route.kt:19-147`, `RouteRecorder.kt:34-118`,
`RouteMatcher.kt:41-164`, `Replayer.kt:62-154`, `RouteReplay.kt:56-157`.

`pkg/computer` exposes:

```go
type ReplayResult struct {
    RouteID    string
    Slots      map[string]string
    Completed  bool
    DivergedAt int
    Expected   string
    Seen       string
    Scene      *Scene
}

func (c *Controller) ReplayRoute(ctx context.Context, app, goal string) (ReplayResult, error)
```

The matcher extracts slots from `goal`; the result includes them for diagnostics.
The method does not own the agent loop. A host that wants pre-model replay calls
it before creating the first model turn and appends the replay outcome to the
session. The MCP `run_route` tool remains an explicit model-invoked path. The
runtime must not assume that a route was attempted automatically.

### 9.3 LearnGate

Add a single gate:

```go
func (g LearnGate) Done(outcome Outcome) bool
```

Routes, screen-map promotion, and learned app notes must consume the same gate.
Do not duplicate success logic in each learner.

Mika reference: `LearnGate.kt:12-21`.

## 10. Task runtime

This layer is primarily for `computer-mcp` and other long-lived hosts. Package
ownership is explicit:

| Layer | Owner |
|---|---|
| Surface, ActionExecutor, ScreenMap, Route, effect classification | `pkg/computer` |
| Run state, per-session queue, desktop seats, takeover UI | `cmd/computer-mcp` or another host |

`pkg/computer` exposes run primitives only where they are backend-neutral; it
must not depend on MCP session ids or a host task store.

### 10.1 Run

```go
type RunState string

const (
    RunQueued      RunState = "queued"
    RunRunning     RunState = "running"
    RunWaitingUser RunState = "waiting_user"
    RunPaused      RunState = "paused"
    RunCanceled    RunState = "canceled"
    RunEnded       RunState = "ended"
)
```

The types below are host-side unless they are later moved into a backend-neutral
runtime package.

Each run has:

- session/conversation id;
- goal and current turn;
- current app ownership;
- a desktop seat;
- an inbox for user steering, answers, confirmation, and cancellation.

### 10.2 Scheduling

Use three levels, like Mika:

1. **Global run capacity** — cheap tasks may run concurrently.
2. **Desktop seats** — only N runs may drive the desktop at once.
3. **Per-app ownership** — one run owns an app/window at a time.

Rules:

- Same app: serialize.
- Different apps: parallel when the backend permits.
- Waiting for a busy app does not fail the run; it publishes a waiting state.
- Cancellation while queued is different from cancellation while running.
- A run waiting for a human keeps its seat or releases it according to policy.
- If confirmation is unavailable, a high-risk action fails closed; it does not
  wait indefinitely.

Ownership is not just the app name:

```go
type OwnershipKey struct {
    BundleID   string
    App        string
    User       string // account/profile when available
    WindowID   string // backend window id when the app has multiple windows
    WindowClass string
}
```

A window-level action uses the narrowest key the backend can provide. An
app-global operation (launch, quit, global menu) uses the app/user key. Two
windows of the same app may run concurrently only when the backend can isolate
input per window; otherwise they share the app key. Context menus inherit the
origin window key.

Go mapping:

- Replace `cmd/computer-mcp/session.Manager.toolMu` with a resource scheduler.
- Keep one `Controller` per session, but add app ownership and seat acquisition.
- Do not rely on a single global lock for unrelated apps.

Mika references: `TaskRegistry.kt:52-159`, `PhoneSeats.kt`, `ResourceScheduler.kt`,
`RunInbox.kt`.

### 10.3 User takeover

Takeover is a queued state:

1. Move the target window/app to the user's active desktop.
2. Stop sending agent input.
3. Wait for the user to finish.
4. Move the target back if needed.
5. Re-observe and verify before resuming.
6. If the user closed the app, reopen it when possible.

Only one takeover at a time; others wait and are told their position. A task
waiting for a human is not a failed task.

Mika reference: `Takeover.kt:59-352`.

## 11. Observation and evidence

Observations are the read currency:

```go
type Observation struct {
    Kind    string // read, screenshot, ocr, user_said, action_effect
    App     string
    Window  string
    Text    string
    MediaID string
    Step    int
    Trust   string
}
```

Use an evidence ledger to:

- deduplicate repeated text;
- redact secrets;
- cap total characters;
- generate sources for final answers;
- exclude typed secrets and takeover-filled values from evidence.

Screenshots should be normalized (Mika uses JPEG, long side ≤1280, quality 80)
before being sent to a model. Protected pages should never be captured.

Mika references: `Observation.kt`, `EvidenceLedger.kt`, `ModelImage.kt`,
`ScreenSession.kt:414-473`.

## 12. Tool metadata and groups

P2, after the action/runtime layers.

Extend the Go tool definition with optional metadata:

```go
type ToolMeta struct {
    Risk        string // read | write | external
    Batchable   bool
    Entry       bool
    Concurrency string // serial | parallel_safe
    OffScreen   bool
}
```

Use it to drive:

- batch validation;
- risk/confirmation category;
- tool grouping and prompt size;
- deterministic tool ordering.

Mika references: `AgentTool.kt:88-176`, `ToolGroups.kt:24-33`,
`ToolDispatcher.kt:115-122`.

## 13. Configuration sketch

```yaml
computer:
  runtime:
    maxRuns: 4
    maxDesktopSeats: 2
    perAppOwnership: true
    batchMaxSteps: 20
    effectVerification: true

  memory:
    screenMapDir: "{Root}/computer/screens"
    routesDir: "{Root}/computer/routes"
    routeMax: 200
    screenMapTTL: 720h
    appVersionInvalidation: true
    routeReplay: host   # host | tool
```

Target-level action rules stay in the separate intervention/action-policy design;
do not put them in the runtime block.

## 14. Rollout

### P0 — action effects

- Add `ActionResult.Effect` and classification.
- Add guards and pacing hooks.
- Route every mutating tool through the action executor.
- Add `computer_do_steps` with durable targets and post-action expectations.
- Keep existing tools and behavior as `foreground` mode.

### P1 — memory

- Add `ScreenMap` and `computer_screens` discovery.
- Add route success/miss counters, slots, and version/age checks.
- Add `LearnGate` and promote routes only after success.
- Add expected-vs-seen divergence output.

### P2 — scheduling

- Add per-app ownership and desktop seats.
- Add a per-session queue and queued cancellation.
- Add waiting states and takeover.

### P3 — executors

- Add the web executor over CDP (dedicated browser, DOM reads, click/type,
  screenshots, downloads) and its `browser_*` tools.
- Treat native isolation as a deployment concern (VM / Windows Sandbox / separate
  session); do not add a controller surface for it.
- Do not add same-desktop `background`/`auto` input; it is unsupported.

### P4 — evidence and tools

- Add evidence ledger and screenshot normalization.
- Add optional tool metadata/groups.
- Add learned app knowledge/skills only if the host needs them.

## 15. Testing

- Effect classification: done, small change, no effect, app changed.
- Guards: no-effect ladder, reread loop, repeated failure, budget.
- Risk confirmation: one-shot binding, expiry, mismatch rejection.
- Batch: stop on mismatch, app switch, missing target, risk confirmation, user message.
- Route: record only success, replay precondition failure, divergence, disable
  after repeated misses, app-version skip.
- Scheduler: same-app serialization, different-app concurrency, queued cancel,
  seat wait, takeover queue.
- Surface: the `foreground` path activates the target and uses real input; there
  is no other controller surface.
- Web executor: navigate, DOM read, click/type, screenshot on a dedicated browser
  without OS focus; downloads reach the shared file space.
- Regression: existing `pkg/computer` tests and `COMPUTER_E2E` fixtures.

## 16. Not portable from Mika

Do not port:

- Android `createVirtualDisplay` flags and hidden ActivityTaskManager APIs;
- `AccessibilityService`, `GestureDescription.setDisplayId`, shell helper and
  Binder handoff;
- ADB wireless-debugging pairing;
- Android foreground-service, keyguard, audio-appops, and notification
  lifecycle;
- Mika's exact three-anchor screen IDs and unversioned screen maps.

Use native desktop equivalents: run the whole agent in a Hyper-V VM, Windows
Sandbox, or a separate logon session for native isolation (Linux: Xvfb / nested
compositor); UIA, AX, AT-SPI with real input on the foreground surface; a
dedicated CDP browser for web tasks; a long-lived desktop daemon. Do not attempt
same-desktop background input.

## 17. Open questions

- Whether `computer_do_steps` should be one MCP tool or a host-side scheduler
  API used by multiple tools.
- Whether screen maps should be learned from every successful run or only from
  UI-origin runs (Mika restricts to UI-origin).
- Whether route promotion should be automatic after one success or require two
  successful replays.
- How much task queueing belongs in `pkg/computer` versus `cmd/computer-mcp`.

## References

Mika paths are relative to the upstream repository at
`https://github.com/wangzan101/Mika` (commit `d998e0f`).

- Mika architecture: `docs/dev/architecture.md`
- Mika action gateway: `core/src/main/kotlin/com/wangzan101/mika/core/action/ActionExecutor.kt`
- Mika batch runner: `core/src/main/kotlin/com/wangzan101/mika/core/agent/BatchRunner.kt`
- Mika screen map: `core/src/main/kotlin/com/wangzan101/mika/core/screen/map`
- Mika route replay: `core/src/main/kotlin/com/wangzan101/mika/core/learn/replay`
- Mika task runtime: `app/src/main/java/com/wangzan101/mika/task`
- Mika takeover: `app/src/main/java/com/wangzan101/mika/takeover/Takeover.kt`
- Go computer tools: `pkg/computer/tools.go`
- Go controller: `pkg/computer/controller.go`
- Go graph/routes: `pkg/computer/graph.go`
- Go profiles: `pkg/computer/profile.go`
- Computer policy: `docs/DESIGN-COMPUTER-POLICY.md` (risk confirmation,
  `needs_user`)
- Operator app discovery: `cmd/computerctl` (not model-exposed)
- Go question tool: `pkg/core/tool/question.go`, `pkg/agent/question.go`
- Go computer MCP: `cmd/computer-mcp`
