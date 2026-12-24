package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseConfigAndApply(t *testing.T) {
	originalPath := CONFIG_PATH
	originalCfg := Cfg
	t.Cleanup(func() {
		CONFIG_PATH = originalPath
		Cfg = originalCfg
	})

	CONFIG_PATH = filepath.Join(t.TempDir(), "kd.toml")
	content := `
theme = "wudao"
brief = true
paging = false

[logging]
enable = false
level = "WARNING"
stderr = true
`
	if err := os.WriteFile(CONFIG_PATH, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	Cfg = Config{}
	if err := parseConfig(); err != nil {
		t.Fatalf("parseConfig() error = %v", err)
	}
	if err := Cfg.CheckAndApply(); err != nil {
		t.Fatalf("CheckAndApply() error = %v", err)
	}

	if !Cfg.FileExists {
		t.Fatal("FileExists = false, want true")
	}
	if Cfg.Theme != "wudao" || !Cfg.Brief || Cfg.Paging {
		t.Fatalf("parsed config = %+v", Cfg)
	}
	if Cfg.Logging.Enable || !Cfg.Logging.Stderr || Cfg.Logging.Level != "warn" {
		t.Fatalf("parsed logging config = %+v", Cfg.Logging)
	}
	if !Cfg.EnableEmoji {
		t.Fatal("EnableEmoji default = false, want true")
	}
}

func TestConfigValidation(t *testing.T) {
	tests := []struct {
		name    string
		config  Config
		wantErr bool
		level   string
	}{
		{
			name:    "invalid proxy",
			config:  Config{CompletionLimit: 12, HTTPProxy: "localhost:8080"},
			wantErr: true,
		},
		{
			name:    "invalid log level",
			config:  Config{CompletionLimit: 12, Logging: LoggerConfig{Level: "verbose"}},
			wantErr: true,
		},
		{
			name:   "warning alias",
			config: Config{CompletionLimit: 12, Logging: LoggerConfig{Level: "WARNING"}},
			level:  "warn",
		},
		{
			name:    "zero completion limit",
			config:  Config{},
			wantErr: true,
		},
		{
			name:    "audio cache limit overflow",
			config:  Config{CompletionLimit: 12, AudioCacheMaxSizeMB: ^uint64(0)},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.config.CheckAndApply()
			if (err != nil) != tt.wantErr {
				t.Fatalf("CheckAndApply() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.level != "" && tt.config.Logging.Level != tt.level {
				t.Fatalf("Logging.Level = %q, want %q", tt.config.Logging.Level, tt.level)
			}
		})
	}
}

// The generated config holds the defaults, never the loaded config (#53):
// --generate-config runs after the user's file has been read into Cfg.
func TestGenerateDefaultConfig(t *testing.T) {
	originalCfg := Cfg
	Cfg = Config{Theme: "wudao", Brief: true, CompletionLimit: 50, AudioCacheMaxSizeMB: 1,
		Display: DisplayConfig{Title: true}, Logging: LoggerConfig{Level: "debug"}}
	t.Cleanup(func() { Cfg = originalCfg })

	got, err := GenerateDefaultConfig()
	if err != nil {
		t.Fatalf("GenerateDefaultConfig() error = %v", err)
	}
	for _, unexpected := range []string{"debug =", "enable_emoji =", "fileexists", "modtime"} {
		if strings.Contains(strings.ToLower(got), unexpected) {
			t.Fatalf("generated config contains internal field %q:\n%s", unexpected, got)
		}
	}
	for _, want := range []string{`theme = "temp"`, "brief = false", "completion_limit = 12",
		"audio_cache_max_size_mb = 2048", "split_camelcase_and_snakecase = false",
		"[logging]", `level = "warn"`, "rank = true"} {
		if !strings.Contains(got, want) {
			t.Fatalf("generated config lacks %q:\n%s", want, got)
		}
	}
}

func TestMissingConfigUsesDefaults(t *testing.T) {
	originalPath := CONFIG_PATH
	originalCfg := Cfg
	t.Cleanup(func() {
		CONFIG_PATH = originalPath
		Cfg = originalCfg
	})

	CONFIG_PATH = filepath.Join(t.TempDir(), "missing.toml")
	Cfg = Config{}
	if err := parseConfig(); err != nil {
		t.Fatalf("parseConfig() error = %v", err)
	}

	if Cfg.FileExists {
		t.Fatal("FileExists = true for missing config")
	}
	if Cfg.Theme != "temp" || !Cfg.EnableEmoji {
		t.Fatalf("defaults = %+v, want theme=temp and enable_emoji=true", Cfg)
	}
	if !Cfg.Logging.Enable || Cfg.Logging.Level != "warn" {
		t.Fatalf("logging defaults = %+v", Cfg.Logging)
	}
	if Cfg.AudioCacheMaxSizeMB != 2048 {
		t.Fatalf("AudioCacheMaxSizeMB = %d, want 2048", Cfg.AudioCacheMaxSizeMB)
	}
	if Cfg.SplitCamelcaseAndSnakecase {
		t.Fatal("SplitCamelcaseAndSnakecase default = true, want false")
	}
}

func TestGeneratedConfigRoundTrip(t *testing.T) {
	originalPath := CONFIG_PATH
	originalCfg := Cfg
	t.Cleanup(func() {
		CONFIG_PATH = originalPath
		Cfg = originalCfg
	})

	Cfg = Config{
		Paging:                     true,
		PagerCommand:               "less -RF",
		EnglishOnly:                true,
		Theme:                      "wudao",
		Brief:                      true,
		AudioCacheMaxSizeMB:        0,
		SplitCamelcaseAndSnakecase: true,
		Logging: LoggerConfig{
			Enable: true,
			Level:  "info",
			Stderr: true,
		},
	}
	generated, err := encodeConfig(Cfg)
	if err != nil {
		t.Fatalf("encodeConfig() error = %v", err)
	}

	CONFIG_PATH = filepath.Join(t.TempDir(), "generated.toml")
	if err := os.WriteFile(CONFIG_PATH, []byte(generated), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	Cfg = Config{}
	if err := parseConfig(); err != nil {
		t.Fatalf("parse generated config error = %v\n%s", err, generated)
	}

	if Cfg.Theme != "wudao" || !Cfg.Paging || Cfg.PagerCommand != "less -RF" || !Cfg.EnglishOnly || !Cfg.Brief {
		t.Fatalf("round-tripped config = %+v", Cfg)
	}
	if !Cfg.SplitCamelcaseAndSnakecase {
		t.Fatal("round-tripped SplitCamelcaseAndSnakecase = false, want true")
	}
	if !Cfg.Logging.Enable || Cfg.Logging.Level != "info" || !Cfg.Logging.Stderr {
		t.Fatalf("round-tripped logging config = %+v", Cfg.Logging)
	}
	if !Cfg.EnableEmoji {
		t.Fatal("omitted enable_emoji did not recover its default")
	}
	if Cfg.AudioCacheMaxSizeMB != 0 {
		t.Fatalf("AudioCacheMaxSizeMB = %d, want explicit zero", Cfg.AudioCacheMaxSizeMB)
	}
}

func TestConfigPathFor(t *testing.T) {
	home := filepath.Join("home", "tester")
	for _, tt := range []struct {
		goos string
		want string
	}{
		{goos: "windows", want: filepath.Join(home, "kd.toml")},
		{goos: "linux", want: filepath.Join(home, ".config", "kd.toml")},
		{goos: "darwin", want: filepath.Join(home, ".config", "kd.toml")},
	} {
		t.Run(tt.goos, func(t *testing.T) {
			if got := configPathFor(tt.goos, home); got != tt.want {
				t.Fatalf("configPathFor(%q, %q) = %q, want %q", tt.goos, home, got, tt.want)
			}
		})
	}
}

func TestDisplayConfig(t *testing.T) {
	originalPath := CONFIG_PATH
	originalCfg := Cfg
	t.Cleanup(func() {
		CONFIG_PATH = originalPath
		Cfg = originalCfg
	})
	allShown := DisplayConfig{
		Title: true, Pronunciation: true, Paraphrase: true, Star: true,
		Rank: true, Pattern: true, Collins: true, Examples: true,
	}
	partial := allShown
	partial.Rank, partial.Examples = false, false

	tests := []struct {
		name    string
		content string
		want    DisplayConfig
	}{
		{"config without display table", "theme = \"temp\"\n", allShown},
		{"empty display table", "[display]\n", allShown},
		{"partial display table", "[display]\nrank = false\nexamples = false\n", partial},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			CONFIG_PATH = filepath.Join(t.TempDir(), "kd.toml")
			if err := os.WriteFile(CONFIG_PATH, []byte(tt.content), 0o600); err != nil {
				t.Fatalf("WriteFile() error = %v", err)
			}
			Cfg = Config{}
			if err := parseConfig(); err != nil {
				t.Fatalf("parseConfig() error = %v", err)
			}
			if Cfg.Display != tt.want {
				t.Fatalf("Display = %+v, want %+v", Cfg.Display, tt.want)
			}
		})
	}

	t.Run("missing config file", func(t *testing.T) {
		CONFIG_PATH = filepath.Join(t.TempDir(), "missing.toml")
		Cfg = Config{}
		if err := parseConfig(); err != nil {
			t.Fatalf("parseConfig() error = %v", err)
		}
		if Cfg.Display != allShown {
			t.Fatalf("Display = %+v, want all shown", Cfg.Display)
		}
	})

	t.Run("generated config round trip", func(t *testing.T) {
		Cfg = Config{Theme: "temp", Display: partial}
		generated, err := encodeConfig(Cfg)
		if err != nil {
			t.Fatalf("encodeConfig() error = %v", err)
		}
		if !strings.Contains(generated, "[display]") || !strings.Contains(generated, "rank = false") {
			t.Fatalf("generated config is missing the display table:\n%s", generated)
		}
		CONFIG_PATH = filepath.Join(t.TempDir(), "generated.toml")
		if err := os.WriteFile(CONFIG_PATH, []byte(generated), 0o600); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		Cfg = Config{}
		if err := parseConfig(); err != nil {
			t.Fatalf("parseConfig() error = %v\n%s", err, generated)
		}
		if Cfg.Display != partial {
			t.Fatalf("round-tripped Display = %+v, want %+v", Cfg.Display, partial)
		}
	})
}

func TestCompletionLimitAt(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name, content string
		want          int
	}{
		{"set", "theme = \"wudao\"\ncompletion_limit = 30\n", 30},
		{"unset", "theme = \"wudao\"\n", DefaultCompletionLimit},
		{"zero", "completion_limit = 0\n", DefaultCompletionLimit},
		{"negative", "completion_limit = -3\n", DefaultCompletionLimit},
		{"not a number", "completion_limit = \"many\"\n", DefaultCompletionLimit},
		{"broken file", "completion_limit = \n", DefaultCompletionLimit},
		{"huge", "completion_limit = 99999999999\n", 1 << 20},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(dir, tt.name+".toml")
			if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := completionLimitAt(path); got != tt.want {
				t.Fatalf("completionLimitAt() = %d, want %d", got, tt.want)
			}
		})
	}
	if got := completionLimitAt(filepath.Join(dir, "missing.toml")); got != DefaultCompletionLimit {
		t.Fatalf("completionLimitAt(missing) = %d", got)
	}
}
