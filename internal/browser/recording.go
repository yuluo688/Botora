package browser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"botora/internal/limits"
	"botora/internal/platform"
	"github.com/chromedp/cdproto/cdp"
	cdpIO "github.com/chromedp/cdproto/io"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

const (
	DefaultRecordingWidth     = 1280
	DefaultRecordingHeight    = 720
	DefaultRecordingFrameRate = 24
)

// RecordingOptions configures native browser screen recording.
type RecordingOptions struct {
	MaxWidth  int
	MaxHeight int
	FrameRate int
}

// RecordingStatus describes an active recording session.
type RecordingStatus struct {
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	FrameRate int    `json:"frame_rate"`
	SourceURL string `json:"source_url"`
}

// RecordingResult contains metadata and either disk-backed TempPath (preferred) or small Data bytes.
type RecordingResult struct {
	Data      []byte
	TempPath  string
	Size      int64
	MIMEType  string
	SourceURL string
	Width     int
	Height    int
	Duration  time.Duration
}

// Open opens the recorded MP4 video as a readable stream (backed by TempPath when streamed to disk).
func (r RecordingResult) Open() (io.ReadSeekCloser, int64, error) {
	if r.TempPath != "" {
		f, err := os.Open(r.TempPath)
		if err != nil {
			return nil, 0, err
		}
		info, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return nil, 0, err
		}
		return f, info.Size(), nil
	}
	return nopSeekCloser{bytes.NewReader(r.Data)}, int64(len(r.Data)), nil
}

// Cleanup deletes any temporary disk recording file created during streaming.
func (r *RecordingResult) Cleanup() {
	if r != nil && r.TempPath != "" {
		_ = os.Remove(r.TempPath)
		r.TempPath = ""
	}
}

type nopSeekCloser struct{ *bytes.Reader }

func (nopSeekCloser) Close() error { return nil }

type screenRecording struct {
	startedAt time.Time
	stream    cdpIO.StreamHandle
	width     int
	height    int
	frameRate int
	sourceURL string
}

func normalizeRecordingOptions(opts RecordingOptions) (RecordingOptions, error) {
	if opts.MaxWidth == 0 {
		opts.MaxWidth = DefaultRecordingWidth
	}
	if opts.MaxHeight == 0 {
		opts.MaxHeight = DefaultRecordingHeight
	}
	if opts.FrameRate == 0 {
		opts.FrameRate = DefaultRecordingFrameRate
	}
	if opts.MaxWidth < 320 || opts.MaxWidth > PublicWidth {
		return RecordingOptions{}, fmt.Errorf("录屏宽度必须在 320 到 %d 之间", PublicWidth)
	}
	if opts.MaxHeight < 240 || opts.MaxHeight > PublicHeight {
		return RecordingOptions{}, fmt.Errorf("录屏高度必须在 240 到 %d 之间", PublicHeight)
	}
	if opts.FrameRate < 5 || opts.FrameRate > 30 {
		return RecordingOptions{}, errors.New("录屏帧率必须在 5 到 30 之间")
	}
	return opts, nil
}

func translateRecordingStartError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.Contains(msg, "wasn't found") || strings.Contains(msg, "-32601") {
		return errors.New("当前浏览器内核版本不支持原生录屏，请升级 Chrome 或 Chromium 至 153 及以上版本")
	}
	return fmt.Errorf("无法启动浏览器录屏：%w", err)
}

func isValidMP4Header(data []byte) bool {
	return len(data) >= 12 && bytes.Equal(data[4:8], []byte("ftyp"))
}

// IsRecording reports whether this Page currently has an active recording.
func (p *Page) IsRecording() bool {
	if p == nil {
		return false
	}
	p.recordingMu.Lock()
	defer p.recordingMu.Unlock()
	return p.recording != nil
}

