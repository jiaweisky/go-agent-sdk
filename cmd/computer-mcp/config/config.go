package config

import (
	"time"
)

// Config holds the computer MCP server settings.
type Config struct {
	Listen        string
	Token         string
	NoAuth        bool
	TLSCert       string
	TLSKey        string
	InsecureHTTP  bool
	Allow         []string
	AllowAll      bool
	OCRHelper     string
	ScreenshotDir string
	Profiles      []string
	Graph         string
	MaxNodes      int
	MaxScan       int
	MaxSessions   int
	SessionTTL    time.Duration
}

// PolicyEnabled reports whether tool calls are allowed by configuration.
func (c Config) PolicyEnabled() bool {
	return c.AllowAll || len(c.Allow) > 0
}
