package config

import (
	"bytes"
	"strings"

	"github.com/BurntSushi/toml"
)

// GenerateDefaultConfig returns the default configuration as TOML, for
// --generate-config and for creating a missing config file. It never reflects
// the loaded config: by the time --generate-config runs, Cfg already holds the
// user's file.
func GenerateDefaultConfig() (string, error) {
	c, err := defaultConfig()
	if err != nil {
		return "", err
	}
	return encodeConfig(c)
}

// defaultConfig returns the configuration kd uses when no config file exists.
func defaultConfig() (Config, error) {
	var c Config
	if err := applyDefaults(&c); err != nil {
		return c, err
	}
	applyPlatformDefaults(&c)
	return c, nil
}

// encodeConfig writes c as TOML, leaving out the options users should not set.
func encodeConfig(c Config) (string, error) {
	var buf = new(bytes.Buffer)
	var err error
	encoder := toml.NewEncoder(buf)
	if err = encoder.Encode(c); err != nil {
		return "", err
	}
	var validline int
	lines := strings.Split(buf.String(), "\n")
	for _, line := range lines {
		if strings.HasPrefix(line, "debug =") ||
			strings.HasPrefix(line, "enable_emoji =") {
			continue
		}
		lines[validline] = line
		validline++
	}
	return strings.Join(lines[:validline], "\n"), err
}
