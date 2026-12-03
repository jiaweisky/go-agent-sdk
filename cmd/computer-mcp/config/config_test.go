package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestDefaultConfig(t *testing.T) {
	cfg := Default()

	if cfg.Server.Listen != defaultListen {
		t.Fatalf("listen = %q", cfg.Server.Listen)
	}
	if cfg.Server.MaxSessions != defaultMaxSessions {
		t.Fatalf("maxSessions = %d", cfg.Server.MaxSessions)
	}
	if cfg.Server.SessionTTL.Value() != defaultSessionTTL {
		t.Fatalf("sessionTTL = %s", cfg.Server.SessionTTL.Value())
	}
	if cfg.Server.Auth.Mode != authModeBearer {
		t.Fatalf("auth mode = %q", cfg.Server.Auth.Mode)
	}
	if cfg.Computer.MaxNodes != defaultMaxNodes || cfg.Computer.MaxScan != defaultMaxScan {
		t.Fatalf("limits = %d/%d", cfg.Computer.MaxNodes, cfg.Computer.MaxScan)
	}
}

func TestLoadNestedConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "computer-mcp.yaml")
	data := []byte(`
server:
  listen: 127.0.0.1:9000
  maxSessions: 4
  sessionTTL: 1m
  tlsCert: cert.pem
  tlsKey: key.pem
  insecureHTTP: false
  auth:
    mode: none
computer:
  allow: [notepad, " "]
  allowAll: false
  maxNodes: 10
  maxScan: 20
  ocrHelper: OCR.EXE
  screenshotDir: shots
  profiles: [profiles]
  graph: routes.json
`)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Server.Listen != "127.0.0.1:9000" || cfg.Server.MaxSessions != 4 ||
		cfg.Server.SessionTTL.Value() != time.Minute {
		t.Fatalf("server = %+v", cfg.Server)
	}
	if cfg.Server.Auth.Mode != authModeNone {
		t.Fatalf("auth mode = %q", cfg.Server.Auth.Mode)
	}
	if len(cfg.Computer.Allow) != 1 || cfg.Computer.Allow[0] != "notepad" {
		t.Fatalf("allow = %#v", cfg.Computer.Allow)
	}
	if cfg.Computer.MaxNodes != 10 || cfg.Computer.MaxScan != 20 {
		t.Fatalf("computer = %+v", cfg.Computer)
	}
	if cfg.Computer.OCRHelper != "OCR.EXE" || cfg.Computer.Graph != "routes.json" {
		t.Fatalf("computer paths = %+v", cfg.Computer)
	}
}

func TestLoadPartialKeepsDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "computer-mcp.yaml")
	if err := os.WriteFile(path, []byte("server:\n  listen: 127.0.0.1:9001\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Listen != "127.0.0.1:9001" {
		t.Fatalf("listen = %q", cfg.Server.Listen)
	}
	if cfg.Server.MaxSessions != defaultMaxSessions || cfg.Server.SessionTTL.Value() != defaultSessionTTL {
		t.Fatalf("server defaults lost: %+v", cfg.Server)
	}
	if cfg.Server.Auth.Mode != authModeBearer {
		t.Fatalf("auth default lost: %+v", cfg.Server.Auth)
	}
	if cfg.Computer.MaxNodes != defaultMaxNodes || cfg.Computer.MaxScan != defaultMaxScan {
		t.Fatalf("computer defaults lost: %+v", cfg.Computer)
	}
}

func TestLoadEmptyFileUsesDefaults(t *testing.T) {
	tests := []struct {
		name string
		data string
	}{
		{"empty", ""},
		{"comment only", "# computer-mcp settings\n"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "computer-mcp.yaml")
			if err := os.WriteFile(path, []byte(test.data), 0o600); err != nil {
				t.Fatal(err)
			}

			cfg, err := Load(path)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if !reflect.DeepEqual(cfg, Default()) {
				t.Fatalf("cfg = %+v, want defaults", cfg)
			}
		})
	}
}

func TestLoadRejectsUnknownFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "computer-mcp.yaml")
	if err := os.WriteFile(path, []byte("server:\n  unknown: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(path); err == nil {
		t.Fatal("Load accepted an unknown field")
	}
}

func TestValidateAuthTLSAndLoopback(t *testing.T) {
	tests := []struct {
		name string
		edit func(*Config)
		ok   bool
	}{
		{"bearer token", func(c *Config) { c.Server.Auth.Token = "token" }, true},
		{"missing bearer token", func(c *Config) {}, false},
		{"no-auth with token", func(c *Config) {
			c.Server.Auth.Mode = authModeNone
			c.Server.Auth.Token = "token"
		}, false},
		{"tls pair", func(c *Config) {
			c.Server.Auth.Token = "token"
			c.Server.TLSCert = "cert"
			c.Server.TLSKey = "key"
		}, true},
		{"missing tls key", func(c *Config) {
			c.Server.Auth.Token = "token"
			c.Server.TLSCert = "cert"
		}, false},
		{"plaintext non-loopback", func(c *Config) {
			c.Server.Auth.Token = "token"
			c.Server.Listen = "0.0.0.0:9000"
		}, false},
		{"insecure non-loopback", func(c *Config) {
			c.Server.Auth.Token = "token"
			c.Server.Listen = "0.0.0.0:9000"
			c.Server.InsecureHTTP = true
		}, true},
		{"no-auth non-loopback", func(c *Config) {
			c.Server.Auth.Mode = authModeNone
			c.Server.Listen = "0.0.0.0:9000"
			c.Server.InsecureHTTP = true
		}, false},
	}

	for _, test := range tests {
		cfg := Default()
		test.edit(&cfg)

		if err := cfg.Validate(); (err == nil) != test.ok {
			t.Fatalf("%s: error = %v, want ok=%v", test.name, err, test.ok)
		}
	}
}

func TestValidateRejectsZeroExplicitLimits(t *testing.T) {
	cfg := Default()
	cfg.Server.Auth.Token = "token"
	cfg.Computer.MaxNodes = 0

	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate accepted zero maxNodes")
	}
}

func TestIsLoopback(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1:8765": true,
		"[::1]:8765":     true,
		"localhost:8765": true,
		":8765":          false,
		"0.0.0.0:8765":   false,
		"example.com:80": false,
	}

	for address, want := range cases {
		if got := IsLoopback(address); got != want {
			t.Fatalf("IsLoopback(%q) = %v, want %v", address, got, want)
		}
	}
}
