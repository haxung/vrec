package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"

	"go.uber.org/zap"
)

type AudioService struct {
	logger *zap.Logger
}

func NewAudioService(logger *zap.Logger) *AudioService {
	return &AudioService{logger: logger}
}

const (
	MaxAudioSizeBytes   = 1 << 30     // 1GB
	MaxAudioDurationSec = 6 * 60 * 60 // 6 hours
)

var ErrAudioSizeLimit = errors.New("audio file exceeds size limit")

type AudioInfo struct {
	Duration   int64  `json:"duration"`    // 时长（秒）
	SampleRate int64  `json:"sample_rate"` // 采样率 Hz
	Format     string `json:"format"`
	BitRate    int64  `json:"bit_rate"` // 比特率 bps
	Size       int64  `json:"size"`
	Channels   int    `json:"channels"`
	Codec      string `json:"codec"`
}

func (s *AudioService) ParseFromReader(ctx context.Context, reader io.Reader, filename string) (*AudioInfo, error) {
	tmpDir := os.TempDir()
	tmpFile, err := os.CreateTemp(tmpDir, "audio-*_"+filepath.Base(filename))
	if err != nil {
		return nil, fmt.Errorf("create temp file failed: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if _, err := io.Copy(tmpFile, reader); err != nil {
		tmpFile.Close()
		return nil, fmt.Errorf("write temp file failed: %w", err)
	}
	tmpFile.Close()

	return s.probeFile(ctx, tmpPath)
}

func (s *AudioService) ParseFromURL(ctx context.Context, urlStr string) (*AudioInfo, io.ReadCloser, error) {
	if !isHTTPURL(urlStr) {
		return nil, nil, errors.New("invalid audio URL")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return nil, nil, errors.New("could not create audio download request")
	}

	resp, err := remoteAudioClient.Do(req)
	if err != nil {
		return nil, nil, errors.New("audio download request failed")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("fetch url failed: status %d", resp.StatusCode)
	}

	if resp.ContentLength > MaxAudioSizeBytes {
		return nil, nil, ErrAudioSizeLimit
	}
	tmpFile, err := os.CreateTemp("", "audio-*")
	if err != nil {
		return nil, nil, fmt.Errorf("create temp file failed: %w", err)
	}
	reader := &temporaryAudio{File: tmpFile}
	if _, err := copyLimitedAudio(tmpFile, resp.Body, MaxAudioSizeBytes); err != nil {
		reader.Close()
		return nil, nil, fmt.Errorf("write temp file failed: %w", err)
	}
	info, err := s.probeFile(ctx, tmpFile.Name())
	if err != nil {
		reader.Close()
		return nil, nil, err
	}
	if _, err := tmpFile.Seek(0, io.SeekStart); err != nil {
		reader.Close()
		return nil, nil, fmt.Errorf("rewind temporary audio: %w", err)
	}
	return info, reader, nil
}

type temporaryAudio struct {
	*os.File
}

func (a *temporaryAudio) Close() error {
	closeErr := a.File.Close()
	removeErr := os.Remove(a.Name())
	if closeErr != nil {
		return closeErr
	}
	return removeErr
}

func (s *AudioService) ProbeFile(ctx context.Context, path string) (*AudioInfo, error) {
	return s.probeFile(ctx, path)
}

func (s *AudioService) probeFile(ctx context.Context, path string) (*AudioInfo, error) {
	info, err := probeAudio(ctx, path)
	if err != nil {
		return nil, err
	}

	s.logger.Info("audio probed",
		zap.String("path", path),
		zap.Int64("duration", info.Duration),
		zap.Int64("sample_rate", info.SampleRate),
		zap.String("format", info.Format),
	)

	return info, nil
}

func (s *AudioService) ValidateAudio(info *AudioInfo) error {
	if info.Size > MaxAudioSizeBytes {
		return fmt.Errorf("audio size %d bytes exceeds limit %d bytes", info.Size, MaxAudioSizeBytes)
	}
	if info.Duration > MaxAudioDurationSec {
		return fmt.Errorf("audio duration %d seconds exceeds limit %d seconds", info.Duration, MaxAudioDurationSec)
	}
	return nil
}

func copyLimitedAudio(dst io.Writer, src io.Reader, limit int64) (int64, error) {
	n, err := io.CopyN(dst, src, limit)
	if err == io.EOF {
		return n, nil
	}
	if err != nil {
		return n, err
	}
	more, err := io.CopyN(io.Discard, src, 1)
	if more > 0 {
		return n, ErrAudioSizeLimit
	}
	if err == io.EOF {
		err = nil
	}
	return n, err
}

func isHTTPURL(urlStr string) bool {
	u, err := url.Parse(urlStr)
	if err != nil {
		return false
	}
	return u.Hostname() != "" && u.User == nil && (u.Scheme == "http" || u.Scheme == "https")
}
