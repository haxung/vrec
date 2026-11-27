package config

import (
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

type Config struct {
	Server ServerConfig `toml:"server"`
	DB     DBConfig     `toml:"database"`
	S3     S3Config     `toml:"s3"`
	ASR    ASRConfig    `toml:"asr"`
	LLM    LLMConfig    `toml:"llm"`
	Logger LoggerConfig `toml:"logger"`
	Input  InputConfig  `toml:"input"`
}

type InputConfig struct {
	Path      string `toml:"path"`
	OutputDir string `toml:"output_dir"`
}

type ServerConfig struct {
	Port         string `toml:"port"`
	SecureCookie bool   `toml:"secure_cookie"`
}

const DefaultResultCompressionThresholdBytes = 256 * 1024

type DBConfig struct {
	Path                            string `toml:"path"`
	ResultCompressionThresholdBytes int    `toml:"result_compression_threshold_bytes"`
}

type S3Config struct {
	UploadEndpoint string `toml:"upload_endpoint"`
	Endpoint       string `toml:"endpoint"`
	AccessKey      string `toml:"access_key"`
	SecretKey      string `toml:"secret_key"`
	Bucket         string `toml:"bucket"`
	Region         string `toml:"region"`
	URLExpireDays  int    `toml:"url_expire_days"` // 预签名 URL 有效期（天）
}

type ASRConfig struct {
	APIKey      string `toml:"api_key"`
	APIURL      string `toml:"api_url"` // API 基础地址，包含 /api/v1
	CallbackURL string `toml:"callback_url"`
	Model       string `toml:"model"`
}

type LLMConfig struct {
	Enabled              bool    `toml:"enabled"`
	APIURL               string  `toml:"api_url"`
	APIKey               string  `toml:"api_key"`
	Model                string  `toml:"model"`
	MeetingSummaryPrompt string  `toml:"meeting_summary_prompt"`
	Temperature          float64 `toml:"temperature"`
}

type LoggerConfig struct {
	Level      string `toml:"level"`
	Format     string `toml:"format"`
	Path       string `toml:"path"`     // 日志文件路径（为空则仅输出到 stderr）
	MaxSize    int    `toml:"max_size"` // 单个日志文件最大大小（MB），默认 100
	MaxBackups int    `toml:"max_backups"`
	MaxAge     int    `toml:"max_age"` // 旧日志文件保留天数，默认 7
	Compress   bool   `toml:"compress"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var cfg Config
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	if cfg.S3.UploadEndpoint != "" {
		endpoint, err := url.Parse(cfg.S3.UploadEndpoint)
		if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" ||
			endpoint.User != nil || endpoint.ForceQuery || endpoint.RawQuery != "" ||
			endpoint.Fragment != "" || (endpoint.Path != "" && endpoint.Path != "/") ||
			strings.ContainsAny(endpoint.Host, "*;") {
			return nil, fmt.Errorf("s3.upload_endpoint must be an HTTPS origin")
		}
		cfg.S3.UploadEndpoint = "https://" + endpoint.Host
	}

	if cfg.DB.ResultCompressionThresholdBytes < -1 {
		return nil, fmt.Errorf("database.result_compression_threshold_bytes must be -1 or nonnegative")
	}
	setDefaults(&cfg)
	return &cfg, nil
}

func setDefaults(cfg *Config) {
	if cfg.Server.Port == "" {
		cfg.Server.Port = "8080"
	}
	if cfg.DB.Path == "" {
		cfg.DB.Path = "vrec.db"
	}
	if cfg.DB.ResultCompressionThresholdBytes == 0 {
		cfg.DB.ResultCompressionThresholdBytes = DefaultResultCompressionThresholdBytes
	}
	if cfg.S3.Bucket == "" {
		cfg.S3.Bucket = "vrec"
	}
	if cfg.S3.URLExpireDays == 0 {
		cfg.S3.URLExpireDays = 3
	}
	if cfg.Logger.Level == "" {
		cfg.Logger.Level = "info"
	}
	if cfg.Logger.Format == "" {
		cfg.Logger.Format = "json"
	}
	if cfg.Logger.MaxSize == 0 {
		cfg.Logger.MaxSize = 100
	}
	if cfg.Logger.MaxBackups == 0 {
		cfg.Logger.MaxBackups = 30
	}
	if cfg.Logger.MaxAge == 0 {
		cfg.Logger.MaxAge = 7
	}
	if cfg.ASR.Model == "" {
		cfg.ASR.Model = "fun-asr"
	}
	if cfg.LLM.Temperature == 0 {
		cfg.LLM.Temperature = 0.7
	}
}
