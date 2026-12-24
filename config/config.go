package config

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/Karmenzind/kd/internal/run"
	"github.com/Karmenzind/kd/pkg"
)

var CONFIG_PATH string

type LoggerConfig struct {
	Enable           bool   `default:"true" toml:"enable"`
	Path             string `toml:"path"`
	Level            string `default:"warn" toml:"level"`
	Stderr           bool   `default:"false" toml:"stderr"`
	RedirectToStream bool   `default:"false" toml:"redirect_to_stream"`
}

// DisplayConfig controls which parts of a word result are rendered. Every part
// defaults to shown, so a config file without [display] keeps the old output.
type DisplayConfig struct {
	Title         bool `default:"true" toml:"title"`
	Pronunciation bool `default:"true" toml:"pronunciation"`
	Paraphrase    bool `default:"true" toml:"paraphrase"`
	Star          bool `default:"true" toml:"star"`
	Rank          bool `default:"true" toml:"rank"`
	Pattern       bool `default:"true" toml:"pattern"`
	Collins       bool `default:"true" toml:"collins"`
	Examples      bool `default:"true" toml:"examples"`
}

type Config struct {
	// FIXME (k): <2025-06-12 01:08>
	Debug bool `default:"false" toml:"debug"`

	// Modules      []string
	EnableEmoji         bool   `default:"true" toml:"enable_emoji"`
	Paging              bool   `default:"true" toml:"paging"`
	PagerCommand        string `toml:"pager_command"`
	EnglishOnly         bool   `default:"false" toml:"english_only"`
	Theme               string `default:"temp" toml:"theme"`
	HTTPProxy           string `toml:"http_proxy"`
	ClearScreen         bool   `toml:"clear_screen" default:"false"`
	FreqAlert           bool   `toml:"freq_alert" default:"false"`
	Brief               bool   `toml:"brief" default:"false"`
	AudioCacheMaxSizeMB uint64 `toml:"audio_cache_max_size_mb" default:"2048"`
	// CompletionLimit 一次Tab补全最多给出的候选数。
	CompletionLimit uint64 `toml:"completion_limit" default:"12"`

	// SplitCamelcaseAndSnakecase 查询英文标识符时先按驼峰/下划线拆词再翻译（偏编程场景）。
	SplitCamelcaseAndSnakecase bool `toml:"split_camelcase_and_snakecase" default:"false"`

	// MaxCached    uint   `default:"10000" toml:"max_cached"`

	Display DisplayConfig `toml:"display"`
	Logging LoggerConfig  `toml:"logging"`

	FileExists bool  `toml:"-"`
	ModTime    int64 `toml:"-"`
}

func (c *Config) CheckAndApply() (err error) {
	const maxAudioCacheSizeMB = uint64(^uint64(0)>>1) / (1 << 20)
	if c.AudioCacheMaxSizeMB > maxAudioCacheSizeMB {
		return fmt.Errorf("[audio_cache_max_size_mb] 音频缓存上限过大：%d", c.AudioCacheMaxSizeMB)
	}
	if c.CompletionLimit == 0 {
		return errors.New("[completion_limit] 补全条数上限至少为1")
	}
	if c.HTTPProxy != "" {
		proxyRegex := `^(https?:\/\/)(?:[\w\-\.]+(?::[\w\-\.]*)?@)?(?:\d{1,3}(?:\.\d{1,3}){3}|\[[^\]]+\]|[a-zA-Z0-9\-\.]+):\d{1,5}$`
		re := regexp.MustCompile(proxyRegex)
		if !re.MatchString(c.HTTPProxy) {
			return errors.New(`[http_proxy] 代理地址格式不合法，请参考以下格式：  
  - http://127.0.0.1:8080
  - http://example.com:80
  - https://username:password@192.168.1.1:3128
  - https://[2001:db8::1]:443`)
		}
		// if !strings.HasPrefix(c.HTTPProxy, "http:") && !
		proxyUrl, err := url.Parse(c.HTTPProxy)
		if err != nil {
			return fmt.Errorf("[http_proxy] 代理地址格式不合法（%s）", err)
		}
		http.DefaultTransport = &http.Transport{Proxy: http.ProxyURL(proxyUrl)}
	}

	if c.Logging.Level != "" {
		c.Logging.Level = strings.ToLower(c.Logging.Level)
		if c.Logging.Level == "warning" {
			c.Logging.Level = "warn"
		} else if !slices.Contains([]string{"debug", "info", "warn", "panic", "fatal"}, c.Logging.Level) {
			return fmt.Errorf("[logging.level] 不支持的日志等级：%s", c.Logging.Level)
		}
	}

	if pkg.HasAnyFlag("log-to-stream") {
		c.Logging.Enable = true
		c.Logging.RedirectToStream = true
	}
	return
}