// StartRecording starts native Chromium MP4 screen recording for this Page.
func (p *Page) StartRecording(ctx context.Context, opts RecordingOptions) (RecordingStatus, error) {
	if p == nil {
		return RecordingStatus{}, errors.New("请先打开 Bot 浏览器")
	}
	normalized, err := normalizeRecordingOptions(opts)
	if err != nil {
		return RecordingStatus{}, err
	}
	if p.cast.Load() != nil {
		return RecordingStatus{}, errors.New("当前页面正在人工接管串流中，无法同时录屏")
	}
	p.recordingMu.Lock()
	if p.recording != nil {
		p.recordingMu.Unlock()
		return RecordingStatus{}, errors.New("当前页面已在录屏中，请先停止当前录屏")
	}
	p.recordingAborted = ""
	p.recordingMu.Unlock()

	if p.native {
		if err := p.ActivateWorkspace(ctx); err != nil {
			return RecordingStatus{}, fmt.Errorf("无法激活浏览器画面进行录屏：%w", err)
		}
	}
	startRes, err := pageRun(ctx, p, 5*time.Second, cdpCall(page.StartScreenRecording, page.StartScreenRecordingParams{
		MaxWidth:    int64(normalized.MaxWidth),
		MaxHeight:   int64(normalized.MaxHeight),
		FrameRate:   int64(normalized.FrameRate),
		CaptureArea: page.StartScreenRecordingCaptureAreaTarget,
	}))
	if err != nil {
		return RecordingStatus{}, translateRecordingStartError(err)
	}
	sourceURL := workspaceDisplayURL(p.ManualState().URL)
	p.recordingMu.Lock()
	if p.recording != nil {
		p.recordingMu.Unlock()
		return RecordingStatus{}, errors.New("当前页面已在录屏中，请先停止当前录屏")
	}
	p.recording = &screenRecording{
		startedAt: time.Now(),
		stream:    startRes.Stream,
		width:     normalized.MaxWidth,
		height:    normalized.MaxHeight,
		frameRate: normalized.FrameRate,
		sourceURL: sourceURL,
	}
	p.recordingMu.Unlock()
	return RecordingStatus{
		Width:     normalized.MaxWidth,
		Height:    normalized.MaxHeight,
		FrameRate: normalized.FrameRate,
		SourceURL: sourceURL,
	}, nil
}

// StopRecording stops the active recording and streams MP4 video to a temp file using the default limit.
func (p *Page) StopRecording(ctx context.Context) (RecordingResult, error) {
	return p.StopRecordingWithLimit(ctx, limits.Default().BrowserRecordingMaxBytes)
}

// StopRecordingWithLimit stops the active recording and streams MP4 chunks to a disk temp file bounded by maxBytes.
func (p *Page) StopRecordingWithLimit(ctx context.Context, maxBytes int64) (RecordingResult, error) {
	if maxBytes <= 0 {
		maxBytes = limits.Default().BrowserRecordingMaxBytes
	}
	if p == nil {
		return RecordingResult{}, errors.New("请先打开 Bot 浏览器")
	}
	p.recordingMu.Lock()
	rec := p.recording
	aborted := p.recordingAborted
	p.recording = nil
	p.recordingAborted = ""
	p.recordingMu.Unlock()

	if rec == nil {
		if aborted != "" {
			return RecordingResult{}, errors.New(aborted)
		}
		return RecordingResult{}, errors.New("当前没有进行中的浏览器录屏")
	}

	res, err := pageRun(ctx, p, 30*time.Second, func(c context.Context, t *chromedp.Target) (RecordingResult, error) {
		stopRes, err := cdp.Call(c, t, page.StopScreenRecording, cdp.Empty{})
		if err != nil {
			return RecordingResult{}, fmt.Errorf("停止浏览器录屏失败：%w", err)
		}
		handle := stopRes.Stream
		if handle == "" {
			handle = rec.stream
		}
		if handle == "" {
			return RecordingResult{}, errors.New("浏览器未返回录屏数据流")
		}
		defer func() {
			closeCtx, cancel := context.WithTimeout(p.ctx, time.Second)
			defer cancel()
			_, _ = cdp.Call(closeCtx, t, cdpIO.Close, cdpIO.CloseParams{Handle: handle})
		}()

		if err := platform.CheckDiskSpace(os.TempDir(), 32<<20); err != nil {
			return RecordingResult{}, err
		}
		tmpFile, err := os.CreateTemp("", "botora-rec-*.mp4")
		if err != nil {
			return RecordingResult{}, err
		}
		tmpPath := tmpFile.Name()
		committed := false
		defer func() {
			if tmpFile != nil {
				_ = tmpFile.Close()
			}
			if !committed {
				_ = os.Remove(tmpPath)
			}
		}()

		var total int64
		var headerBuf [12]byte
		headerLen := 0
		for {
			chunk, err := cdp.Call(c, t, cdpIO.Read, cdpIO.ReadParams{
				Handle: handle,
				Size:   256 << 10,
			})
			if err != nil {
				return RecordingResult{}, fmt.Errorf("读取浏览器录屏数据失败：%w", err)
			}
			if len(chunk.Data) > 0 {
				if total+int64(len(chunk.Data)) > maxBytes {
					return RecordingResult{}, fmt.Errorf("录屏文件超过 %s 上限，请缩短录制时长", limits.FormatBytes(maxBytes))
				}
				if headerLen < len(headerBuf) {
					n := copy(headerBuf[headerLen:], chunk.Data)
					headerLen += n
				}
				if _, wErr := tmpFile.Write(chunk.Data); wErr != nil {
					return RecordingResult{}, wErr
				}
				total += int64(len(chunk.Data))
			}
			if chunk.EOF {
				break
			}
		}
		if headerLen < len(headerBuf) || !isValidMP4Header(headerBuf[:headerLen]) {
			return RecordingResult{}, errors.New("浏览器未生成有效的 MP4 录屏文件")
		}
		if err := tmpFile.Close(); err != nil {
			tmpFile = nil
			return RecordingResult{}, err
		}
		tmpFile = nil
		committed = true
		sourceURL := workspaceDisplayURL(p.ManualState().URL)
		if sourceURL == "" {
			sourceURL = rec.sourceURL
		}
		return RecordingResult{
			TempPath:  tmpPath,
			Size:      total,
			MIMEType:  "video/mp4",
			SourceURL: sourceURL,
			Width:     rec.width,
			Height:    rec.height,
			Duration:  time.Since(rec.startedAt),
		}, nil
	})
	if err != nil {
		return RecordingResult{}, err
	}
	return res, nil
}

