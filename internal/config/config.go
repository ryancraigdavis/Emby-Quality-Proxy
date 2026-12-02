// Package config loads and validates policy.yaml.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"os"

	"gopkg.in/yaml.v3"
)

const defaultMaxBodyBytes = 5 << 20

type Config struct {
	Version  int      `yaml:"version"`
	Mode     string   `yaml:"mode"`
	Listen   Listen   `yaml:"listen"`
	Emby     Emby     `yaml:"emby"`
	Network  Network  `yaml:"network"`
	Defaults Limits   `yaml:"defaults"`
	Players  []Player `yaml:"players"`
	Capture  Capture  `yaml:"capture"`
	Logging  Logging  `yaml:"logging"`
}

type Listen struct {
	Proxy string `yaml:"proxy"`
	Test  string `yaml:"test"`
	Admin string `yaml:"admin"`
}

type Emby struct {
	URL string `yaml:"url"`
}

type Network struct {
	TrustedProxies []netip.Prefix `yaml:"trusted_proxies"`
}

type Capture struct {
	Enabled      bool   `yaml:"enabled"`
	Dir          string `yaml:"dir"`
	MaxBodyBytes int64  `yaml:"max_body_bytes"`
}

type Logging struct {
	Level string `yaml:"level"`
}

func Load(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, err
	}
	defer f.Close()
	cfg := defaults()
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return cfg, cfg.validate()
}

func defaults() Config {
	return Config{
		Mode:    ModeObserve,
		Listen:  Listen{Proxy: ":8080", Admin: ":9090"},
		Capture: Capture{MaxBodyBytes: defaultMaxBodyBytes},
		Logging: Logging{Level: "info"},
	}
}

func (c Config) validate() error {
	_, urlErr := c.Emby.Upstream()
	_, levelErr := c.Logging.SlogLevel()
	return errors.Join(c.checkVersion(), validateMode(c.Mode), urlErr, levelErr, c.Capture.validate(),
		c.Defaults.validate("defaults"), validatePlayers(c.Players))
}

func (c Config) checkVersion() error {
	if c.Version != 1 {
		return fmt.Errorf("version: want 1, got %d", c.Version)
	}
	return nil
}

func (e Emby) Upstream() (*url.URL, error) {
	u, err := url.Parse(e.URL)
	if err != nil {
		return nil, fmt.Errorf("emby.url: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("emby.url: want http(s)://host[:port], got %q", e.URL)
	}
	return u, nil
}

func (l Logging) SlogLevel() (slog.Level, error) {
	var level slog.Level
	if err := level.UnmarshalText([]byte(l.Level)); err != nil {
		return level, fmt.Errorf("logging.level: %w", err)
	}
	return level, nil
}

func (c Capture) validate() error {
	if c.Enabled && c.Dir == "" {
		return errors.New("capture.dir: required when capture.enabled is true")
	}
	if c.MaxBodyBytes <= 0 {
		return errors.New("capture.max_body_bytes: must be positive")
	}
	return nil
}