var Cfg = Config{}

func configPathFor(goos, home string) string {
	if goos == "windows" {
		return filepath.Join(home, "kd.toml")
	}
	return filepath.Join(home, ".config", "kd.toml")
}

func getConfigPath() string {
	home, _ := os.UserHomeDir()
	return configPathFor(runtime.GOOS, home)
}

// func getDaemonCreatetime() int64 {
// }

func applyDefaults(v any) error {
	value := reflect.ValueOf(v)
	if value.Kind() != reflect.Pointer || value.IsNil() || value.Elem().Kind() != reflect.Struct {
		return errors.New("applyDefaults: expected a non-nil pointer to a struct")
	}
	value = value.Elem()
	for i := 0; i < value.NumField(); i++ {
		fieldType := value.Type().Field(i)
		if !fieldType.IsExported() {
			continue
		}
		field := value.Field(i)
		if tag, ok := fieldType.Tag.Lookup("default"); ok {
			switch field.Kind() {
			case reflect.Bool:
				parsed, err := strconv.ParseBool(tag)
				if err != nil {
					return fmt.Errorf("default for %s: %w", fieldType.Name, err)
				}
				if field.IsZero() {
					field.SetBool(parsed)
				}
			case reflect.String:
				if field.IsZero() {
					field.SetString(tag)
				}
			case reflect.Uint64:
				parsed, err := strconv.ParseUint(tag, 10, 64)
				if err != nil {
					return fmt.Errorf("default for %s: %w", fieldType.Name, err)
				}
				if field.IsZero() {
					field.SetUint(parsed)
				}
			default:
				return fmt.Errorf("default for %s: unsupported type %s", fieldType.Name, field.Type())
			}
		}
		if field.Kind() == reflect.Struct {
			if err := applyDefaults(field.Addr().Interface()); err != nil {
				return fmt.Errorf("%s: %w", fieldType.Name, err)
			}
		}
	}
	return nil
}

func parseConfig() (err error) {
	if err := applyDefaults(&Cfg); err != nil {
		return err
	}
	p := CONFIG_PATH
	if fileinfo, fileErr := os.Stat(p); fileErr == nil {
		Cfg.FileExists = true
		Cfg.ModTime = fileinfo.ModTime().Unix()
		_, err = toml.DecodeFile(p, &Cfg)
	} else {
		applyPlatformDefaults(&Cfg)
	}
	return err
}

// applyPlatformDefaults changes the defaults that depend on the system, for
// when no config file exists.
func applyPlatformDefaults(c *Config) {
	switch runtime.GOOS {
	// case "darwin": // MacOS
	//     c.Paging = false
	case "linux":
		if run.Info.GetOSInfo().IsDebianBased {
			c.Paging = false
		}
	}
}

// DefaultCompletionLimit is completion_limit when the config sets none.
const DefaultCompletionLimit = 12

// CompletionLimit reads completion_limit alone from the config file, for shell
// completion, which runs on every Tab and so skips InitConfig. A missing,
// unreadable or invalid value gives DefaultCompletionLimit.
func CompletionLimit() int {
	return completionLimitAt(getConfigPath())
}

func completionLimitAt(path string) int {
	var c struct {
		CompletionLimit int64 `toml:"completion_limit"`
	}
	if _, err := toml.DecodeFile(path, &c); err != nil || c.CompletionLimit < 1 {
		return DefaultCompletionLimit
	}
	return int(min(c.CompletionLimit, 1<<20))
}

func InitConfig() error {
	CONFIG_PATH = getConfigPath()
	err := parseConfig()
	if err != nil {
		if strings.HasPrefix(err.Error(), "toml") {
			return fmt.Errorf("解析配置文件失败，请检查toml文件语法（%s）", err)
		}
		return fmt.Errorf("解析配置文件失败（%s）", err)
	}
	return Cfg.CheckAndApply()
}