// AbortRecording stops and discards any active recording so screencast takeover
// or page teardown can proceed cleanly without leaving an open encoder stream.
func (p *Page) AbortRecording(reason string) {
	if p == nil {
		return
	}
	p.recordingMu.Lock()
	rec := p.recording
	p.recording = nil
	if rec != nil && reason != "" {
		p.recordingAborted = reason
	}
	p.recordingMu.Unlock()
	if rec == nil || p.ctx == nil || p.ctx.Err() != nil {
		return
	}
	_ = p.run(p.ctx, 1500*time.Millisecond, chromedp.Func(func(c context.Context, t *chromedp.Target) error {
		stopRes, err := cdp.Call(c, t, page.StopScreenRecording, cdp.Empty{})
		handle := rec.stream
		if err == nil && stopRes.Stream != "" {
			handle = stopRes.Stream
		}
		if handle != "" {
			_, _ = cdp.Call(c, t, cdpIO.Close, cdpIO.CloseParams{Handle: handle})
		}
		return err
	}))
}

type sessionRecordingState struct {
	mu   sync.Mutex
	page *Page
}

// StartRecording starts recording on the currently selected workspace tab.
func (s *ProfileSession) StartRecording(ctx context.Context, opts RecordingOptions) (RecordingStatus, error) {
	if s == nil || s.Page == nil {
		return RecordingStatus{}, errors.New("请先打开 Bot 浏览器")
	}
	s.recording.mu.Lock()
	if active := s.recording.page; active != nil && active.IsRecording() {
		s.recording.mu.Unlock()
		return RecordingStatus{}, errors.New("当前已有进行中的浏览器录屏，请先停止并保存当前录屏")
	}
	target := s.Page
	s.recording.mu.Unlock()

	status, err := target.StartRecording(ctx, opts)
	if err != nil {
		return RecordingStatus{}, err
	}
	s.recording.mu.Lock()
	s.recording.page = target
	s.recording.mu.Unlock()
	return status, nil
}

// StopRecording stops whichever tab in this session holds the active recording using default limit.
func (s *ProfileSession) StopRecording(ctx context.Context) (RecordingResult, error) {
	return s.StopRecordingWithLimit(ctx, limits.Default().BrowserRecordingMaxBytes)
}

// StopRecordingWithLimit stops whichever tab in this session holds the active recording bounded by maxBytes.
func (s *ProfileSession) StopRecordingWithLimit(ctx context.Context, maxBytes int64) (RecordingResult, error) {
	if s == nil || s.Page == nil {
		return RecordingResult{}, errors.New("请先打开 Bot 浏览器")
	}
	s.recording.mu.Lock()
	target := s.recording.page
	s.recording.page = nil
	s.recording.mu.Unlock()
	if target == nil {
		target = s.Page
	}
	return target.StopRecordingWithLimit(ctx, maxBytes)
}

// IsRecordingPage reports whether page is currently recording in this session.
func (s *ProfileSession) IsRecordingPage(p *Page) bool {
	if s == nil || p == nil {
		return false
	}
	s.recording.mu.Lock()
	defer s.recording.mu.Unlock()
	return s.recording.page == p && p.IsRecording()
}

// AbortRecording discards any active recording across this browser session.
func (s *ProfileSession) AbortRecording(reason string) {
	if s == nil {
		return
	}
	s.recording.mu.Lock()
	target := s.recording.page
	s.recording.page = nil
	s.recording.mu.Unlock()
	if target != nil {
		target.AbortRecording(reason)
	} else if s.Page != nil {
		s.Page.AbortRecording(reason)
	}
}
