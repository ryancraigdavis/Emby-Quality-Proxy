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
