package config

import (
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"
)

// UnwrangleSettings controls the retailer product-detail integration.
type UnwrangleSettings struct {
	Enabled bool
	APIKey  string
	Timeout time.Duration
}

func validateUnwrangle(cfg *Config) error {
	c := &cfg.Unwrangle
	if !c.Enabled {
		return nil
	}
	if c.Timeout <= 0 {
		return fmt.Errorf("APP_UNWRANGLE_TIMEOUT must be a positive duration")
	}
	c.APIKey = strings.TrimSpace(c.APIKey)
	if c.APIKey == "" && cfg.UnwrangleAPIKeyFile != "" {
		b, err := os.ReadFile(cfg.UnwrangleAPIKeyFile)
		if err != nil {
			return fmt.Errorf("APP_UNWRANGLE_API_KEY_FILE cannot be read: %w", err)
		}
		c.APIKey = strings.TrimSpace(string(b))
	}
	if c.APIKey == "" {
		return fmt.Errorf("APP_UNWRANGLE_API_KEY or APP_UNWRANGLE_API_KEY_FILE is required when APP_UNWRANGLE_ENABLED is true")
	}
	if strings.IndexFunc(c.APIKey, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return fmt.Errorf("the Unwrangle API key contains whitespace or control characters")
	}
	return nil
}

// UnwrangleFromEnv loads settings for commands that do not start the server.
func UnwrangleFromEnv() (UnwrangleSettings, error) {
	cfg := buildConfig(newViper())
	if err := validateUnwrangle(cfg); err != nil {
		return UnwrangleSettings{}, err
	}
	return cfg.Unwrangle, nil
}
