package model

import (
	"time"

	"github.com/google/uuid"
)

type OrderStatus string

const (
	OrderStatusPending    OrderStatus = "pending"
	OrderStatusProcessing OrderStatus = "processing"
	OrderStatusSuccess    OrderStatus = "success"
	OrderStatusFailed     OrderStatus = "failed"
	OrderStatusCanceled   OrderStatus = "canceled"
	OrderStatusExpired    OrderStatus = "expired"
)

type OrderSource string

const (
	OrderSourceLocal  OrderSource = "local"
	OrderSourceRemote OrderSource = "remote"
	OrderSourceStream OrderSource = "stream"
)

type Order struct {
	OwnerID     *int64      `json:"-"`
	ID          int64       `json:"id"`
	OrderNo     uuid.UUID   `json:"order_no"`
	Status      OrderStatus `json:"status"`
	TaskID      string      `json:"task_id,omitempty"`
	CallbackURL string      `json:"callback_url,omitempty"`

	OriginalURL string      `json:"original_url"`
	Source      OrderSource `json:"source"`

	AudioDuration int64  `json:"audio_duration"`
	AudioFormat   string `json:"audio_format"`
	SampleRate    int64  `json:"sample_rate"`
	Channels      int    `json:"channels"`
	BitRate       int64  `json:"bit_rate"`
	Codec         string `json:"codec"`

	S3Key       string     `json:"s3_key"`
	S3URL       string     `json:"s3_url"`
	S3ExpiresAt *time.Time `json:"s3_expires_at,omitempty"`

	NeedSubtitle    bool `json:"need_subtitle,omitempty"`
	NeedMeetingNote bool `json:"need_meeting_note,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type TranscriptionResult struct {
	ID      int64     `json:"id"`
	OrderNo uuid.UUID `json:"order_no"`
	// Deprecated: Legacy S3 reads only.
	ResultS3Key string `json:"result_s3_key,omitempty"`
	ResultText  string `json:"result_text"`
	// Deprecated: Legacy S3 reads only.
	SubtitleS3Key string    `json:"subtitle_s3_key,omitempty"`
	SubtitleText  *string   `json:"-"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type TranscriptionResponse struct {
	FileURL     string          `json:"file_url"`
	Properties  AudioProperties `json:"properties"`
	Transcripts []Transcript    `json:"transcripts"`
}

type AudioProperties struct {
	AudioFormat                  string `json:"audio_format"`
	Channels                     []int  `json:"channels"`
	OriginalSamplingRate         int64  `json:"original_sampling_rate"`
	OriginalDurationMilliseconds int64  `json:"original_duration_in_milliseconds"`
}

type Transcript struct {
	ChannelID                   int        `json:"channel_id"`
	ContentDurationMilliseconds int64      `json:"content_duration_in_milliseconds"`
	Text                        string     `json:"text"`
	Sentences                   []Sentence `json:"sentences"`
}

type Sentence struct {
	BeginTime   int64  `json:"begin_time"`
	EndTime     int64  `json:"end_time"`
	Text        string `json:"text"`
	SentenceID  int64  `json:"sentence_id"`
	SpeakerID   *int64 `json:"speaker_id,omitempty"`
	Words       []Word `json:"words,omitempty"`
	Punctuation string `json:"punctuation,omitempty"`
}

type Word struct {
	BeginTime   int64  `json:"begin_time"`
	EndTime     int64  `json:"end_time"`
	Text        string `json:"text"`
	Punctuation string `json:"punctuation,omitempty"`
}

type MeetingSummary struct {
	ID      int64     `json:"id"`
	OrderNo uuid.UUID `json:"order_no"`
	// Deprecated: Legacy S3 reads only.
	SummaryS3Key string    `json:"summary_s3_key,omitempty"`
	SummaryText  string    `json:"summary_text"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}
