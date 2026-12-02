package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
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
		cfg       config.Config
		allow     stringList
		profiles  stringList
		tokenFile string
	)

	flag.StringVar(&cfg.Listen, "listen", "127.0.0.1:8765", "listen address for MCP Streamable HTTP")
	flag.StringVar(&cfg.Token, "token", os.Getenv("COMPUTER_MCP_TOKEN"), "bearer token (or COMPUTER_MCP_TOKEN)")
	flag.StringVar(&tokenFile, "token-file", "", "read bearer token from file")
	flag.BoolVar(&cfg.NoAuth, "no-auth", false, "disable bearer authentication")
	flag.StringVar(&cfg.TLSCert, "tls-cert", "", "TLS certificate for HTTPS")
	flag.StringVar(&cfg.TLSKey, "tls-key", "", "TLS private key for HTTPS")
	flag.BoolVar(&cfg.InsecureHTTP, "insecure-http", false, "allow non-loopback plaintext HTTP behind a trusted proxy")
	flag.Var(&allow, "allow", "allowed app name (repeatable)")
	flag.BoolVar(&cfg.AllowAll, "allow-all", false, "allow all apps")
	flag.StringVar(&cfg.OCRHelper, "ocr-helper", "", "path to visionocr/visionocrwin")
	flag.StringVar(&cfg.ScreenshotDir, "screenshot-dir", "", "screenshot directory")
	flag.Var(&profiles, "profiles", "profile directory (repeatable)")
	flag.StringVar(&cfg.Graph, "graph", "", "route graph JSON path")
	flag.IntVar(&cfg.MaxNodes, "max-nodes", 200, "max nodes in a compacted scene")
	flag.IntVar(&cfg.MaxScan, "max-scan", 800, "max nodes scanned per snapshot")
	flag.IntVar(&cfg.MaxSessions, "max-sessions", 64, "maximum active opencode session controllers")
	flag.DurationVar(&cfg.SessionTTL, "session-ttl", 30*time.Minute, "idle session TTL")
	flag.Parse()

	if cfg.Token == "" && tokenFile != "" {
		data, err := os.ReadFile(tokenFile)
		if err != nil {
			log.Fatalf("read token file: %v", err)
		}
		cfg.Token = strings.TrimSpace(string(data))
	}

	if cfg.NoAuth && cfg.Token != "" {
		log.Fatal("use either --no-auth or a token, not both")
	}

	if cfg.Token == "" && !cfg.NoAuth {
		log.Fatal("bearer token required; pass --token, --token-file, or --no-auth")
	}
	if cfg.Token == "" && !isLoopback(cfg.Listen) {
		log.Fatal("non-loopback listen requires a bearer token")
	}
	if (cfg.TLSCert == "") != (cfg.TLSKey == "") {
		log.Fatal("--tls-cert and --tls-key must be set together")
	}
	if !isLoopback(cfg.Listen) && cfg.TLSCert == "" && !cfg.InsecureHTTP {
		log.Fatal("non-loopback listen requires TLS; pass --tls-cert/--tls-key or --insecure-http behind a trusted proxy")
	}

	if cfg.AllowAll {
		cfg.Allow = nil
	} else {
		cfg.Allow = cleanList(allow)
	}
	cfg.Profiles = cleanList(profiles)

	manager, err := session.NewManager(cfg)
	if err != nil {
		log.Fatal(err)
	}
	defer manager.Close()

	app, err := server.New(manager, cfg.Token, version, cfg.SessionTTL)
	if err != nil {
		log.Fatal(err)
	}
	httpServer := &http.Server{
		Addr:              cfg.Listen,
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

	log.Printf("computer-mcp %s listening on %s", version, cfg.Listen)
	if cfg.Token == "" {
		log.Printf("warning: bearer authentication is disabled")
	}
	if !isLoopback(cfg.Listen) && cfg.TLSCert == "" {
		log.Printf("warning: non-loopback HTTP is plaintext; terminate TLS in a trusted proxy")
	}
	if !cfg.AllowAll && len(cfg.Allow) == 0 {
		log.Printf("warning: no apps allowed; tool calls will fail until --allow or --allow-all is set")
	}

	var serveErr error
	if cfg.TLSCert != "" {
		serveErr = httpServer.ListenAndServeTLS(cfg.TLSCert, cfg.TLSKey)
	} else {
		serveErr = httpServer.ListenAndServe()
	}
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		log.Fatal(serveErr)
	}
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
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}

	if host == "" {
		return false
	}

	if strings.EqualFold(host, "localhost") {
		return true
	}

	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func init() {
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: %s [flags]\n", os.Args[0])
		flag.PrintDefaults()
	}
}
