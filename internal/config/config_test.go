package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func TestConfigurationExamples(t *testing.T) {
	for _, name := range []string{"config.toml.example", "cmd/local/config.toml.example"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("..", "..", name)
			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			var schema Config
			if err := toml.NewDecoder(file).DisallowUnknownFields().Decode(&schema); err != nil {
				t.Fatalf("example contains unknown fields or invalid TOML: %T", err)
			}

			cfg, err := Load(path)
			if err != nil {
				t.Fatalf("example fails to load: %T", err)
			}
			if cfg.S3.AccessKey != "" || cfg.S3.SecretKey != "" || cfg.ASR.APIKey != "" || cfg.LLM.APIKey != "" {
				t.Fatal("example credentials must be blank")
			}
			if cfg.LLM.Enabled {
				t.Fatal("example must start with optional LLM disabled")
			}
		})
	}
}
