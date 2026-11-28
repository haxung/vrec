package service

import (
	"bytes"
	"errors"
	"net/netip"
	"strings"
	"testing"
)

func TestPublicAddress(t *testing.T) {
	for _, tc := range []struct {
		address string
		public  bool
	}{
		{"8.8.8.8", true},
		{"2606:4700:4700::1111", true},
		{"127.0.0.1", false},
		{"10.1.2.3", false},
		{"169.254.1.1", false},
		{"100.64.1.1", false},
		{"::ffff:127.0.0.1", false},
		{"fc00::1", false},
		{"fe80::1", false},
		{"64:ff9b::1", false},
	} {
		t.Run(tc.address, func(t *testing.T) {
			if got := publicAddress(netip.MustParseAddr(tc.address)); got != tc.public {
				t.Errorf("publicAddress = %t, want %t", got, tc.public)
			}
		})
	}
}

func TestCopyLimitedAudio(t *testing.T) {
	for _, tc := range []struct {
		input     string
		want      string
		oversized bool
	}{
		{"ab", "ab", false},
		{"abc", "abc", false},
		{"abcd", "abc", true},
	} {
		t.Run(tc.input, func(t *testing.T) {
			var dst bytes.Buffer
			n, err := copyLimitedAudio(&dst, strings.NewReader(tc.input), 3)
			if (tc.oversized && !errors.Is(err, ErrAudioSizeLimit)) || (!tc.oversized && err != nil) {
				t.Fatalf("unexpected copy error: %v", err)
			}
			if dst.String() != tc.want || n != int64(len(tc.want)) {
				t.Errorf("copied %d bytes (%q), want %q", n, dst.String(), tc.want)
			}
		})
	}
}
