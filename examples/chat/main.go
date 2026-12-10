// Command chat is an interactive chat example for go-agent-sdk.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jiaweisky/go-agent-sdk/examples/internal/util"
	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
	"github.com/jiaweisky/go-agent-sdk/pkg/computer"
	"github.com/jiaweisky/go-agent-sdk/pkg/core"
	"github.com/jiaweisky/go-agent-sdk/pkg/schema"
)

// agentName is the primary agent the chat session runs. util.Client registers it
// with a system prompt; the ask rule added below extends the same agent.
const agentName = "build"

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "chat: %v\n", err)
		os.Exit(1)
	}
}

// dataDir is the client's state root: the ".data" directory next to the example,
// matching util.Client's Root.
func dataDir() string {
	return filepath.Join(util.ExampleDir(), ".data")
}

func run() error {
	options := parseFlags()
	if options.continueRecent && options.sessionID != "" {
		return fmt.Errorf("-c and -s are mutually exclusive")
	}

	if options.dir != "" {
		if err := os.Chdir(options.dir); err != nil {
			return err
		}
	}
	// Load .env from the working directory, after -C so the file comes from the
	// intended directory.
	util.LoadDotEnv()

	ctx := context.Background()
	console, restore, err := newConsole()
	if err != nil {
		return err
	}
	defer restore()

	cleanOldTemp(agent.TempDir(dataDir()))

	statePath := filepath.Join(dataDir(), "state.json")
	state := loadState(statePath)
	model, err := resolveDefaultModel(state.Model)
	if err != nil {
		return err
	}

	notesURL, stopNotes, err := startNotesMCP()
	if err != nil {
		console.write(fmt.Sprintf("%snotes MCP unavailable: %v%s\n", yellow, err, reset))
	} else {
		defer stopNotes()
	}

	// A cross-implementation peer: a Google ADK (adk-go) agent served over A2A.
	// The SDK talks to it through the same wire protocol it exposes, proving
	// interoperability with a different A2A implementation.
	adkURL, stopAdk, err := startAdkA2A()
	if err != nil {
		console.write(fmt.Sprintf("%sadk A2A unavailable: %v%s\n", yellow, err, reset))
	} else {
		defer stopAdk()
	}

	// The remote agent is declared in a markdown agent file loaded from
	// ConfigDirs: its frontmatter carries an A2A backend, so no code registers
	// it. The file is generated because the ADK server binds an ephemeral port
	// each run; a hand-written file with a fixed endpoint works the same way.
	remoteAgentsDir := filepath.Join(dataDir(), "agents")
	if err := writeRemoteAgentConfig(remoteAgentsDir, adkURL); err != nil {
		console.write(fmt.Sprintf("%sremote agent config: %v%s\n", yellow, err, reset))
	} else if adkURL != "" {
		console.write(fmt.Sprintf("%sremote agent %q declared in %s%s\n", dim, echoAgentName,
			filepath.Join(remoteAgentsDir, "agent", echoAgentName+".md"), reset))
	}

	controller, err := setupComputer(options, console)
	if err != nil {
		return err
	}
	if controller != nil {
		defer controller.Close()
	}

	plugins := examplePlugins(console, options.yolo, controller)
	clientOpts := append(
		clientOptions(console, options.yolo, model, notesURL),
		util.WithPlugins(plugins),
		withConfigDir(remoteAgentsDir),
	)

	client, err := util.Client(util.ExampleDir(), clientOpts...)
	if err != nil {
		return err
	}
	defer client.Close()

	computerReminder := ""
	if controller != nil {
		computerReminder = computerTurnReminder
		if err := client.RegisterAgent(agentName, agent.AgentConfig{System: computerSystemPrompt}); err != nil {
			console.write(fmt.Sprintf("%scomputer prompt: %v%s\n", yellow, err, reset))
		}
	}

	// Reuse the persisted agent when it is still selectable.
	state.Agent = resolveDefaultAgent(client, state.Agent)

	writeBanner(console, options.yolo)

	session, err := resumeOrCreateSession(ctx, client, console, state, options, computerReminder)
	if err != nil {
		return err
	}
	defer session.Close()

	// Client.On sees every session, so subagent (task) sessions are rendered
	// nested under their task.
	renderer := newChat(console, client, session.ID(), model)
	renderer.session = session
	renderer.state = state
	renderer.statePath = statePath
	renderer.plugins = newPluginRegistry(plugins)
	renderer.dataRoot = dataDir()
	renderer.computer = controller
	renderer.computerErr = nil
	renderer.computerReminder = computerReminder
	renderer.computerReplay = options.computerReplay
	renderer.autoApprove = options.yolo
	renderer.sixelWidth = options.sixelWidth
	console.setPasteHandler(func() { renderer.pasteFromClipboard() })
	client.On(renderer.handle)

	defer func() {
		if renderer.session != nil {
			console.write(fmt.Sprintf("\n%sResume this session: chat -c (most recent) or chat -s %s%s\n",
				dim, renderer.session.ID(), reset))
		}
	}()

	return chatLoop(ctx, console, renderer)
}

