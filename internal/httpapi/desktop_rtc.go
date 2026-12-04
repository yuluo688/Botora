package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"botora/internal/browser"
	"botora/internal/host"
	"botora/internal/tasks"
	"github.com/pion/interceptor"
	"github.com/pion/interceptor/pkg/cc"
	"github.com/pion/interceptor/pkg/gcc"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

type desktopVideoPacket struct {
	ID          uint32         `json:"video_id"`
	Answer      string         `json:"desktop_video_answer,omitempty"`
	Frame       *browser.Frame `json:"desktop_video_frame,omitempty"`
	Unavailable bool           `json:"desktop_video_unavailable,omitempty"`
	Blocked     string         `json:"desktop_video_blocked,omitempty"`
}

// SetDesktopVideoIP limits the host's video ICE candidates to the configured address.
// The CLI calls this before serving and leaves TURN disabled in this mode.
func (s *ApplicationSettings) SetDesktopVideoIP(ip net.IP) {
	s.desktopVideoIP = ip
}

func (a *API) runDesktopPeer(ctx context.Context, c *tasks.Control, cast *host.ScreenCast, offer string,
	iceServers []webrtc.ICEServer, isTSNet bool, send func(desktopVideoPacket) bool,
) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	stopCast := context.AfterFunc(cast.Context(), stop)
	defer stopCast()

	if len(offer) > 32<<10 || !strings.Contains(offer, "H264/90000") {
		return errors.New("浏览器无法协商 H.264 桌面画面")
	}
	engine := &webrtc.MediaEngine{}
	if err := engine.RegisterDefaultCodecs(); err != nil {
		return err
	}
	registry := &interceptor.Registry{}
	initialLevel := 0
	if runtime.GOOS == "darwin" {
		initialLevel = 1
	}
	startBitrate := max(4_500_000, host.DesktopVideoBitrate(initialLevel))
	ccFactory, err := cc.NewInterceptor(func() (cc.BandwidthEstimator, error) {
		return gcc.NewSendSideBWE(gcc.SendSideBWEInitialBitrate(startBitrate),
			gcc.SendSideBWEMaxBitrate(10_000_000), gcc.SendSideBWEMinBitrate(300_000),
			gcc.SendSideBWEPacer(gcc.NewNoOpPacer()))
	})
	if err != nil {
		return err
	}
	var target atomic.Int64
	target.Store(int64(startBitrate))
	ccFactory.OnNewPeerConnection(func(_ string, estimator cc.BandwidthEstimator) {
		estimator.OnTargetBitrateChange(func(bits int) { target.Store(int64(bits)) })
	})
	registry.Add(ccFactory)
	if err := webrtc.ConfigureTWCCHeaderExtensionSender(engine, registry); err != nil {
		return err
	}
	if err := webrtc.RegisterDefaultInterceptors(engine, registry); err != nil {
		return err
	}
	settings := webrtc.SettingEngine{}
	settings.SetIncludeLoopbackCandidate(true)
	settings.SetICETimeouts(4*time.Second, 5*time.Second, time.Second)
	if a.settings != nil && a.settings.desktopVideoIP != nil {
		settings.SetIPFilter(a.settings.desktopVideoIP.Equal)
	} else if isTSNet && a.settings != nil {
		if netTr := a.settings.TSNetTransport(); netTr != nil {
			settings.SetNet(netTr)
			iceServers = nil
		}
	} else if len(iceServers) == 0 {
		var candidateIPs []net.IP
		if a.settings != nil {
			candidateIPs = a.settings.TailscaleClientIPs()
		}
		a.originMu.RLock()
		access := a.access.config
		a.originMu.RUnlock()
		if !access.LocalOnly && access.Listen != "" {
			host, _, _ := net.SplitHostPort(access.Listen)
			candidateIPs = append(candidateIPs, net.ParseIP(host))
		}
		useAllInterfaces := a.listensOnAllInterfaces() && !access.LocalOnly
		if !useAllInterfaces && len(candidateIPs) > 0 {
			settings.SetIPFilter(func(ip net.IP) bool {
				if ip.IsLoopback() {
					return true
				}
				for _, candidate := range candidateIPs {
					if ip.Equal(candidate) {
						return true
					}
				}
				return false
			})
		} else if !useAllInterfaces && loopbackOrigin(a.origin) {
			settings.SetIPFilter(func(ip net.IP) bool { return ip.IsLoopback() })
		}
	}
	peer, err := webrtc.NewAPI(webrtc.WithMediaEngine(engine), webrtc.WithInterceptorRegistry(registry),
		webrtc.WithSettingEngine(settings)).NewPeerConnection(webrtc.Configuration{ICEServers: iceServers})
	if err != nil {
		return err
	}
	defer peer.Close()
	peer.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed {
			stop()
		}
	})
	var pointerChannel atomic.Bool
	hover := make(chan browser.Input, 1)
	go func() {
		for ctx.Err() == nil {
			select {
			case <-ctx.Done():
				return
			case in := <-hover:
				a.tasks.DesktopHover(c, cast, in)
			}
		}
	}()
	peer.OnDataChannel(func(channel *webrtc.DataChannel) {
		if channel.Label() != "desktop-pointer" || channel.Ordered() || channel.MaxRetransmits() == nil ||
			*channel.MaxRetransmits() != 0 || !pointerChannel.CompareAndSwap(false, true) {
			_ = channel.Close()
			return
		}
		channel.OnMessage(func(msg webrtc.DataChannelMessage) {
			if !msg.IsString || len(msg.Data) > 512 || ctx.Err() != nil {
				return
			}
			var in browser.Input
			if json.Unmarshal(msg.Data, &in) != nil || in.Kind != "hover" {
				return
			}
			select {
			case <-hover:
			default:
			}
			select {
			case hover <- in:
			default:
			}
		})
	})
	track, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{
		MimeType: webrtc.MimeTypeH264, ClockRate: 90000,
		SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f",
	}, "desktop", "botora")
	if err != nil {
		return err
	}
	sender, err := peer.AddTrack(track)
	if err != nil {
		return err
	}
	connected := make(chan struct{}, 1)
	peer.OnICEConnectionStateChange(func(state webrtc.ICEConnectionState) {
		if state == webrtc.ICEConnectionStateConnected || state == webrtc.ICEConnectionStateCompleted {
			select {
			case connected <- struct{}{}:
			default:
			}
		}
	})
	if err := peer.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
		return err
	}
	answer, err := peer.CreateAnswer(nil)
	if err != nil {
		return err
	}
	gathered := webrtc.GatheringCompletePromise(peer)
	if err := peer.SetLocalDescription(answer); err != nil {
		return err
	}
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	if len(iceServers) != 0 {
		timer.Reset(6 * time.Second)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		if len(iceServers) == 0 {
			return errors.New("桌面视频协商超时")
		}
		// An unreachable TURN transport must not hold up candidates already gathered.
	case <-gathered:
	}
	sdp := peer.LocalDescription().SDP
	if !strings.Contains(sdp, "H264/90000") || !send(desktopVideoPacket{Answer: sdp}) {
		return errors.New("无法向浏览器发送桌面视频")
	}
	if len(iceServers) != 0 {
		timer.Reset(10 * time.Second)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return errors.New("桌面视频连接超时")
	case <-connected:
	}
	var loss atomic.Uint32
	var lastReport atomic.Int64
	keyframe := make(chan struct{}, 1)
	go func() {
		for {
			reports, _, err := sender.ReadRTCP()
			if err != nil {
				return
			}
			for _, report := range reports {
				switch p := report.(type) {
				case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
					select {
					case keyframe <- struct{}{}:
					default:
					}
				case *rtcp.ReceiverReport:
					if len(p.Reports) != 0 {
						loss.Store(uint32(p.Reports[0].FractionLost))
						lastReport.Store(time.Now().Unix())
					}
				}
			}
		}
	}()

	level, lastWorking, restart := initialLevel, -1, true
	var adaptiveAfter time.Time
	for ctx.Err() == nil {
		video, err := host.OpenDesktopVideoForCast(ctx, cast.Context(), level)
		if err != nil {
			if errors.Is(err, host.ErrDesktopConsent) {
				return err
			}
			if lastWorking >= 0 && lastWorking != level && ctx.Err() == nil {
				level, lastWorking = lastWorking, -1
				adaptiveAfter = time.Now().Add(45 * time.Second)
				continue
			}
			if level == 0 && ctx.Err() == nil {
				// A display or encoder may open at 30 FPS even if it cannot open at 60.
				level = 1
				adaptiveAfter = time.Now().Add(45 * time.Second)
				continue
			}
			return err
		}
		lastWorking = level
		slog.Debug("desktop video encoder active", "encoder", video.Encoder, "fps", video.FPS)
		next, err := sendDesktopVideo(ctx, cast, video, track, send, keyframe, &target, &loss, &lastReport, level, adaptiveAfter)
		video.Close()
		if err != nil {
			if ctx.Err() != nil || !restart || errors.Is(err, host.ErrDesktopConsent) {
				return err
			}
			restart = false
			continue
		}
		level, restart = next, true
	}
	return ctx.Err()
}

