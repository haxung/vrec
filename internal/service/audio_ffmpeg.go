package service

/*
#cgo pkg-config: libavformat libavcodec libavutil
#include <stdatomic.h>
#include <stdlib.h>
#include <libavformat/avformat.h>
#include <libavcodec/avcodec.h>

typedef struct {
	atomic_int canceled;
	int64_t duration;
	int64_t bit_rate;
	int sample_rate;
	int channels;
	const char *format;
	const char *codec;
} audio_probe;

static audio_probe *new_audio_probe(void) {
	audio_probe *probe = calloc(1, sizeof(*probe));
	if (probe)
		atomic_init(&probe->canceled, 0);
	return probe;
}

static void cancel_audio_probe(audio_probe *probe) {
	atomic_store(&probe->canceled, 1);
}

static int probe_canceled(void *opaque) {
	audio_probe *probe = opaque;
	return atomic_load(&probe->canceled);
}

static int reject_secondary_io(AVFormatContext *ctx, AVIOContext **io,
                               const char *url, int flags, AVDictionary **options) {
	return AVERROR(EACCES);
}

static int read_audio_metadata(const char *path, audio_probe *probe) {
	AVIOInterruptCB interrupt = {.callback = probe_canceled, .opaque = probe};
	AVDictionary *options = NULL;
	AVIOContext *io = NULL;
	AVFormatContext *input = NULL;
	int err = av_dict_set(&options, "protocol_whitelist", "file", 0);
	if (err < 0)
		return err;
	err = avio_open2(&io, path, AVIO_FLAG_READ, &interrupt, &options);
	av_dict_free(&options);
	if (err < 0)
		return err;

	input = avformat_alloc_context();
	if (!input) {
		err = AVERROR(ENOMEM);
		goto done;
	}
	input->pb = io;
	input->flags |= AVFMT_FLAG_CUSTOM_IO;
	input->io_open = reject_secondary_io;
	input->interrupt_callback = interrupt;

	err = avformat_open_input(&input, path, NULL, NULL);
	if (err < 0)
		goto done;
	err = avformat_find_stream_info(input, NULL);
	if (err < 0)
		goto done;

	err = AVERROR_STREAM_NOT_FOUND;
	for (unsigned int i = 0; i < input->nb_streams; i++) {
		AVCodecParameters *audio = input->streams[i]->codecpar;
		if (audio->codec_type != AVMEDIA_TYPE_AUDIO)
			continue;
		probe->duration = input->duration > 0 ? input->duration / AV_TIME_BASE : 0;
		probe->bit_rate = input->bit_rate;
		probe->format = input->iformat->name;
		probe->sample_rate = audio->sample_rate;
		probe->channels = audio->ch_layout.nb_channels;
		probe->codec = avcodec_get_name(audio->codec_id);
		err = 0;
		break;
	}

done:
	avformat_close_input(&input);
	avio_closep(&io);
	return err;
}
*/
import "C"

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"
)

func probeAudio(ctx context.Context, path string) (*AudioInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	file, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !file.Mode().IsRegular() {
		return nil, fmt.Errorf("audio input must be a regular file")
	}

	probe := C.new_audio_probe()
	if probe == nil {
		return nil, fmt.Errorf("allocate FFmpeg audio probe")
	}
	defer C.free(unsafe.Pointer(probe))

	cancelFinished := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		C.cancel_audio_probe(probe)
		close(cancelFinished)
	})
	defer func() {
		if !stop() {
			<-cancelFinished
		}
	}()

	filename := C.CString(path)
	defer C.free(unsafe.Pointer(filename))
	code := C.read_audio_metadata(filename, probe)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if code < 0 {
		var message [C.AV_ERROR_MAX_STRING_SIZE]C.char
		C.av_strerror(code, &message[0], C.size_t(len(message)))
		return nil, fmt.Errorf("probe audio with FFmpeg: %s", C.GoString(&message[0]))
	}

	return &AudioInfo{
		Duration:   int64(probe.duration),
		BitRate:    int64(probe.bit_rate),
		Format:     C.GoString(probe.format),
		Size:       file.Size(),
		SampleRate: int64(probe.sample_rate),
		Channels:   int(probe.channels),
		Codec:      C.GoString(probe.codec),
	}, nil
}
