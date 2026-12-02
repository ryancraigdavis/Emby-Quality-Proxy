package policy

import (
	"os"
	"path/filepath"
	"testing"

	"emby-policy-proxy/internal/config"
	"emby-policy-proxy/internal/identify"
)

const rules = `version: 1
emby:
  url: http://emby:8096
defaults:
  av1: false
  max_bit_depth: 10
players:
  - name: am9pro
    match: {device_name: "/am9/i"}
    av1: true
  - name: reference-box
    match: {client: "Emby for Android TV", device_id: "abc123"}
    av1: true
    max_bit_depth: 0
  - name: apple-tv
    match: {client: "/apple|tvos/i"}
    max_bit_depth: 8
`

func load(t *testing.T, body string) Policy {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return New(cfg)
}

func TestFor(t *testing.T) {
	cases := []struct {
		name string
		id   identify.Identity
		want Decision
	}{
		{"unlisted-player-gets-defaults", identify.Identity{Client: "Emby for Android TV", DeviceName: "BRAVIA 4K"},
			Decision{DefaultPlayer, Capabilities{AV1: false, MaxBitDepth: 10}}},
		{"empty-identity-gets-defaults", identify.Identity{},
			Decision{DefaultPlayer, Capabilities{AV1: false, MaxBitDepth: 10}}},
		{"allow-listed-keeps-other-defaults", identify.Identity{Client: "Emby for Android TV", DeviceName: "Ugoos AM9 Pro"},
			Decision{"am9pro", Capabilities{AV1: true, MaxBitDepth: 10}}},
		{"all-match-fields-required", identify.Identity{Client: "Emby for Android TV", DeviceID: "other"},
			Decision{DefaultPlayer, Capabilities{AV1: false, MaxBitDepth: 10}}},
		{"zero-bit-depth-lifts-limit", identify.Identity{Client: "Emby for Android TV", DeviceID: "abc123"},
			Decision{"reference-box", Capabilities{AV1: true, MaxBitDepth: 0}}},
		{"player-can-be-stricter", identify.Identity{Client: "Emby for Apple TV"},
			Decision{"apple-tv", Capabilities{AV1: false, MaxBitDepth: 8}}},
		{"first-match-wins", identify.Identity{Client: "Emby for Apple TV", DeviceName: "AM9"},
			Decision{"am9pro", Capabilities{AV1: true, MaxBitDepth: 10}}},
	}
	p := load(t, rules)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := p.For(tc.id); got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestNoRulesMeansUnrestricted(t *testing.T) {
	got := load(t, "version: 1\nemby:\n  url: http://emby:8096\n").For(identify.Identity{Client: "anything"})
	if !got.Unrestricted() {
		t.Errorf("got %+v, want unrestricted", got)
	}
}
