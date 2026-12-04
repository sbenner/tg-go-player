package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type config struct {
	LogLevel        string `json:"log_level"`
	LogFile         string `json:"log_file"`
	BotToken        string `json:"bot_token"`
	LibraryPassword string `json:"library_password"`
	MusicDir        string `json:"music_dir"`
	StreamURL       string `json:"stream_url"`
	StreamAddr      string `json:"stream_addr"`
}

func loadConfig(path string) (config, error) {
	cfg := config{}
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("read configuration: %w", err)
	}
	if err = json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("invalid JSON in %s: %w", path, err)
	}
	if strings.TrimSpace(cfg.BotToken) == "" || strings.TrimSpace(cfg.LibraryPassword) == "" {
		return cfg, fmt.Errorf("%s requires bot_token and library_password", path)
	}
	if cfg.StreamAddr == "" {
		cfg.StreamAddr = "127.0.0.1:8080"
	}
	if cfg.MusicDir == "" {
		cfg.MusicDir = "~/Music"
	}
	if strings.HasPrefix(cfg.MusicDir, "~/") || cfg.MusicDir == "~" {
		home, err := os.UserHomeDir()
		if err != nil {
			return cfg, errors.New("cannot locate home directory for music_dir")
		}
		cfg.MusicDir = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(cfg.MusicDir, "~"), "/"))
	}
	return cfg, nil
}
