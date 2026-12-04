//go:build cgo

package host

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"
)

func TestDarwinInteractiveDesktopVideo(t *testing.T) {
	if os.Getenv("BOTORA_MACOS_DESKTOP_E2E") != "1" {
		t.Skip("set BOTORA_MACOS_DESKTOP_E2E=1 in an interactive macOS session with Screen Recording permission")
	}
	duration := 8 * time.Second
	if setting := os.Getenv("BOTORA_MACOS_DESKTOP_MEASURE_DURATION"); setting != "" {
		var err error
		duration, err = time.ParseDuration(setting)
		if err != nil || duration < time.Second {
			t.Fatalf("invalid measurement duration %q", setting)
		}
	}
	for quality, name := range []string{"1080p60", "1080p30"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), duration+15*time.Second)
			defer cancel()
			start := time.Now()
			video, err := OpenDesktopVideo(ctx, quality)
			if err != nil {
				t.Fatal(err)
			}
			defer video.Close()
			unit, err := video.Next()
			if err != nil {
				t.Fatal(err)
			}
			for _, nalu := range []byte{5, 7, 8, 9} {
				if !hasDarwinVideoNALU(unit, nalu) {
					t.Fatalf("initial access unit lacks NAL unit type %d", nalu)
				}
			}
			t.Logf("%s, Quartz bounds %s, first H.264 access unit after %s", video.Encoder, video.Bounds, time.Since(start))
			profile := desktopVideoProfiles[quality]
			if !video.SetBitrate(profile.Bitrate * 3 / 4) {
				t.Fatal("VideoToolbox rejected bitrate reduction")
			}
			start = time.Now()
			video.RequestKeyframe()
			frames, encodedBytes := 0, 0
			var keyframeDelay time.Duration
			for time.Since(start) < duration {
				unit, err := video.Next()
				if err != nil {
					t.Fatal(err)
				}
				frames++
				encodedBytes += len(unit)
				if keyframeDelay == 0 && hasDarwinVideoNALU(unit, 5) {
					keyframeDelay = time.Since(start)
				}
			}
			if keyframeDelay == 0 {
				t.Fatal("no IDR frame after keyframe request")
			}
			elapsed := time.Since(start).Seconds()
			t.Logf("first IDR after keyframe request: %s", keyframeDelay)
			t.Logf("%d access units in %.2fs, %.2f FPS, %.0f kb/s H.264 payload", frames, elapsed, float64(frames)/elapsed, float64(encodedBytes*8)/1000/elapsed)
		})
	}
}

func hasDarwinVideoNALU(unit []byte, naluType byte) bool {
	startCode := []byte{0, 0, 1}
	for {
		index := bytes.Index(unit, startCode)
		if index == -1 || index+len(startCode) == len(unit) {
			return false
		}
		unit = unit[index+len(startCode):]
		if unit[0]&0x1f == naluType {
			return true
		}
		unit = unit[1:]
	}
}
