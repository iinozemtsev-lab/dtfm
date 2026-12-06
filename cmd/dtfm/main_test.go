// Copyright 2026 Ivan Inozemtsev
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iinozemtsev-lab/dtfm/pkg/e2ee"
	"github.com/iinozemtsev-lab/dtfm/pkg/protocol"
)

func parseTestFlags(t *testing.T, args []string) (*flag.FlagSet, *string, *bool, *string, *string, *string) {
	t.Helper()
	fs := flag.NewFlagSet("dtfm", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	sockPath := fs.String("socket", protocol.DefaultSocketPath(), "")
	relayMode := fs.Bool("relay", false, "")
	relayURL := fs.String("relay-url", e2ee.DefaultRelayWsURL, "")
	hubURL := fs.String("hub-url", e2ee.DefaultHubURL, "")
	sessionID := fs.String("session", "", "")
	if err := fs.Parse(args); err != nil {
		t.Fatalf("flag parse failed for %v: %v", args, err)
	}
	return fs, sockPath, relayMode, relayURL, hubURL, sessionID
}

func TestResolveServerConfigDefaults(t *testing.T) {
	t.Setenv("DTFM_RELAY", "")
	t.Setenv("DTFM_RELAY_URL", "")
	t.Setenv("DTFM_HUB_URL", "")

	fs, sockPath, relayMode, relayURL, hubURL, sessionID := parseTestFlags(t, nil)
	cfg, err := resolveServerConfig(fs, *sockPath, *relayMode, *relayURL, *hubURL, *sessionID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.relayMode {
		t.Errorf("expected relayMode=false, got true")
	}
	if cfg.relayURL != e2ee.DefaultRelayWsURL {
		t.Errorf("relayURL = %q, want %q", cfg.relayURL, e2ee.DefaultRelayWsURL)
	}
	if cfg.effectiveHubURL != e2ee.DefaultHubURL {
		t.Errorf("effectiveHubURL = %q, want %q", cfg.effectiveHubURL, e2ee.DefaultHubURL)
	}
}

func TestResolveServerConfigRelayEnv(t *testing.T) {
	t.Setenv("DTFM_RELAY_URL", "")
	t.Setenv("DTFM_HUB_URL", "")

	cases := []struct {
		name      string
		envVal    string
		args      []string
		wantRelay bool
		wantErr   bool
	}{
		{name: "true", envVal: "true", wantRelay: true},
		{name: "1", envVal: "1", wantRelay: true},
		{name: "TRUE with whitespace", envVal: "  TRUE \n", wantRelay: true},
		{name: "t", envVal: "t", wantRelay: true},
		{name: "false", envVal: "false", wantRelay: false},
		{name: "0", envVal: "0", wantRelay: false},
		{name: "whitespace only", envVal: "   ", wantRelay: false},
		{name: "invalid fails closed", envVal: "invalid", wantErr: true},
		{name: "yes fails closed", envVal: "yes", wantErr: true},
		{name: "CLI --relay=false overrides DTFM_RELAY=true", envVal: "true", args: []string{"--relay=false"}, wantRelay: false},
		{name: "CLI --relay overrides DTFM_RELAY=false", envVal: "false", args: []string{"--relay"}, wantRelay: true},
		{name: "CLI --relay=true overrides DTFM_RELAY=false", envVal: "false", args: []string{"--relay=true"}, wantRelay: true},
		{name: "CLI --relay overrides invalid DTFM_RELAY", envVal: "invalid", args: []string{"--relay"}, wantRelay: true},
		{name: "CLI --relay=false overrides invalid DTFM_RELAY", envVal: "invalid", args: []string{"--relay=false"}, wantRelay: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DTFM_RELAY", tc.envVal)
			fs, sockPath, relayMode, relayURL, hubURL, sessionID := parseTestFlags(t, tc.args)
			cfg, err := resolveServerConfig(fs, *sockPath, *relayMode, *relayURL, *hubURL, *sessionID)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if !strings.Contains(err.Error(), "DTFM_RELAY") || !strings.Contains(err.Error(), strings.TrimSpace(tc.envVal)) {
					t.Errorf("error %q should mention DTFM_RELAY and invalid value %q", err.Error(), tc.envVal)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.relayMode != tc.wantRelay {
				t.Errorf("relayMode = %v, want %v", cfg.relayMode, tc.wantRelay)
			}
		})
	}
}

func TestResolveServerConfigURLEnvAndHubDerivation(t *testing.T) {
	t.Setenv("DTFM_RELAY", "")

	cases := []struct {
		name         string
		envRelayURL  string
		envHubURL    string
		args         []string
		wantRelayURL string
		wantHubURL   string
	}{
		{
			name:         "DTFM_RELAY_URL wss derives https hub",
			envRelayURL:  "  wss://relay.example.com/ws  ",
			wantRelayURL: "wss://relay.example.com/ws",
			wantHubURL:   "https://relay.example.com",
		},
		{
			name:         "DTFM_RELAY_URL ws with subpath derives http hub",
			envRelayURL:  "ws://127.0.0.1:8080/custom/ws/",
			wantRelayURL: "ws://127.0.0.1:8080/custom/ws/",
			wantHubURL:   "http://127.0.0.1:8080/custom",
		},
		{
			name:         "DTFM_HUB_URL overrides derived hub URL",
			envRelayURL:  "wss://relay.example.com/ws",
			envHubURL:    "  https://hub.example.com  ",
			wantRelayURL: "wss://relay.example.com/ws",
			wantHubURL:   "https://hub.example.com",
		},
		{
			name:         "DTFM_HUB_URL alone overrides default hub URL",
			envHubURL:    "https://hub.example.com",
			wantRelayURL: e2ee.DefaultRelayWsURL,
			wantHubURL:   "https://hub.example.com",
		},
		{
			name:         "CLI --hub-url overrides DTFM_HUB_URL and derivation",
			envRelayURL:  "wss://relay.example.com/ws",
			envHubURL:    "https://env-hub.example.com",
			args:         []string{"--hub-url", "https://cli-hub.example.com"},
			wantRelayURL: "wss://relay.example.com/ws",
			wantHubURL:   "https://cli-hub.example.com",
		},
		{
			name:         "CLI --relay-url overrides DTFM_RELAY_URL and derives hub",
			envRelayURL:  "wss://env-relay.example.com/ws",
			args:         []string{"--relay-url", "wss://cli-relay.example.com/ws"},
			wantRelayURL: "wss://cli-relay.example.com/ws",
			wantHubURL:   "https://cli-relay.example.com",
		},
		{
			name:         "CLI --relay-url with DTFM_HUB_URL uses DTFM_HUB_URL",
			envHubURL:    "https://env-hub.example.com",
			args:         []string{"--relay-url", "wss://cli-relay.example.com/ws"},
			wantRelayURL: "wss://cli-relay.example.com/ws",
			wantHubURL:   "https://env-hub.example.com",
		},
		{
			name:         "whitespace-only env vars are ignored",
			envRelayURL:  "   ",
			envHubURL:    "\t\n",
			wantRelayURL: e2ee.DefaultRelayWsURL,
			wantHubURL:   e2ee.DefaultHubURL,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DTFM_RELAY_URL", tc.envRelayURL)
			t.Setenv("DTFM_HUB_URL", tc.envHubURL)

			fs, sockPath, relayMode, relayURL, hubURL, sessionID := parseTestFlags(t, tc.args)
			cfg, err := resolveServerConfig(fs, *sockPath, *relayMode, *relayURL, *hubURL, *sessionID)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.relayURL != tc.wantRelayURL {
				t.Errorf("relayURL = %q, want %q", cfg.relayURL, tc.wantRelayURL)
			}
			if cfg.effectiveHubURL != tc.wantHubURL {
				t.Errorf("effectiveHubURL = %q, want %q", cfg.effectiveHubURL, tc.wantHubURL)
			}
		})
	}
}

func TestRunEnvVarIntegration(t *testing.T) {
	t.Run("invalid DTFM_RELAY fails closed in server mode", func(t *testing.T) {
		t.Setenv("DTFM_RELAY", "invalid")
		var stdout, stderr bytes.Buffer
		code := run([]string{"dtfm"}, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("run() = %d, want 1", code)
		}
		if !strings.Contains(stderr.String(), "DTFM_RELAY") || !strings.Contains(stderr.String(), "invalid") {
			t.Errorf("stderr = %q, expected DTFM_RELAY and invalid value", stderr.String())
		}
	})

	t.Run("invalid DTFM_RELAY does not break version or help", func(t *testing.T) {
		t.Setenv("DTFM_RELAY", "invalid")
		for _, args := range [][]string{
			{"dtfm", "--version"},
			{"dtfm", "-v"},
			{"dtfm", "version"},
			{"dtfm", "--help"},
			{"dtfm", "-h"},
			{"dtfm", "help"},
			{"dtfm", "--socket", "/tmp/nonexistent.sock", "--version"},
			{"dtfm", "--relay", "--help"},
		} {
			var stdout, stderr bytes.Buffer
			code := run(args, &stdout, &stderr)
			if code != 0 {
				t.Errorf("run(%v) = %d, want 0 (stderr: %s)", args, code, stderr.String())
			}
		}
	})

	t.Run("DTFM_RELAY=true with --relay=false enters local socket mode", func(t *testing.T) {
		t.Setenv("DTFM_RELAY", "true")
		tmpDir := t.TempDir()
		if err := os.Chmod(tmpDir, 0700); err != nil {
			t.Fatal(err)
		}
		notASocket := filepath.Join(tmpDir, "regular-file")
		if err := os.WriteFile(notASocket, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}

		var stdout, stderr bytes.Buffer
		code := run([]string{"dtfm", "--relay=false", "--socket", notASocket}, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("run() = %d, want 1", code)
		}
		if !strings.Contains(stderr.String(), "not a socket") {
			t.Errorf("stderr = %q, expected local socket mode error", stderr.String())
		}
	})

	t.Run("DTFM_RELAY=true enters relay mode without --relay", func(t *testing.T) {
		t.Setenv("DTFM_RELAY", "1")
		t.Setenv("DTFM_RELAY_URL", "http://127.0.0.1:1/ws")

		var stdout, stderr bytes.Buffer
		code := run([]string{"dtfm"}, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("run() = %d, want 1", code)
		}
		if !strings.Contains(stderr.String(), "Error connecting to relay server") {
			t.Errorf("stderr = %q, expected relay connection error", stderr.String())
		}
	})
}
