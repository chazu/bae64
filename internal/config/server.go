package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
)

type Server struct {
	Hostname    string `toml:"hostname"`
	TailnetName string `toml:"tailnet_name"`
	LogLevel    string `toml:"log_level"`
	StateDir    string `toml:"state_dir"`
}

func LoadServer(path string) (*Server, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read server config %s: %w", path, err)
	}
	var s Server
	if err := toml.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("parse server config: %w", err)
	}
	if err := s.applyDefaults(); err != nil {
		return nil, err
	}
	return &s, nil
}

func (s *Server) applyDefaults() error {
	if s.Hostname == "" {
		return fmt.Errorf("server config: hostname is required")
	}
	if s.TailnetName == "" {
		return fmt.Errorf("server config: tailnet_name is required")
	}
	if s.LogLevel == "" {
		s.LogLevel = "info"
	}
	if s.StateDir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return fmt.Errorf("resolve user config dir: %w", err)
		}
		s.StateDir = filepath.Join(base, "bae64-server")
	}
	return os.MkdirAll(s.StateDir, 0o700)
}
