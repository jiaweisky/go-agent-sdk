package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	defaultListen      = "127.0.0.1:8765"
	defaultMaxSessions = 64
	defaultSessionTTL  = 30 * time.Minute
	defaultMaxNodes    = 200
	defaultMaxScan     = 800
	authModeBearer     = "bearer"
	authModeNone       = "none"
)

// Config is the computer MCP server configuration.
type Config struct {
	Server   ServerConfig   `yaml:"server"`
	Computer ComputerConfig `yaml:"computer"`
}

// ServerConfig configures the MCP transport, authentication, and session lifecycle.
type ServerConfig struct {
	Listen       string     `yaml:"listen"`
	MaxSessions  int        `yaml:"maxSessions"`
	SessionTTL   Duration   `yaml:"sessionTTL"`
	TLSCert      string     `yaml:"tlsCert"`
	TLSKey       string     `yaml:"tlsKey"`
	InsecureHTTP bool       `yaml:"insecureHTTP"`
	Auth         AuthConfig `yaml:"auth"`
}

// AuthConfig selects the authentication mode and credentials.
type AuthConfig struct {
	Mode      string `yaml:"mode"`
	Token     string `yaml:"token"`
	TokenFile string `yaml:"tokenFile"`
}

// ComputerConfig configures the computer controller and its policy.
type ComputerConfig struct {
	Allow         []string `yaml:"allow"`
	AllowAll      bool     `yaml:"allowAll"`
	MaxNodes      int      `yaml:"maxNodes"`
	MaxScan       int      `yaml:"maxScan"`
	OCRHelper     string   `yaml:"ocrHelper"`
	ScreenshotDir string   `yaml:"screenshotDir"`
	ScreenMapDir  string   `yaml:"screenMapDir"`
	Profiles      []string `yaml:"profiles"`
	Graph         string   `yaml:"graph"`
}

// Duration is a YAML duration such as "30m".
type Duration time.Duration

func (d *Duration) UnmarshalYAML(node *yaml.Node) error {
	var value string
	if err := node.Decode(&value); err != nil {
		return err
	}

	parsed, err := time.ParseDuration(value)
	if err != nil {
		return fmt.Errorf("duration %q: %w", value, err)
	}

	*d = Duration(parsed)

	return nil
}

// Value returns the duration.
func (d Duration) Value() time.Duration {
	return time.Duration(d)
}

// Default returns the built-in configuration.
func Default() Config {
	return Config{
		Server: ServerConfig{
			Listen:      defaultListen,
			MaxSessions: defaultMaxSessions,
			SessionTTL:  Duration(defaultSessionTTL),
			Auth: AuthConfig{
				Mode: authModeBearer,
			},
		},
		Computer: ComputerConfig{
			MaxNodes: defaultMaxNodes,
			MaxScan:  defaultMaxScan,
		},
	}
}

// Load reads path as YAML over the built-in defaults.
func Load(path string) (Config, error) {
	cfg := Default()
	if path == "" {
		return cfg, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return cfg, nil
		}
		return Config{}, fmt.Errorf("parse config: %w", err)
	}

	cfg.normalize()

	return cfg, nil
}

// Validate checks the effective configuration.
func (c Config) Validate() error {
	if err := validateListen(c.Server.Listen); err != nil {
		return err
	}

	if c.Server.MaxSessions <= 0 {
		return fmt.Errorf("server.maxSessions must be positive")
	}
	if c.Server.SessionTTL.Value() <= 0 {
		return fmt.Errorf("server.sessionTTL must be positive")
	}

	switch c.Server.Auth.Mode {
	case authModeNone:
		if c.Server.Auth.Token != "" || c.Server.Auth.TokenFile != "" {
			return fmt.Errorf("server.auth.token and server.auth.tokenFile require mode bearer")
		}
		if !IsLoopback(c.Server.Listen) {
			return fmt.Errorf("server.auth.mode none requires a loopback server.listen")
		}
	case authModeBearer:
		if (c.Server.Auth.Token == "") == (c.Server.Auth.TokenFile == "") {
			return fmt.Errorf("server.auth requires exactly one of token or tokenFile")
		}
	default:
		return fmt.Errorf("server.auth.mode must be %q or %q", authModeBearer, authModeNone)
	}

	if (c.Server.TLSCert == "") != (c.Server.TLSKey == "") {
		return fmt.Errorf("server.tlsCert and server.tlsKey must be set together")
	}
	if c.Server.TLSCert != "" && c.Server.InsecureHTTP {
		return fmt.Errorf("server.insecureHTTP cannot be combined with TLS")
	}
	if !IsLoopback(c.Server.Listen) && c.Server.TLSCert == "" && !c.Server.InsecureHTTP {
		return fmt.Errorf("non-loopback listen requires TLS or server.insecureHTTP")
	}

	if c.Computer.MaxNodes <= 0 {
		return fmt.Errorf("computer.maxNodes must be positive")
	}
	if c.Computer.MaxScan <= 0 {
		return fmt.Errorf("computer.maxScan must be positive")
	}

	return nil
}

// PolicyEnabled reports whether the computer allowlist restricts apps.
func (c ComputerConfig) PolicyEnabled() bool {
	return c.AllowAll || len(c.Allow) > 0
}

// IsLoopback reports whether address binds only to loopback.
func IsLoopback(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil || host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}

	ip := net.ParseIP(strings.Trim(host, "[]"))

	return ip != nil && ip.IsLoopback()
}

func (c *Config) normalize() {
	c.Server.Listen = strings.TrimSpace(c.Server.Listen)
	c.Server.Auth.Mode = strings.ToLower(strings.TrimSpace(c.Server.Auth.Mode))
	c.Server.TLSCert = strings.TrimSpace(c.Server.TLSCert)
	c.Server.TLSKey = strings.TrimSpace(c.Server.TLSKey)
	c.Server.Auth.TokenFile = strings.TrimSpace(c.Server.Auth.TokenFile)

	c.Computer.Allow = cleanList(c.Computer.Allow)
	c.Computer.Profiles = cleanList(c.Computer.Profiles)
	c.Computer.ScreenMapDir = strings.TrimSpace(c.Computer.ScreenMapDir)
	if c.Computer.AllowAll {
		c.Computer.Allow = nil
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

func validateListen(address string) error {
	if strings.TrimSpace(address) == "" {
		return fmt.Errorf("server.listen is required")
	}

	if _, _, err := net.SplitHostPort(address); err != nil {
		return fmt.Errorf("server.listen %q: %w", address, err)
	}

	return nil
}
