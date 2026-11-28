package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/zap"
	"vrec/internal/config"
)

type summaryTransport func(*http.Request) (*http.Response, error)

func (f summaryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestMeetingSummaryPromptSelection(t *testing.T) {
	for _, tc := range []struct {
		name   string
		config string
		want   string
	}{
		{name: "default", want: defaultMeetingSummaryPrompt},
		{name: "custom", config: "meeting_summary_prompt = '自定义会议纪要格式'", want: "自定义会议纪要格式"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			settings := "[llm]\nenabled = true\napi_url = 'https://llm.example/v1'\nmodel = 'demo'\n" + tc.config
			if err := os.WriteFile(path, []byte(settings), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			const transcript = "[00:01:09] 小林确认周五发出草稿。"
			llm := NewLLMService(&cfg.LLM, zap.NewNop())
			llm.httpClient.Transport = summaryTransport(func(req *http.Request) (*http.Response, error) {
				var payload struct {
					Messages []struct {
						Role    string
						Content string
					}
				}
				if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
					t.Fatal(err)
				}
				if len(payload.Messages) != 2 {
					t.Fatalf("expected system prompt and transcript, got %d messages", len(payload.Messages))
				}
				if system := payload.Messages[0]; system.Role != "system" || system.Content != tc.want {
					t.Fatalf("unexpected system message: %+v", system)
				}
				if user := payload.Messages[1]; user.Role != "user" || user.Content != transcript {
					t.Fatalf("unexpected transcript message: %+v", user)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"纪要"}}]}`))}, nil
			})
			got, err := llm.GenerateMeetingSummary(context.Background(), &GenerateSummaryRequest{Text: transcript})
			if err != nil || got != "纪要" {
				t.Fatalf("GenerateMeetingSummary() = %q, %v", got, err)
			}
		})
	}
}

func TestMeetingSummaryProviderErrorExcludesResponseBody(t *testing.T) {
	llm := NewLLMService(&config.LLMConfig{
		Enabled: true,
		APIURL:  "https://llm.example/v1",
		Model:   "demo",
	}, zap.NewNop())
	llm.httpClient.Transport = summaryTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Body:       io.NopCloser(strings.NewReader("synthetic private transcript")),
		}, nil
	})
	_, err := llm.GenerateMeetingSummary(context.Background(), &GenerateSummaryRequest{Text: "synthetic transcript"})
	if err == nil || err.Error() != "llm api returned HTTP 400" {
		t.Fatal("provider failure should report only the HTTP status")
	}
}
