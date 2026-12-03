package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadAppliesDefaults(t *testing.T) {
	cfg, err := Load(write(t, "version: 1\nemby:\n  url: http://192.168.1.10:8096\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen.Proxy != ":8080" || cfg.Listen.Admin != ":9090" || cfg.Listen.Test != "" {
		t.Errorf("listen defaults: %+v", cfg.Listen)
	}
	if cfg.Capture.MaxBodyBytes != defaultMaxBodyBytes || cfg.Capture.Enabled {
		t.Errorf("capture defaults: %+v", cfg.Capture)
	}
}

func TestLoadParsesTrustedProxies(t *testing.T) {
	cfg, err := Load(write(t, "version: 1\nemby:\n  url: http://emby:8096\n"+
		"network:\n  trusted_proxies: [172.20.0.0/16, 127.0.0.1/32]\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []netip.Prefix{netip.MustParsePrefix("172.20.0.0/16"), netip.MustParsePrefix("127.0.0.1/32")}
	if len(cfg.Network.TrustedProxies) != 2 || cfg.Network.TrustedProxies[0] != want[0] || cfg.Network.TrustedProxies[1] != want[1] {
		t.Errorf("got %v, want %v", cfg.Network.TrustedProxies, want)
	}
}

const base = "version: 1\nemby:\n  url: http://emby:8096\n"

func TestLoadParsesRules(t *testing.T) {
	cfg, err := Load(write(t, base+"mode: enforce\ndefaults:\n  av1: false\n  max_bit_depth: 10\n"+
		"players:\n  - name: am9pro\n    match: {device_name: \"/am9/i\"}\n    av1: true\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mode != ModeEnforce || *cfg.Defaults.AV1 || *cfg.Defaults.MaxBitDepth != 10 {
		t.Errorf("mode %q defaults %+v", cfg.Mode, cfg.Defaults)
	}
	player := cfg.Players[0]
	if player.Name != "am9pro" || !*player.AV1 || player.MaxBitDepth != nil {
		t.Errorf("player = %+v", player)
	}
	if !player.Match.DeviceName.Matches("Ugoos AM9 Pro") || player.Match.Client != nil {
		t.Errorf("match = %+v", player.Match)
	}
}

func TestModeDefaultsToObserve(t *testing.T) {
	cfg, err := Load(write(t, base))
	if err != nil || cfg.Mode != ModeObserve {
		t.Errorf("mode %q err %v, want observe", cfg.Mode, err)
	}
}

func TestPattern(t *testing.T) {
	cases := []struct {
		name    string
		pattern string
		value   string
		want    bool
	}{
		{"plain-exact", "Emby for Android TV", "Emby for Android TV", true},
		{"plain-ignores-case", "emby for android tv", "Emby for Android TV", true},
		{"plain-is-whole-value", "Emby", "Emby for Android TV", false},
		{"plain-escapes-metacharacters", "AM6B+", "AM6B+", true},
		{"regex-partial", "/BRAVIA/", "Sony BRAVIA 4K", true},
		{"regex-case-sensitive", "/bravia/", "Sony BRAVIA 4K", false},
		{"regex-ignore-case", "/bravia/i", "Sony BRAVIA 4K", true},
		{"regex-anchored", "/^Apple TV$/", "Apple TV 4K", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p Pattern
			if err := p.UnmarshalText([]byte(tc.pattern)); err != nil {
				t.Fatal(err)
			}
			if got := p.Matches(tc.value); got != tc.want {
				t.Errorf("%q matches %q = %v, want %v", tc.pattern, tc.value, got, tc.want)
			}
		})
	}
}

func TestLoadRejects(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		wantErr string
	}{
		{"missing-version", "emby:\n  url: http://emby:8096\n", "version"},
		{"missing-emby-url", "version: 1\n", "emby.url"},
		{"emby-url-without-scheme", "version: 1\nemby:\n  url: emby:8096\n", "emby.url"},
		{"unknown-key", "version: 1\nemby:\n  url: http://emby:8096\nbudgett: {}\n", "budgett"},
		{"bad-log-level", "version: 1\nemby:\n  url: http://emby:8096\nlogging:\n  level: loud\n", "logging.level"},
		{"capture-without-dir", "version: 1\nemby:\n  url: http://emby:8096\ncapture:\n  enabled: true\n", "capture.dir"},
		{"bad-mode", base + "mode: strict\n", "mode"},
		{"player-without-name", base + "players:\n  - match: {client: x}\n", "players[0].name"},
		{"player-without-match", base + "players:\n  - name: tv\n    av1: true\n", "players[0].match"},
		{"player-bad-regex", base + "players:\n  - name: tv\n    match: {client: \"/(/\"}\n", "pattern"},
		{"player-unknown-match-key", base + "players:\n  - name: tv\n    match: {device: x}\n", "device"},
		{"bad-delivery", base + "defaults:\n  delivery: carrier-pigeon\n", "defaults.delivery"},
		{"bit-depth-too-low", base + "defaults:\n  max_bit_depth: 4\n", "defaults.max_bit_depth"},
		{"trusted-proxy-not-cidr", "version: 1\nemby:\n  url: http://emby:8096\nnetwork:\n  trusted_proxies: [172.20.0.2]\n", "172.20.0.2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(write(t, tc.body))
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("got error %v, want one mentioning %q", err, tc.wantErr)
			}
		})
	}
}
