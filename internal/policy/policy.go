// Package policy decides what each player is allowed to play directly.
package policy

import (
	"emby-policy-proxy/internal/config"
	"emby-policy-proxy/internal/identify"
)

const DefaultPlayer = "default"

// Capabilities is what a player may receive untranscoded. MaxBitDepth 0 means no limit.
// Delivery is how a blocked file is replaced; "" means choose by the kind of player.
type Capabilities struct {
	AV1         bool
	MaxBitDepth int
	Delivery    string
}

func (c Capabilities) Unrestricted() bool {
	return c.AV1 && c.MaxBitDepth == 0
}

type Decision struct {
	Player string
	Capabilities
}

type Policy struct {
	defaults Capabilities
	players  []config.Player
}

func New(cfg config.Config) Policy {
	return Policy{
		defaults: apply(Capabilities{AV1: true}, cfg.Defaults),
		players:  cfg.Players,
	}
}

// For returns the defaults, overridden by the first player entry that matches.
func (p Policy) For(id identify.Identity) Decision {
	for _, player := range p.players {
		if matches(player.Match, id) {
			return Decision{Player: player.Name, Capabilities: apply(p.defaults, player.Limits)}
		}
	}
	return Decision{Player: DefaultPlayer, Capabilities: p.defaults}
}

func apply(base Capabilities, limits config.Limits) Capabilities {
	if limits.AV1 != nil {
		base.AV1 = *limits.AV1
	}
	if limits.MaxBitDepth != nil {
		base.MaxBitDepth = *limits.MaxBitDepth
	}
	if limits.Delivery != nil {
		base.Delivery = *limits.Delivery
	}
	return base
}

func matches(m config.Match, id identify.Identity) bool {
	return matchField(m.Client, id.Client) && matchField(m.DeviceName, id.DeviceName) &&
		matchField(m.DeviceID, id.DeviceID) && matchField(m.UserID, id.UserID) &&
		matchField(m.UserAgent, id.UserAgent)
}

func matchField(p *config.Pattern, value string) bool {
	return p == nil || p.Matches(value)
}
