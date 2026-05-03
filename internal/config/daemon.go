// Package config loads the operator-managed TOML configuration for bae64d
// and bae64-server. Defaults resolve via os.UserConfigDir() when the operator
// leaves state_dir blank, so the same config works across darwin/linux/windows.
package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
)

type Daemon struct {
	DeviceID    string `toml:"device_id"`
	ServerAddr  string `toml:"server_addr"`
	TailnetName string `toml:"tailnet_name"`
	LogLevel    string `toml:"log_level"`
	StateDir    string `toml:"state_dir"`
}

func LoadDaemon(path string) (*Daemon, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read daemon config %s: %w", path, err)
	}
	var d Daemon
	if err := toml.Unmarshal(b, &d); err != nil {
		return nil, fmt.Errorf("parse daemon config: %w", err)
	}
	if err := d.applyDefaults(); err != nil {
		return nil, err
	}
	return &d, nil
}

func (d *Daemon) applyDefaults() error {
	if d.DeviceID == "" {
		return fmt.Errorf("daemon config: device_id is required")
	}
	if d.ServerAddr == "" {
		return fmt.Errorf("daemon config: server_addr is required")
	}
	if d.TailnetName == "" {
		return fmt.Errorf("daemon config: tailnet_name is required")
	}
	if d.LogLevel == "" {
		d.LogLevel = "info"
	}
	if d.StateDir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return fmt.Errorf("resolve user config dir: %w", err)
		}
		d.StateDir = filepath.Join(base, "bae64")
	}
	return os.MkdirAll(d.StateDir, 0o700)
}
