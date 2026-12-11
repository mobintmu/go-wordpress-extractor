package config

import (
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"
)

// Channel3Settings holds the URL lookup integration's runtime settings.
type Channel3Settings struct {
	Enabled     bool
	APIKey      string
	Timeout     time.Duration
	MinInterval time.Duration
}

func validateChannel3(cfg *Config) error {
	c := &cfg.Channel3
	if !c.Enabled {
		return nil
	}
	if c.Timeout <= 0 {
		return fmt.Errorf("APP_CHANNEL3_TIMEOUT must be a positive duration")
	}
	if c.MinInterval < 0 || c.MinInterval > time.Minute {
		return fmt.Errorf("APP_CHANNEL3_MIN_INTERVAL_MS must be between 0 and 60000")
	}
	c.APIKey = strings.TrimSpace(c.APIKey)
	if c.APIKey == "" && cfg.Channel3APIKeyFile != "" {
		b, err := os.ReadFile(cfg.Channel3APIKeyFile)
		if err != nil {
			return fmt.Errorf("APP_CHANNEL3_API_KEY_FILE cannot be read: %w", err)
		}
		c.APIKey = strings.TrimSpace(string(b))
	}
	if c.APIKey == "" {
		return fmt.Errorf("APP_CHANNEL3_API_KEY or APP_CHANNEL3_API_KEY_FILE is required when APP_CHANNEL3_ENABLED is true")
	}
	if strings.IndexFunc(c.APIKey, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return fmt.Errorf("the Channel3 API key contains whitespace or control characters")
	}
	return nil
}

// Channel3FromEnv loads Channel3 settings for tools that do not start the server.
func Channel3FromEnv() (Channel3Settings, error) {
	cfg := buildConfig(newViper())
	if err := validateChannel3(cfg); err != nil {
		return Channel3Settings{}, err
	}
	return cfg.Channel3, nil
}