// resumeOrCreateSession picks the startup session: -s resumes an id (or #n /
// prefix), -c resumes the most recent top-level session, otherwise it creates a
// new one.
func resumeOrCreateSession(ctx context.Context, client *agent.Client, console *console,
	state chatState, options cliOptions, computerReminder string) (*agent.Session, error) {
	config := &agent.SessionConfig{Agent: state.Agent, Hooks: newSessionHooks(console, computerReminder)}

	if options.sessionID != "" {
		session, err := client.ResumeSession(ctx, options.sessionID, config)
		if err != nil {
			if sessions, listErr := client.ListSessions(ctx); listErr == nil {
				roots := make([]agent.SessionInfo, 0, len(sessions))
				for _, info := range sessions {
					if info.ParentID == "" {
						roots = append(roots, info)
					}
				}

				if id, ok := resolveSession(roots, options.sessionID); ok {
					session, err = client.ResumeSession(ctx, id, config)
				}
			}
		}

		if err != nil {
			return nil, fmt.Errorf("resume session %s: %w", options.sessionID, err)
		}

		console.write(fmt.Sprintf("resumed session %s%s%s\n", cyan, session.ID(), reset))

		return session, nil
	}

	if options.continueRecent {
		sessions, err := client.ListSessions(ctx)
		if err != nil {
			return nil, err
		}

		latest := latestRootSession(sessions)
		if latest != nil {
			session, err := client.ResumeSession(ctx, latest.ID, config)
			if err != nil {
				return nil, fmt.Errorf("resume most recent session: %w", err)
			}

			title := latest.Title
			if title == "" {
				title = "(untitled)"
			}

			console.write(fmt.Sprintf("resumed session %s%s%s (%s)\n", cyan, session.ID(), reset, title))

			return session, nil
		}

		console.write("(no sessions to continue; starting a new one)\n")
	}

	session, err := client.CreateSession(ctx, config)
	if err != nil {
		return nil, err
	}

	return session, nil
}

// latestRootSession returns the newest top-level session. ListSessions is
// ordered newest first, so the first root is the most recent.
func latestRootSession(sessions []agent.SessionInfo) *agent.SessionInfo {
	for i := range sessions {
		if sessions[i].ParentID == "" {
			return &sessions[i]
		}
	}

	return nil
}

// cleanOldTemp removes entries older than an hour from the SDK temp directory,
// so leftover helper scripts are gone without deleting a concurrent instance's
// fresh scratch files.
func cleanOldTemp(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}

	cutoff := time.Now().Add(-time.Hour)
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}

		_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
	}
}

// cliOptions are the chat's command-line options.
type cliOptions struct {
	dir            string
	yolo           bool
	continueRecent bool
	sessionID      string

	computer              bool
	computerAllow         string
	computerAllowAll      bool
	computerVision        string
	computerGround        bool
	computerProfiles      string
	computerGraph         string
	computerScreens       string
	computerReplay        bool
	computerScreenshotDir string
	sixelWidth            int
}