func sendDesktopVideo(ctx context.Context, cast *host.ScreenCast, video *host.DesktopVideo,
	track *webrtc.TrackLocalStaticSample, send func(desktopVideoPacket) bool, keyframe <-chan struct{}, target *atomic.Int64,
	loss *atomic.Uint32, lastReport *atomic.Int64, level int, adaptiveAfter time.Time,
) (int, error) {
	frame, err := cast.AttachVideo(video)
	if err != nil {
		return level, err
	}
	defer cast.DetachVideo(video)
	if !send(desktopVideoPacket{Frame: frame}) {
		return level, context.Canceled
	}
	type sample struct {
		data []byte
		err  error
	}
	samples := make(chan sample)
	nextSample := make(chan struct{})
	halt := make(chan struct{})
	defer close(halt)
	go func() {
		for {
			data, err := video.Next()
			select {
			case <-halt:
				return
			case samples <- sample{data: data, err: err}:
			}
			// Packetization uses this slice until the next request.
			select {
			case <-halt:
				return
			case <-nextSample:
			}
			if err != nil {
				return
			}
		}
	}()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	watchdog := time.NewTimer(4 * time.Second)
	defer watchdog.Stop()
	nominal := time.Second / time.Duration(video.FPS)
	lastSample, lastKeyframe := time.Time{}, time.Time{}
	lastChange := time.Now()
	down, up := 0, 0
	nominalRate := int64(host.DesktopVideoBitrate(level))
	for {
		select {
		case <-ctx.Done():
			return level, ctx.Err()
		case <-watchdog.C:
			return level, errors.New("桌面视频采集停止输出")
		case s := <-samples:
			if s.err != nil {
				return level, s.err
			}
			now := time.Now()
			elapsed := nominal
			if video.VariableFrameRate && !lastSample.IsZero() {
				elapsed = max(time.Millisecond, min(now.Sub(lastSample), time.Second))
			}
			lastSample = now
			if err := track.WriteSample(media.Sample{Data: s.data, Duration: elapsed}); err != nil {
				return level, err
			}
			nextSample <- struct{}{}
			watchdog.Reset(4 * time.Second)
		case <-keyframe:
			if time.Since(lastKeyframe) >= 500*time.Millisecond {
				video.RequestKeyframe()
				lastKeyframe = time.Now()
			}
		case <-tick.C:
			if time.Now().Before(adaptiveAfter) || time.Since(time.Unix(lastReport.Load(), 0)) > 4*time.Second {
				down, up = 0, 0
				continue
			}
			bitrate, lost := target.Load(), loss.Load()
			switch {
			case lost >= 18 || bitrate*10 < nominalRate*7:
				down, up = down+1, 0
			case level > 0 && lost <= 2 && bitrate*10 >= int64(host.DesktopVideoBitrate(level-1))*12:
				down, up = 0, up+1
			default:
				down, up = 0, 0
			}
			if down >= 3 && level+1 < host.DesktopVideoProfileCount() {
				return level + 1, nil
			}
			if up >= 7 {
				return level - 1, nil
			}
			if time.Since(lastChange) >= 2*time.Second {
				video.SetBitrate(int(max(nominalRate/2, min(nominalRate, bitrate*9/10))))
				lastChange = time.Now()
			}
		}
	}
}
