package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"

	"go.uber.org/zap"
)

func TestAudioProbeReadsWAVWithoutCLI(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	const pcmSize = 16000 * 2
	data := make([]byte, 44+pcmSize)
	copy(data, "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1)
	binary.LittleEndian.PutUint16(data[22:], 1)
	binary.LittleEndian.PutUint32(data[24:], 16000)
	binary.LittleEndian.PutUint32(data[28:], pcmSize)
	binary.LittleEndian.PutUint16(data[32:], 2)
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], pcmSize)

	audio := NewAudioService(zap.NewNop())
	info, err := audio.ParseFromReader(context.Background(), bytes.NewReader(data), "probe.wav")
	if err != nil {
		t.Fatal(err)
	}
	if info.Duration != 1 || info.SampleRate != 16000 || info.Channels != 1 ||
		info.Codec != "pcm_s16le" || info.Format != "wav" || info.Size != int64(len(data)) {
		t.Fatalf("unexpected WAV metadata: %+v", info)
	}
}