// parseFlags reads the command line. -C runs as if started in the given
// directory (like git -C): the workspace and the project's .config follow it,
// while the example's own state and sample config stay next to the example (see
// util.ExampleDir). -c continues the most recent session; -s resumes one by id.
func parseFlags() cliOptions {
	var options cliOptions

	flag.StringVar(&options.dir, "C", "", "run as if started in this directory")
	flag.BoolVar(&options.yolo, "yolo", false, "skip all permission prompts (approve every tool call)")
	flag.BoolVar(&options.continueRecent, "c", false, "continue the most recent session")
	flag.StringVar(&options.sessionID, "s", "", "resume the session with this id (or #n / id prefix)")
	flag.BoolVar(&options.computer, "computer", false, "enable desktop-control computer_* tools")
	flag.StringVar(&options.computerAllow, "computer-allow", "", "comma-separated App allowlist for computer tools")
	flag.BoolVar(&options.computerAllowAll, "computer-allow-all", false, "allow computer tools to control every app")
	flag.StringVar(&options.computerVision, "computer-vision", "", "path to the visionocr helper")
	flag.BoolVar(&options.computerGround, "computer-ground", false, "use Moonshot/Kimi vision to locate targets OCR misses (needs MOONSHOT_API_KEY)")
	flag.StringVar(&options.computerProfiles, "computer-profiles", "", "comma-separated profile directories")
	flag.StringVar(&options.computerGraph, "computer-graph", "", "route graph path")
	flag.StringVar(&options.computerScreens, "computer-screens", "", "learned screen-map directory")
	flag.BoolVar(&options.computerReplay, "computer-replay", false, "try a learned route before the first model turn")
	flag.StringVar(&options.computerScreenshotDir, "computer-screenshot-dir", "", "screenshot directory")
	flag.IntVar(&options.sixelWidth, "sixel-width", defaultSixelImageWidth, "max sixel image width in pixels (clarity vs. fit)")
	flag.Parse()

	return options
}

// setupComputer builds the optional desktop controller. Computer tools are off
// by default; enabling them requires an explicit allowlist or --computer-allow-all.
// consoleHostApps are the terminal/console apps that automatic target following
// must not adopt, so closing a window does not hand control to the chat host.
func consoleHostApps() []string {
	apps := []string{"conhost", "cmd", "powershell", "pwsh"}
	if os.Getenv("WT_SESSION") != "" {
		apps = append(apps, "WindowsTerminal")
	}
	if program := strings.TrimSpace(os.Getenv("TERM_PROGRAM")); program != "" {
		apps = append(apps, program)
	}

	return apps
}

