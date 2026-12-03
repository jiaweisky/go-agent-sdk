package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jiaweisky/go-agent-sdk/cmd/computer-mcp/config"
	"github.com/jiaweisky/go-agent-sdk/cmd/computer-mcp/server"
	"github.com/jiaweisky/go-agent-sdk/cmd/computer-mcp/session"
)

var version = "dev"

type stringList []string

func (s *stringList) String() string {
	return strings.Join(*s, ",")
}

func (s *stringList) Set(value string) error {
	*s = append(*s, value)
	return nil
}

func main() {
	var (
		configPath  string
		listen      string
		allow       stringList
		allowAll    bool
		noAuth      bool
		maxNodes    int
		maxScan     int
		maxSessions int
	)

	defaults := config.Default()

	flag.StringVar(&configPath, "config", "", "path to the YAML configuration file")
	flag.StringVar(&listen, "listen", defaults.Server.Listen, "listen address for MCP Streamable HTTP")
	flag.Var(&allow, "allow", "allowed app name (repeatable)")
	flag.BoolVar(&allowAll, "allow-all", false, "allow all apps (default: false)")
	flag.BoolVar(&noAuth, "no-auth", false, "disable bearer authentication (default: false)")
	flag.IntVar(&maxNodes, "max-nodes", defaults.Computer.MaxNodes, "max nodes in a compacted scene")
	flag.IntVar(&maxScan, "max-scan", defaults.Computer.MaxScan, "max nodes scanned per snapshot")
	flag.IntVar(&maxSessions, "max-sessions", defaults.Server.MaxSessions, "maximum active opencode session controllers")
	flag.Parse()

	cfg, err := config.Load(configPath)
	if err != nil {
		log.Fatal(err)
	}

	set := map[string]bool{}
	flag.Visit(func(visited *flag.Flag) {
		set[visited.Name] = true
	})

	cfg = applyCLI(cfg, cliOptions{
		listen:      listen,
		allow:       allow,
		allowAll:    allowAll,
		noAuth:      noAuth,
		maxNodes:    maxNodes,
		maxScan:     maxScan,
		maxSessions: maxSessions,
		set:         set,
	})

	if cfg.Server.Auth.Mode == "bearer" &&
		cfg.Server.Auth.Token == "" && cfg.Server.Auth.TokenFile == "" {
		cfg.Server.Auth.Token = strings.TrimSpace(os.Getenv("COMPUTER_MCP_TOKEN"))
	}

	if err := cfg.Validate(); err != nil {
		log.Fatal(err)
	}

	if cfg.Server.Auth.Mode == "bearer" && cfg.Server.Auth.TokenFile != "" {
		data, err := os.ReadFile(cfg.Server.Auth.TokenFile)
		if err != nil {
			log.Fatalf("read token file: %v", err)
		}

		cfg.Server.Auth.Token = strings.TrimSpace(string(data))
		cfg.Server.Auth.TokenFile = ""
		if cfg.Server.Auth.Token == "" {
			log.Fatal("bearer token file is empty")
		}
	}

	manager, err := session.NewManager(cfg)
	if err != nil {
		log.Fatal(err)
	}
	defer manager.Close()

	app, err := server.New(manager, cfg.Server.Auth.Token, version, cfg.Server.SessionTTL.Value())
	if err != nil {
		log.Fatal(err)
	}
	httpServer := &http.Server{
		Addr:              cfg.Server.Listen,
		Handler:           app.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
	}()

	log.Printf("computer-mcp %s listening on %s", version, cfg.Server.Listen)
	if cfg.Server.Auth.Mode == "none" {
		log.Printf("warning: bearer authentication is disabled")
	}
	if !config.IsLoopback(cfg.Server.Listen) && cfg.Server.TLSCert == "" {
		log.Printf("warning: non-loopback HTTP is plaintext; terminate TLS in a trusted proxy")
	}
	if !cfg.Computer.AllowAll && len(cfg.Computer.Allow) == 0 {
		log.Printf("warning: no apps allowed; tool calls will fail until allow or allow-all is configured")
	}

	var serveErr error
	if cfg.Server.TLSCert != "" {
		serveErr = httpServer.ListenAndServeTLS(cfg.Server.TLSCert, cfg.Server.TLSKey)
	} else {
		serveErr = httpServer.ListenAndServe()
	}
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		log.Fatal(serveErr)
	}
}

type cliOptions struct {
	listen      string
	allow       []string
	allowAll    bool
	noAuth      bool
	maxNodes    int
	maxScan     int
	maxSessions int
	set         map[string]bool
}

func applyCLI(cfg config.Config, opts cliOptions) config.Config {
	if opts.set["listen"] {
		cfg.Server.Listen = opts.listen
	}
	if opts.set["max-sessions"] {
		cfg.Server.MaxSessions = opts.maxSessions
	}
	if opts.set["max-nodes"] {
		cfg.Computer.MaxNodes = opts.maxNodes
	}
	if opts.set["max-scan"] {
		cfg.Computer.MaxScan = opts.maxScan
	}

	if len(opts.allow) > 0 {
		cfg.Computer.Allow = cleanList(opts.allow)
		if !opts.set["allow-all"] {
			cfg.Computer.AllowAll = false
		}
	}
	if opts.set["allow-all"] {
		cfg.Computer.AllowAll = opts.allowAll
		if opts.allowAll {
			cfg.Computer.Allow = nil
		}
	}

	if opts.set["no-auth"] && opts.noAuth {
		cfg.Server.Auth.Mode = "none"
		cfg.Server.Auth.Token = ""
		cfg.Server.Auth.TokenFile = ""
	}

	return cfg
}

func cleanList(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			out = append(out, value)
		}
	}

	return out
}

func isLoopback(address string) bool {
	return config.IsLoopback(address)
}

func init() {
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: %s [flags]\n", os.Args[0])
		flag.PrintDefaults()
	}
}
