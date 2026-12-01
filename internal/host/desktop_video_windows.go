//go:build windows

package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

func openDesktopVideoInput(ctx context.Context, profile desktopVideoProfile) (desktopVideoInput, error) {
	output, err := findDXGIPrimaryOutput(ctx)
	if err != nil {
		return desktopVideoInput{}, err
	}
	defer output.close()

	// The lavfi demuxer uses D3D11's default hardware adapter. Use the
	// native reader to select the correct device on hybrid-GPU systems
	// where the primary display is attached to a different adapter.
	if output.adapterIndex != 0 || output.rotation > dxgiRotationIdentity {
		return openDXGIVideoReader(ctx, profile, output)
	}
	lavfi := desktopVideoInput{
		Args:           []string{"-threads", "1", "-f", "lavfi", "-i", fmt.Sprintf("ddagrab=output_idx=%d:framerate=%d:draw_mouse=0:dup_frames=1", output.outputIndex, profile.FPS)},
		HardwareFrames: true,
		Bounds:         output.bounds,
	}
	// At 1080p60, pace acquisition on the native reader's monotonic clock.
	// FFmpeg's DXGI source can alternate between bursts and missed deadlines.
	if profile.FPS == 60 && output.bounds.Dx() <= profile.Width && output.bounds.Dy() <= profile.Height {
		if input, err := openDXGIVideoReader(ctx, profile, output); err == nil {
			input.Fallback = func() (desktopVideoInput, error) { return lavfi, nil }
			return input, nil
		}
		return lavfi, nil
	}
	lavfi.Fallback = func() (desktopVideoInput, error) {
		next, err := findDXGIPrimaryOutput(ctx)
		if err != nil {
			return desktopVideoInput{}, err
		}
		defer next.close()
		return openDXGIVideoReader(ctx, profile, next)
	}
	return lavfi, nil
}

type dxgiVideoReader struct {
	ctx       context.Context
	cancel    context.CancelFunc
	mu        sync.Mutex
	source    *dxgiCapture
	pixels    []byte
	offset    int
	interval  time.Duration
	nextFrame time.Time
}

func openDXGIVideoReader(ctx context.Context, profile desktopVideoProfile, output dxgiPrimaryOutput) (desktopVideoInput, error) {
	width, height := output.bounds.Dx(), output.bounds.Dy()
	if width <= 0 || height <= 0 || int64(width)*int64(height) > 33_554_432 {
		return desktopVideoInput{}, errors.New("DXGI 桌面分辨率超出采集范围")
	}
	source, err := openDXGICapture(output)
	if err != nil {
		return desktopVideoInput{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	fps := max(1, min(profile.FPS, 60))
	reader := &dxgiVideoReader{
		ctx:      ctx,
		cancel:   cancel,
		source:   source,
		pixels:   make([]byte, width*height*4),
		offset:   width * height * 4,
		interval: time.Second / time.Duration(fps),
	}
	return desktopVideoInput{
		Args:   []string{"-threads", "1", "-f", "rawvideo", "-pixel_format", "bgra", "-video_size", fmt.Sprintf("%dx%d", width, height), "-framerate", fmt.Sprint(fps), "-i", "pipe:0"},
		Bounds: output.bounds,
		Reader: reader,
		Close:  reader.close,
	}, nil
}

func (r *dxgiVideoReader) close() {
	r.cancel()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.source != nil {
		r.source.close()
		r.source = nil
		r.pixels = nil
	}
}

func (r *dxgiVideoReader) capture() error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if delay := time.Until(r.nextFrame); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-r.ctx.Done():
			return r.ctx.Err()
		case <-timer.C:
		}
	}
	initial := r.nextFrame.IsZero()
	now := time.Now()
	for {
		timeout := uint32(1)
		if initial {
			timeout = 20
		}
		changed, err := r.source.capture(r.pixels, timeout, initial)
		if err != nil {
			return err
		}
		if changed || !initial {
			r.nextFrame = r.nextFrame.Add(r.interval)
			if !r.nextFrame.After(now) {
				r.nextFrame = now.Add(r.interval)
			}
			r.offset = 0
			return nil
		}
		if err := r.ctx.Err(); err != nil {
			return err
		}
	}
}

func (r *dxgiVideoReader) Read(dst []byte) (int, error) {
	if len(dst) == 0 {
		return 0, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.offset >= len(r.pixels) {
		if err := r.capture(); err != nil {
			return 0, err
		}
	}
	n := copy(dst, r.pixels[r.offset:])
	r.offset += n
	return n, nil
}

// WriteTo allows os/exec to hand a complete BGRA frame directly to its
// stdin pipe without copying it through io.Copy's intermediate buffer.
func (r *dxgiVideoReader) WriteTo(w io.Writer) (int64, error) {
	var total int64
	for {
		r.mu.Lock()
		if r.offset >= len(r.pixels) {
			if err := r.capture(); err != nil {
				r.mu.Unlock()
				return total, err
			}
		}
		frame := r.pixels[r.offset:]
		r.offset = len(r.pixels)
		r.mu.Unlock()

		n, err := w.Write(frame)
		total += int64(n)
		if err != nil {
			return total, err
		}
		if n != len(frame) {
			return total, io.ErrShortWrite
		}
	}
}
