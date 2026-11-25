//go:build integration

package service

import (
	"flag"
	"strings"
	"testing"

	"go.uber.org/zap"
	"vrec/internal/config"
)

const testTranscription = `{"transcripts":[{"sentences":[
	{"begin_time":1250,"end_time":4750,"speaker_id":0,"text":"小林确认周五发出草稿。"},
	{"begin_time":5000,"end_time":7000,"text":"随后安排评审。"}
]}]}`

var (
	llmAPIKey = flag.String("llm-api-key", "", "LLM API Key")
	llmAPIURL = flag.String("llm-api-url", "", "LLM API URL")
	llmModel  = flag.String("llm-model", "", "LLM Model Name")
)

func TestSubtitleGeneration(t *testing.T) {
	svc := &SubtitleService{}
	got, err := svc.generateSRTFromASR(testTranscription)
	want := "1\n00:00:01,250 --> 00:00:04,750\n小林确认周五发出草稿。\n\n2\n00:00:05,000 --> 00:00:07,000\n随后安排评审。\n\n"
	if err != nil || got != want {
		t.Fatalf("generateSRTFromASR() = %q, %v", got, err)
	}
}

func TestMeetingNoteGeneration(t *testing.T) {
	if *llmAPIKey == "" || *llmAPIURL == "" || *llmModel == "" {
		t.Skip("requires -llm-api-key, -llm-api-url and -llm-model")
	}

	cfg := config.LLMConfig{
		Enabled: true,
		APIURL:  *llmAPIURL,
		APIKey:  *llmAPIKey,
		Model:   *llmModel,
	}
	dialogue, err := FormatTranscriptionDialogue(testTranscription)
	if err != nil {
		t.Fatal(err)
	}
	llm := NewLLMService(&cfg, zap.NewNop())
	summary, err := llm.GenerateMeetingSummary(t.Context(), &GenerateSummaryRequest{Text: dialogue})
	if err != nil || strings.TrimSpace(summary) == "" {
		t.Fatalf("GenerateMeetingSummary() = %q, %v", summary, err)
	}
}

func TestParseDialogueWithSpeakers(t *testing.T) {
	got, err := FormatTranscriptionDialogue(testTranscription)
	want := "[00:00:01] 说话人0: 小林确认周五发出草稿。\n[00:00:05] 随后安排评审。"
	if err != nil || got != want {
		t.Fatalf("FormatTranscriptionDialogue() = %q, %v", got, err)
	}
}
