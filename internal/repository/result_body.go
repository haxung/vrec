package repository

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"

	"vrec/internal/config"
)

const maxResultBodyBytes = 1_000_000_000

func resultCompressionThreshold(configured []int) int {
	if len(configured) > 0 && configured[0] != 0 {
		return configured[0]
	}
	return config.DefaultResultCompressionThresholdBytes
}

func encodeResultBody(text string, threshold int) (any, error) {
	if threshold < 0 || len(text) <= threshold {
		return text, nil
	}
	if len(text) > maxResultBodyBytes {
		return nil, fmt.Errorf("result exceeds %d bytes", maxResultBodyBytes)
	}

	var buf bytes.Buffer
	writer, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		return nil, err
	}
	if _, err := io.WriteString(writer, text); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func decodeResultBody(body []byte) (string, error) {
	if !bytes.HasPrefix(body, []byte{0x1f, 0x8b, 0x08}) {
		return string(body), nil
	}
	reader, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("open compressed result: %w", err)
	}
	defer reader.Close()

	var decoded bytes.Buffer
	if _, err := decoded.ReadFrom(io.LimitReader(reader, maxResultBodyBytes+1)); err != nil {
		return "", fmt.Errorf("decompress result: %w", err)
	}
	if decoded.Len() > maxResultBodyBytes {
		return "", fmt.Errorf("decompressed result exceeds %d bytes", maxResultBodyBytes)
	}
	return decoded.String(), nil
}