func setupComputer(options cliOptions, console *console) (*computer.Controller, error) {
	if !options.computer {
		return nil, nil
	}

	allow := splitCSV(options.computerAllow)
	if !options.computerAllowAll && len(allow) == 0 {
		return nil, fmt.Errorf("--computer requires --computer-allow <apps> or --computer-allow-all")
	}

	opts := computer.Options{ScreenshotDir: options.computerScreenshotDir}
	opts.IgnoreApps = consoleHostApps()
	if !options.computerAllowAll {
		opts.Allow = allow
	}

	graphPath := options.computerGraph
	if graphPath == "" {
		graphPath = filepath.Join(dataDir(), "computer-graph.json")
	}
	if err := os.MkdirAll(filepath.Dir(graphPath), 0o700); err != nil {
		console.write(fmt.Sprintf("%scomputer history directory unavailable: %v%s\n", yellow, err, reset))
	} else if graph, err := computer.OpenGraph(graphPath); err != nil {
		console.write(fmt.Sprintf("%scomputer history unavailable: %v%s\n", yellow, err, reset))
	} else {
		opts.Graph = graph
	}

	screensDir := options.computerScreens
	if screensDir == "" {
		screensDir = filepath.Join(dataDir(), "computer-screens")
	}
	opts.ScreenMapDir = screensDir

	profileDirs := splitCSV(options.computerProfiles)
	if len(profileDirs) == 0 {
		profileDirs = []string{
			filepath.Join(".config", "computer"),
			filepath.Join(util.ExampleDir(), ".config", "computer"),
		}
	}
	profiles, err := computer.LoadProfiles(profileDirs...)
	if err != nil {
		console.write(fmt.Sprintf("%scomputer profiles unavailable: %v%s\n", yellow, err, reset))
	} else {
		opts.Profiles = profiles
	}

	visionPath := options.computerVision
	if visionPath == "" {
		base := filepath.Join(util.ExampleDir(), "..", "..", "bin", "visionocr")
		candidates := []string{base}
		if runtime.GOOS == "windows" {
			candidates = append([]string{base + ".exe"}, candidates...)
		}
		for _, candidate := range candidates {
			if resolved, err := exec.LookPath(candidate); err == nil {
				visionPath = resolved
				break
			}
		}
	}
	if visionPath != "" {
		resolved, err := exec.LookPath(visionPath)
		if err != nil {
			return nil, fmt.Errorf("computer vision %s: %w", visionPath, err)
		}

		provider, err := computer.NewOCRProvider(resolved)
		if err != nil {
			return nil, fmt.Errorf("computer vision: %w", err)
		}
		opts.Vision = provider
		opts.Localizer = provider
	}

	if options.computerGround {
		key := strings.TrimSpace(os.Getenv("MOONSHOT_API_KEY"))
		if key == "" {
			return nil, fmt.Errorf("--computer-ground requires MOONSHOT_API_KEY")
		}

		grounder, err := computer.Kimi(key)
		if err != nil {
			return nil, fmt.Errorf("computer ground: %w", err)
		}
		opts.Grounder = grounder
		opts.Reader = grounder
	}

	controller, err := computer.New(opts)
	if err != nil {
		if computer.Unavailable(err) {
			console.write(fmt.Sprintf("%scomputer tools not registered: %v%s\n", yellow, err, reset))
			return nil, nil
		}
		return nil, err
	}

	return controller, nil
}

