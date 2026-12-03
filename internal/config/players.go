package config

import (
	"errors"
	"fmt"
	"regexp"
)

const (
	ModeObserve = "observe"
	ModeEnforce = "enforce"

	// DeliveryHLS redirects a blocked file request to an HLS playlist: seekable, but the
	// player must be able to follow a playlist. DeliveryStream sends one continuous stream.
	DeliveryHLS    = "hls"
	DeliveryStream = "stream"
)

var regexLiteral = regexp.MustCompile(`^/(.*)/(i?)$`)

// Limits says what a player may play directly. A nil field means "not set here".
type Limits struct {
	AV1         *bool   `yaml:"av1"`
	MaxBitDepth *int    `yaml:"max_bit_depth"`
	Delivery    *string `yaml:"delivery"`
}

type Player struct {
	Name   string `yaml:"name"`
	Match  Match  `yaml:"match"`
	Limits `yaml:",inline"`
}

// Match lists patterns that must all match the player's self-reported identity.
type Match struct {
	Client     *Pattern `yaml:"client"`
	DeviceName *Pattern `yaml:"device_name"`
	DeviceID   *Pattern `yaml:"device_id"`
	UserID     *Pattern `yaml:"user_id"`
	UserAgent  *Pattern `yaml:"user_agent"`
}

// Pattern is either /regex/ (add a trailing i to ignore case) or a plain string,
// which must equal the whole value ignoring case.
type Pattern struct {
	re *regexp.Regexp
}

func (p *Pattern) UnmarshalText(text []byte) error {
	re, err := regexp.Compile(patternSource(string(text)))
	if err != nil {
		return fmt.Errorf("pattern %q: %w", text, err)
	}
	p.re = re
	return nil
}

func patternSource(text string) string {
	m := regexLiteral.FindStringSubmatch(text)
	if m == nil {
		return "(?i)^" + regexp.QuoteMeta(text) + "$"
	}
	if m[2] == "i" {
		return "(?i)" + m[1]
	}
	return m[1]
}

func (p *Pattern) Matches(value string) bool {
	return p.re.MatchString(value)
}

func (m Match) patterns() []*Pattern {
	return []*Pattern{m.Client, m.DeviceName, m.DeviceID, m.UserID, m.UserAgent}
}

func (m Match) empty() bool {
	for _, p := range m.patterns() {
		if p != nil {
			return false
		}
	}
	return true
}

func (l Limits) validate(where string) error {
	if l.MaxBitDepth != nil && *l.MaxBitDepth != 0 && *l.MaxBitDepth < 8 {
		return fmt.Errorf("%s.max_bit_depth: want 0 (no limit) or at least 8, got %d", where, *l.MaxBitDepth)
	}
	if l.Delivery != nil && *l.Delivery != DeliveryHLS && *l.Delivery != DeliveryStream {
		return fmt.Errorf("%s.delivery: want %s or %s, got %q", where, DeliveryHLS, DeliveryStream, *l.Delivery)
	}
	return nil
}

func (p Player) validate(index int) error {
	where := fmt.Sprintf("players[%d]", index)
	var errs []error
	if p.Name == "" {
		errs = append(errs, fmt.Errorf("%s.name: required", where))
	}
	if p.Match.empty() {
		errs = append(errs, fmt.Errorf("%s.match: needs at least one of client, device_name, device_id, user_id, user_agent", where))
	}
	return errors.Join(append(errs, p.Limits.validate(where))...)
}

func validatePlayers(players []Player) error {
	var errs []error
	for i, p := range players {
		errs = append(errs, p.validate(i))
	}
	return errors.Join(errs...)
}

func validateMode(mode string) error {
	if mode != ModeObserve && mode != ModeEnforce {
		return fmt.Errorf("mode: want %s or %s, got %q", ModeObserve, ModeEnforce, mode)
	}
	return nil
}
