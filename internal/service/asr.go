package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"vrec/internal/config"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

const defaultASRAPIURL = "https://dashscope.aliyuncs.com/api/v1"

type ASRService struct {
	cfg        *config.ASRConfig
	apiURL     string
	logger     *zap.Logger
	httpClient *http.Client
}

func NewASRService(cfg *config.ASRConfig, logger *zap.Logger) *ASRService {
	apiURL := strings.TrimRight(cfg.APIURL, "/")
	if apiURL == "" {
		apiURL = defaultASRAPIURL
	}
	return &ASRService{
		apiURL: apiURL,
		cfg:    cfg,
		logger: logger,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

type TranscribeRequest struct {
	AudioURL    string
	CallbackURL string
	OrderNo     uuid.UUID

	ChannelID         []int // 音轨索引，从0开始，默认 [0]
	SpeakerCount      int   // 说话人数量参考值，范围2-100
	LanguageHints     []string
	SpecialWordFilter bool
	VocabularyID      string
}

type asrSubmitHTTPError struct {
	status int
	body   string
}

func (e *asrSubmitHTTPError) Error() string {
	return fmt.Sprintf("submit failed, status: %d, body: %s", e.status, e.body)
}

type TranscribeResponse struct {
	TaskID string `json:"task_id"`
	Status string `json:"task_status"`
}

type asrDiagnostic struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

var asrDiagnosticURL = regexp.MustCompile(`(?i)https?://[^\s<>"']+`)

func (d asrDiagnostic) fields(scope string) []zap.Field {
	return []zap.Field{
		zap.String(scope+"_code", d.Code),
		zap.String(scope+"_message", asrDiagnosticURL.ReplaceAllString(d.Message, "[redacted URL]")),
	}
}

type taskStatusResponse struct {
	asrDiagnostic
	RequestID string `json:"request_id"`
	Output    struct {
		asrDiagnostic
		TaskStatus string `json:"task_status"`
		Results    []struct {
			asrDiagnostic
			TranscriptionURL string `json:"transcription_url"`
			SubtaskStatus    string `json:"subtask_status"`
		} `json:"results"`
	} `json:"output"`
}

const (
	TaskStatusSUCCEEDED = "SUCCEEDED"
	TaskStatusFAILED    = "FAILED"
	TaskStatusCANCELED  = "CANCELED"
)

func (s *ASRService) Transcribe(ctx context.Context, req *TranscribeRequest) (*TranscribeResponse, error) {
	submitURL := s.apiURL + "/services/audio/asr/transcription"
	qwen := strings.HasPrefix(s.cfg.Model, "qwen-audio-")
	input := map[string]any{"file_urls": []string{req.AudioURL}}
	parameters := map[string]any{}
	if !qwen {
		parameters["diarization_enabled"] = true
	}

	payload := map[string]any{
		"model":      s.cfg.Model,
		"input":      input,
		"parameters": parameters,
	}

	if req.CallbackURL != "" {
		payload["callback_url"] = req.CallbackURL
	}
	if len(req.ChannelID) > 0 {
		parameters["channel_id"] = req.ChannelID
	}
	if !qwen && req.SpeakerCount >= 2 && req.SpeakerCount <= 100 {
		parameters["speaker_count"] = req.SpeakerCount
	}
	if len(req.LanguageHints) > 0 {
		parameters["language_hints"] = req.LanguageHints
	}
	if req.SpecialWordFilter {
		if qwen {
			parameters["special_word_filter"] = `{"system_reserved_filter":true}`
		} else {
			parameters["special_word_filter"] = true
		}
	}
	if req.VocabularyID != "" {
		if qwen {
			parameters["vocabulary_id"] = req.VocabularyID
		} else {
			input["vocabulary_id"] = req.VocabularyID
		}
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal payload failed: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, submitURL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request failed: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+s.cfg.APIKey)
	httpReq.Header.Set("X-DashScope-Async", "enable")

	resp, err := s.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("submit transcription failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response failed: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, &asrSubmitHTTPError{status: resp.StatusCode, body: string(respBody)}
	}

	var result struct {
		Output struct {
			TaskID     string `json:"task_id"`
			TaskStatus string `json:"task_status"`
		} `json:"output"`
		RequestId string `json:"request_id"`
	}

	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("parse response failed: %w", err)
	}

	if result.Output.TaskID == "" {
		return nil, fmt.Errorf("ASR submission returned no task ID")
	}
	s.logger.Info("asr task submitted",
		zap.String("request_id", result.RequestId),
		zap.String("task_id", result.Output.TaskID),
		zap.String("status", result.Output.TaskStatus),
		zap.String("order_no", req.OrderNo.String()),
	)

	return &TranscribeResponse{
		TaskID: result.Output.TaskID,
		Status: result.Output.TaskStatus,
	}, nil
}

func (s *ASRService) GetStatus(ctx context.Context, taskID string) (string, string, error) {
	queryURL := s.apiURL + "/tasks/" + url.PathEscape(taskID)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, queryURL, nil)
	if err != nil {
		return "", "", fmt.Errorf("create request failed: %w", err)
	}

	httpReq.Header.Set("Authorization", "Bearer "+s.cfg.APIKey)

	resp, err := s.httpClient.Do(httpReq)
	if err != nil {
		return "", "", fmt.Errorf("query task failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", "", fmt.Errorf("read response failed: %w", err)
	}

	var result taskStatusResponse
	if resp.StatusCode != http.StatusOK {
		if json.Unmarshal(respBody, &result) == nil {
			fields := append(result.fields("response"), result.Output.fields("task")...)
			s.logger.Warn("ASR task query rejected", append(fields,
				zap.Int("http_status", resp.StatusCode), zap.String("task_id", taskID),
				zap.String("asr_request_id", result.RequestID))...)
		}
		return "", "", fmt.Errorf("ASR task query returned HTTP %d", resp.StatusCode)
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return "", "", fmt.Errorf("parse response failed: %w", err)
	}

	var resultURL string
	var subtaskStatus string
	details := append(result.fields("response"), result.Output.fields("task")...)
	if len(result.Output.Results) > 0 {
		subtask := result.Output.Results[0]
		subtaskStatus = subtask.SubtaskStatus
		details = append(details, subtask.fields("subtask")...)
		resultURL = subtask.TranscriptionURL
	}

	if subtaskStatus == TaskStatusFAILED || result.Output.TaskStatus == TaskStatusFAILED ||
		result.Output.TaskStatus == TaskStatusCANCELED || result.Output.TaskStatus == "" ||
		(result.Output.TaskStatus == TaskStatusSUCCEEDED && resultURL == "") {
		s.logger.Warn("ASR task query returned failure or incomplete result", append(details,
			zap.String("task_id", taskID), zap.String("asr_request_id", result.RequestID),
			zap.String("model", s.cfg.Model), zap.String("task_status", result.Output.TaskStatus),
			zap.String("subtask_status", subtaskStatus), zap.Int("result_count", len(result.Output.Results)))...)
	}
	if subtaskStatus == TaskStatusFAILED {
		return TaskStatusFAILED, "", nil
	}
	if result.Output.TaskStatus == "" {
		return "", "", fmt.Errorf("ASR task %s returned no task status", taskID)
	}
	if result.Output.TaskStatus == TaskStatusSUCCEEDED && resultURL == "" {
		return "", "", fmt.Errorf("successful ASR task %s returned no transcription URL", taskID)
	}
	return result.Output.TaskStatus, resultURL, nil
}

func (s *ASRService) CancelTask(ctx context.Context, taskID string) error {
	cancelURL := s.apiURL + "/tasks/" + url.PathEscape(taskID) + "/cancel"

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, cancelURL, nil)
	if err != nil {
		return fmt.Errorf("create request failed: %w", err)
	}

	httpReq.Header.Set("Authorization", "Bearer "+s.cfg.APIKey)

	resp, err := s.httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("cancel task failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("cancel failed, status: %d, body: %s", resp.StatusCode, string(respBody))
	}

	return nil
}

func (s *ASRService) GetCallbackURL() string {
	return s.cfg.CallbackURL
}