func splitCSV(value string) []string {
	var out []string
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// writeBanner prints the startup banner.
func writeBanner(console *console, yolo bool) {
	if wd, err := os.Getwd(); err == nil {
		console.write(dim + "(directory: " + wd + ")" + reset + "\n")
	}
	if yolo {
		console.write(yellow + "warning: --yolo skips all permission prompts" + reset + "\n")
	}
	console.write("Chat with go-agent-sdk (Ctrl+D or /exit to exit; Esc interrupts; type during a turn to steer it)\n")
	console.write(dim + "Ctrl+C is terminal copy; Ctrl+V pastes text or a clipboard image (Alt+V fallback)." + reset + "\n")
	console.write(
		dim + "SessionHooks: lifecycle logged as [hook]; \"?<text>\" asks for a concise answer; rm -rf is denied" + reset + "\n", //nolint:lll // UI banner
	)
	console.write(
		dim + "Commands: /help  /new  /sessions [<#n|id>]  /delete <#n|id>  /model [<id>]  /agent [<id>]  /skills  /agents  /mcps  /mcp  /task [<#n>]  /compact  /tool  /computer  /tool-output  /attach  /paste  /todos  /diff  /undo  /redo  /async  /plugin  /reference  /persona  /prompt  /history  /exit" + reset + "\n\n", //nolint:lll // UI banner
	)
}

// chatLoop prompts until stdin closes or the user interrupts a turn. The active
// session lives on the renderer, so /new, /sessions and /persona can replace it.
func chatLoop(ctx context.Context, console *console, renderer *chat) error {
	for {
		input, err := console.prompt("You: ")
		if input == "" {
			if err != nil {
				return nil
			}
			continue
		}
		console.write("\n")
		if handleCommand(renderer, input) {
			if renderer.quit {
				return nil
			}
			continue
		}
		if runTurn(ctx, console, renderer, input) {
			return nil
		}
	}
}

// runTurn sends one prompt and watches for an interrupt while it runs. Esc
// (pressed twice) aborts the turn and keeps the chat alive. Ctrl+C is left to
// the terminal for copy. Ctrl+D exits at the prompt. It returns whether the
// chat should exit.
func runTurn(ctx context.Context, console *console, renderer *chat, input string) bool {
	renderer.beginTurn()
	renderer.captureTurnStart()
	console.setFocusWindow(captureFocusWindow())
	files := renderer.takeAttachments()
	if renderer.computer != nil && renderer.computerReplay {
		input = renderer.autoReplay(ctx, input)
	}
	turnDone := make(chan struct{})
	go func() {
		defer close(turnDone)
		sendTurn(ctx, console, renderer.session, input, files)
	}()
	// While the turn runs, the bottom status line animates a spinner and prompts
	// for the second Esc after the first.
	// Typing during the turn steers it (Enter sends); Esc interrupts.
	action := console.watchInterrupt(
		turnDone,
		renderer.session.Abort,
		renderer.submitDuringTurn,
		renderer.updateStatus,
		renderer.setInterruptArmed,
	)
	<-turnDone
	renderer.captureTurnEnd()
	if action == interruptNone {
		console.setStatus("")
	} else {
		renderer.clearStatus()
	}

	if renderer.computerUsed && !renderer.keepAppFocused() {
		console.restoreFocus()
	}
	console.clearFocusWindow()

	console.write("\n")
	return false
}

// handleCommand runs a slash command from the prompt, and reports whether the
// input was one: the caller must not send it to the model. The input is trimmed
// here so that "/skills " (or a leading space) is still a command.
func handleCommand(c *chat, input string) bool {
	if c.handleInteractionCommand(strings.TrimSpace(input)) {
		c.console.write("\n")
		return true
	}
	switch command := strings.TrimSpace(input); {
	case command == "/new" || command == "/clear":
		c.newCommand()
	case command == "/sessions" || strings.HasPrefix(command, "/sessions ") ||
		command == "/resume" || strings.HasPrefix(command, "/resume ") ||
		command == "/continue" || strings.HasPrefix(command, "/continue "):
		c.sessionsCommand(command)
	case command == "/delete" || strings.HasPrefix(command, "/delete "):
		c.deleteCommand(command)
	case command == "/model" || strings.HasPrefix(command, "/model "):
		c.modelCommand(command)
	case command == "/agent" || strings.HasPrefix(command, "/agent "):
		c.agentCommand(command)
	case command == "/rename" || strings.HasPrefix(command, "/rename "):
		c.renameCommand(command)
	case command == "/fork" || strings.HasPrefix(command, "/fork "):
		c.forkCommand(command)
	case command == "/skills":
		c.skillsCommand()
	case command == "/agents":
		c.agentsCommand()
	case command == "/mcps":
		c.mcpsCommand()
	case command == "/mcp" || strings.HasPrefix(command, "/mcp "):
		c.mcpCommand(command)
	case command == "/task" || strings.HasPrefix(command, "/task "):
		c.taskCommand(command)
	case command == "/compact":
		compactCommand(c)
	case command == "/tool" || strings.HasPrefix(command, "/tool "):
		c.toolsCommand(command)
	case command == "/computer" || strings.HasPrefix(command, "/computer "):
		c.computerCommand(command)
	case command == "/replay" || strings.HasPrefix(command, "/replay "):
		c.replayCommand(strings.TrimSpace(strings.TrimPrefix(command, "/replay")))
	case command == "/plugin" || strings.HasPrefix(command, "/plugin "):
		c.pluginCommand(command)
	case command == "/tool-output" || strings.HasPrefix(command, "/tool-output "):
		c.toolOutputCommand(command)
	case command == "/attach" || strings.HasPrefix(command, "/attach "):
		c.attachCommand(command)
	case command == "/paste":
		c.pasteCommand()
	case command == "/todos":
		c.todosCommand()
	case command == "/diff":
		c.diffCommand()
	case command == "/undo":
		c.undoCommand()
	case command == "/redo":
		c.redoCommand()
	case command == "/reference" || strings.HasPrefix(command, "/reference "):
		c.referenceCommand(command)
	case command == "/persona" || strings.HasPrefix(command, "/persona "):
		c.personaCommand(command)
	case command == "/prompt" || strings.HasPrefix(command, "/prompt "):
		c.promptCommand(command)
	case command == "/history":
		c.historyCommand()
	case command == "/exit" || command == "/quit":
		c.exitCommand()
	case command == "/help" || strings.HasPrefix(command, "/help "):
		c.helpCommand()
	case strings.HasPrefix(command, "/"):
		// A slash-prefixed input is a command attempt, not a prompt: report it
		// instead of sending it to the model.
		c.console.write("unknown command: " + commandName(command) + "\n")
	default:
		return false
	}
	c.console.write("\n")
	return true
}

// exitCommand asks chatLoop to leave the REPL; run's deferred cleanup then
// closes the client and restores the terminal.
func (c *chat) exitCommand() {
	c.quit = true
}

// commandName returns the command token of a slash command, dropping any
// arguments, so "unknown command: /help" names the command rather than the
// whole line.
func commandName(command string) string {
	if fields := strings.Fields(command); len(fields) > 0 {
		return fields[0]
	}
	return command
}

// sendTurn drives one turn; rendering happens in the client event handler.
func sendTurn(
	ctx context.Context,
	console *console,
	session *agent.Session,
	prompt string,
	files []schema.PromptFileAttachment,
) {
	for _, err := range session.Send(ctx, agent.MessageOptions{Prompt: prompt, Files: files}) {
		if err != nil {
			console.write(fmt.Sprintf("%s%s%s\n", yellow, formatChatError(err), reset))
			break
		}
	}
}

// steer feeds text into the running turn as steering input instead of starting a
// new turn. The turn watcher calls it when the user types during a turn and
// presses Enter; the active turn picks the text up at its next step boundary.
func (c *chat) steer(text string) {
	if c.session == nil {
		return
	}
	if err := c.session.Steer(text); err != nil {
		c.console.write(fmt.Sprintf("%s%v%s\n", yellow, err, reset))
		return
	}
	c.console.write(fmt.Sprintf("%s[steer] %s%s\n", dim, text, reset))
}

// clientOptions builds the chat's client options. With yolo the interactive
// permission handler is omitted, so util.Client falls back to agent.ApproveAll
// and every "ask" is approved without a prompt. Questions stay interactive.
// Model limits come from the example's model catalog, which is what lets
// automatic compaction run.
func clientOptions(console *console, yolo bool, model, notesURL string) []util.Option {
	// A local reference to the SDK docs, advertised in the model's system
	// context so it can read them when relevant.
	docsDir := filepath.Join(filepath.Dir(filepath.Dir(util.ExampleDir())), "docs")
	docsDescription := "go-agent-sdk design and porting documentation"
	titleEnabled := true
	options := []util.Option{
		models.Option(),
		util.WithModel(model),
		util.WithQuestion(interactiveQuestion(console)),
		util.WithMCP(append(weatherMCP(), notesMCP(notesURL)...)...),
		// Generate a session title from the first user message, so /sessions
		// lists something more useful than the placeholder.
		util.WithTitle(agent.TitleConfig{Auto: &titleEnabled}),
		// Keep only a small tail of history verbatim so /compact has something
		// to summarize in a short session.
		util.WithCompaction(agent.CompactionConfig{PreserveRecentTokens: 2000}),
		util.WithReference("docs", core.ReferenceLocalSource{
			Type: "local", Path: schema.AbsolutePath(docsDir), Description: &docsDescription,
		}),
		// Allow a subagent to start another subagent, so nesting is visible in
		// the /task list.
		util.WithSubagentDepth(2),
	}
	if !yolo {
		options = append(options, util.WithPermission(interactivePermission(console)))
	}
	return options
}

// interactiveQuestion prompts for each "question" the model asks.
func interactiveQuestion(console *console) agent.QuestionHandlerFunc {
	return func(request agent.QuestionRequest) ([]schema.QuestionAnswer, error) {
		console.restoreFocus()
		answers := make([]schema.QuestionAnswer, 0, len(request.Questions))
		for _, question := range request.Questions {
			var message strings.Builder
			fmt.Fprintf(&message, "\n%s[question] %s%s\n", yellow, question.Question, reset)
			for i, option := range question.Options {
				fmt.Fprintf(&message, "  %d) %s - %s\n", i+1, option.Label, option.Description)
			}
			console.write(message.String())
			answer, err := console.prompt(questionPrompt(question))
			if err != nil {
				// EOF (e.g. Ctrl+D) or a closed stdin: the remaining answers are
				// skipped rather than prompted into a dead terminal, and every
				// question keeps its slot so the answers stay aligned.
				answers = append(answers, schema.QuestionAnswer{})
				continue
			}
			answers = append(answers, parseAnswer(answer, question.Options))
		}
		return answers, nil
	}
}

func questionPrompt(question schema.QuestionInfo) string {
	if question.Multiple != nil && *question.Multiple {
		return "Answer (numbers separated by comma, empty to skip): "
	}
	return "Answer (number or text, empty to skip): "
}

// parseAnswer maps a prompt answer to the labels the model expects: numbers
// select options (several, comma separated, when the question allows it), and
// anything else is free text.
func parseAnswer(input string, options []schema.QuestionOption) []string {
	if input == "" {
		return []string{}
	}
	selected := []string{}
	for _, part := range strings.Split(input, ",") {
		index, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || index < 1 || index > len(options) {
			// Not a selection list: treat the whole answer as text.
			return []string{input}
		}
		selected = append(selected, options[index-1].Label)
	}
	return selected
}

// expandPath expands $VAR references and a leading ~ in a configured path, so
// a .env can write $HOME/... or ~/... (the dotenv loader stores the value
// verbatim; the shell is not involved).
//
// One case is special: a leading "$VAR/" or "${VAR}/" whose variable is set is
// joined natively with the remainder, so the result does not mix the expanded
// value's separators with the literal rest. Everything else — unset variables,
// variables that do not start the path, variable names with trailing text —
// keeps os.ExpandEnv's textual semantics. "~" resolves from $HOME first, then
// the platform home directory (USERPROFILE on Windows), and stays verbatim
// when no home directory is known.
func expandPath(path string) string {
	if path == "" {
		return ""
	}
	if dir, rest, ok := expandLeadingDir(path); ok {
		return filepath.Join(dir, rest)
	}
	path = os.ExpandEnv(path)
	if path == "~" || strings.HasPrefix(path, "~/") {
		home := os.Getenv("HOME")
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		if home != "" {
			return filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(path, "~"), "/"))
		}
	}
	return path
}

// expandLeadingDir reports whether path starts with "$VAR" or "${VAR}" whose
// variable is set and is followed by a path separator, returning the variable's
// value and the separator-rooted remainder.
func expandLeadingDir(path string) (dir, rest string, ok bool) {
	if braced, has := strings.CutPrefix(path, "${"); has {
		end := strings.Index(braced, "}")
		if end < 0 {
			return "", "", false
		}
		dir, rest = os.Getenv(braced[:end]), braced[end+1:]
	} else if tail, has := strings.CutPrefix(path, "$"); has {
		end := strings.IndexFunc(tail, func(r rune) bool {
			return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
		})
		if end < 0 {
			return "", "", false
		}
		dir, rest = os.Getenv(tail[:end]), tail[end:]
	} else {
		return "", "", false
	}
	if dir == "" || (rest[0] != '/' && rest[0] != '\\') {
		return "", "", false
	}
	return dir, rest, true
}
