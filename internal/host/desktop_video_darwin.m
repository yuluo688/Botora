//go:build darwin && cgo

#import "desktop_video_darwin.h"

#import <ApplicationServices/ApplicationServices.h>
#import <Foundation/Foundation.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#import <VideoToolbox/VideoToolbox.h>
#include <dlfcn.h>
#include <stdio.h>
#include <time.h>

static const NSUInteger maxAccessUnitBytes = 8 * 1024 * 1024;
static const uint8_t annexBStartCode[] = {0, 0, 0, 1};
static const uint8_t annexBDelimiter[] = {0, 0, 0, 1, 9, 0xf0};
static const int fallbackFPS = 4;

API_AVAILABLE(macos(12.3))
@interface BotoraDesktopCapture : NSObject<SCStreamOutput, SCStreamDelegate> {
    NSCondition *_condition;
    dispatch_queue_t _queue;
    dispatch_source_t _idleTimer;
    SCStream *_stream;
    NSString *_statusKey;
    CGDirectDisplayID _displayID;
    CGRect _bounds;
    VTCompressionSessionRef _encoder;
    CVPixelBufferRef _lastImage;
    CVPixelBufferRef _pendingImage;
    BOOL _imageScheduled;
    uint64_t _firstEncodeTime;
    uint64_t _lastEncodeTime;
    uint64_t _nextCaptureEncodeTime;
    int _width;
    int _height;
    int _fps;
    int _bitrate;
    OSType _pixelFormat;
    NSMutableArray<NSData *> *_pending;
    NSData *_readUnit;
    NSUInteger _readOffset;
    BOOL _forceKeyframe;
    BOOL _awaitKeyframe;
    BOOL _hardwareEncoder;
    BOOL _paceSoftwareFrames;
    BOOL _ready;
    BOOL _stopped;
    int _failure;
}
- (instancetype)initWithWidth:(int)width height:(int)height fps:(int)fps bitrate:(int)bitrate
                  pixelFormat:(OSType)pixelFormat display:(CGDirectDisplayID)display
                       bounds:(CGRect)bounds statusKey:(NSString *)statusKey;
- (void)start;
- (void)stop;
- (int)waitForFrame:(int)milliseconds;
- (int)reserveUnit;
- (int)read:(uint8_t *)buffer capacity:(size_t)capacity;
- (void)requestKeyframe;
- (BOOL)setBitrate:(int)bitrate;
- (BOOL)hardwareEncoder;
- (void)fail:(int)failure;
- (void)failStream:(const char *)operation error:(NSError *)error status:(int)status;
- (void)receiveEncodedFrame:(CMSampleBufferRef)sample;
@end

static void videoOutput(void *ref, void *frameRef, OSStatus status, VTEncodeInfoFlags flags,
                        CMSampleBufferRef sample) API_AVAILABLE(macos(12.3));
static void videoOutput(void *ref, void *frameRef, OSStatus status, VTEncodeInfoFlags flags,
                        CMSampleBufferRef sample) {
    @autoreleasepool {
        BotoraDesktopCapture *capture = (__bridge BotoraDesktopCapture *)ref;
        if (status != noErr) {
            [capture fail:BOTORA_MACOS_ENCODER_ERROR];
        } else if (!(flags & kVTEncodeInfo_FrameDropped) && sample && CMSampleBufferDataIsReady(sample)) {
            [capture receiveEncodedFrame:sample];
        }
    }
}

@implementation BotoraDesktopCapture
- (instancetype)initWithWidth:(int)width height:(int)height fps:(int)fps bitrate:(int)bitrate
                  pixelFormat:(OSType)pixelFormat display:(CGDirectDisplayID)display
                       bounds:(CGRect)bounds statusKey:(NSString *)statusKey {
    self = [super init];
    if (self) {
        _condition = [[NSCondition alloc] init];
        _pending = [[NSMutableArray alloc] initWithCapacity:2];
        dispatch_queue_attr_t attributes = dispatch_queue_attr_make_with_autorelease_frequency(
            DISPATCH_QUEUE_SERIAL, DISPATCH_AUTORELEASE_FREQUENCY_WORK_ITEM);
        _queue = dispatch_queue_create("botora.desktop.capture", attributes);
        _width = width;
        _height = height;
        _fps = fps;
        _bitrate = bitrate;
        _pixelFormat = pixelFormat;
        _displayID = display;
        _bounds = bounds;
        _statusKey = statusKey;
        _forceKeyframe = YES;
        _awaitKeyframe = YES;
    }
    return self;
}

- (BOOL)isStopped {
    [_condition lock];
    BOOL stopped = _stopped || _failure;
    [_condition unlock];
    return stopped;
}

- (void)fail:(int)failure {
    [_condition lock];
    if (!_failure) {
        _failure = failure;
    }
    [_condition broadcast];
    [_condition unlock];
}

- (void)failStream:(const char *)operation error:(NSError *)error status:(int)status {
    if ([self isStopped]) {
        return;
    }
    if (error) {
        fprintf(stderr, "Botora ScreenCaptureKit %s: %s (%ld)\n", operation, error.domain.UTF8String, (long)error.code);
    } else {
        fprintf(stderr, "Botora ScreenCaptureKit %s: no result\n", operation);
    }
    [self fail:CGPreflightScreenCaptureAccess() ? status : BOTORA_MACOS_SCREEN_PERMISSION];
}

static BOOL configureBitrate(VTCompressionSessionRef encoder, int bitrate) {
    if (VTSessionSetProperty(encoder, kVTCompressionPropertyKey_AverageBitRate,
                             (__bridge CFNumberRef)@(bitrate)) != noErr) {
        return NO;
    }
    // The second value is the observation period, in seconds.
    NSArray *limit = @[@(bitrate / 8 * 3 / 2), @1];
    VTSessionSetProperty(encoder, kVTCompressionPropertyKey_DataRateLimits, (__bridge CFArrayRef)limit);
    return YES;
}

- (BOOL)createEncoder {
    NSString *hardware = (__bridge NSString *)kVTVideoEncoderSpecification_RequireHardwareAcceleratedVideoEncoder;
    NSString *enableHardware = (__bridge NSString *)kVTVideoEncoderSpecification_EnableHardwareAcceleratedVideoEncoder;
    NSString *lowLatency = (__bridge NSString *)kVTVideoEncoderSpecification_EnableLowLatencyRateControl;
    NSArray<NSDictionary *> *specifications = @[
        @{hardware: @YES, lowLatency: @YES}, @{hardware: @YES}, @{enableHardware: @NO}
    ];
    for (NSDictionary *specification in specifications) {
        VTCompressionSessionRef encoder = NULL;
        OSStatus status = VTCompressionSessionCreate(kCFAllocatorDefault, _width, _height, kCMVideoCodecType_H264,
            (__bridge CFDictionaryRef)specification, NULL, NULL, videoOutput, (__bridge void *)self, &encoder);
        if (status != noErr || !encoder) {
            continue;
        }
        VTSessionSetProperty(encoder, kVTCompressionPropertyKey_RealTime, kCFBooleanTrue);
        VTSessionSetProperty(encoder, kVTCompressionPropertyKey_AllowFrameReordering, kCFBooleanFalse);
        VTSessionSetProperty(encoder, kVTCompressionPropertyKey_MaxFrameDelayCount, (__bridge CFNumberRef)@1);
        VTSessionSetProperty(encoder, kVTCompressionPropertyKey_ExpectedFrameRate, (__bridge CFNumberRef)@(_fps));
        VTSessionSetProperty(encoder, kVTCompressionPropertyKey_MaxKeyFrameInterval, (__bridge CFNumberRef)@(_fps * 2));
        VTSessionSetProperty(encoder, kVTCompressionPropertyKey_MaxKeyFrameIntervalDuration, (__bridge CFNumberRef)@2);
        status = VTSessionSetProperty(encoder, kVTCompressionPropertyKey_ProfileLevel,
                                     kVTProfileLevel_H264_ConstrainedBaseline_AutoLevel);
        if (status != noErr) {
            status = VTSessionSetProperty(encoder, kVTCompressionPropertyKey_ProfileLevel,
                                         kVTProfileLevel_H264_Baseline_AutoLevel);
        }
        if (status == noErr && configureBitrate(encoder, _bitrate) &&
            VTCompressionSessionPrepareToEncodeFrames(encoder) == noErr) {
            CFBooleanRef usingHardware = NULL;
            status = VTSessionCopyProperty(encoder, kVTCompressionPropertyKey_UsingHardwareAcceleratedVideoEncoder,
                                            kCFAllocatorDefault, &usingHardware);
            [_condition lock];
            _hardwareEncoder = status == noErr && usingHardware ? CFBooleanGetValue(usingHardware) : specification[hardware] != nil;
            [_condition unlock];
            if (usingHardware) {
                CFRelease(usingHardware);
            }
            _encoder = encoder;
            return YES;
        }
        VTCompressionSessionInvalidate(encoder);
        CFRelease(encoder);
    }
    return NO;
}

- (void)start {
    // Load ScreenCaptureKit on demand so older systems can use JPEG.
    Class shareableContent = NSClassFromString(@"SCShareableContent");
    __weak BotoraDesktopCapture *weakCapture = self;
    [shareableContent getShareableContentExcludingDesktopWindows:NO onScreenWindowsOnly:YES
        completionHandler:^(SCShareableContent *content, NSError *error) {
            BotoraDesktopCapture *capture = weakCapture;
            if (!capture || [capture isStopped]) {
                return;
            }
            if (!content || error) {
                [capture failStream:"getShareableContent" error:error status:BOTORA_MACOS_STREAM_ERROR];
                return;
            }
            dispatch_async(capture->_queue, ^{
                [capture startStream:content];
            });
        }];
}

- (void)startStream:(SCShareableContent *)content {
    if ([self isStopped]) {
        return;
    }
    SCDisplay *display = nil;
    for (SCDisplay *candidate in content.displays) {
        if (candidate.displayID == _displayID) {
            display = candidate;
            break;
        }
    }
    if (!display) {
        [self fail:BOTORA_MACOS_NO_DISPLAY];
        return;
    }

    // Quartz bounds use logical points. Limit stream pixel dimensions without
    // changing the coordinate space used for input.
    CGFloat aspect = _bounds.size.width / _bounds.size.height;
    _width = (int)MIN((size_t)_width, CGDisplayPixelsWide(_displayID));
    _height = (int)MIN((size_t)_height, CGDisplayPixelsHigh(_displayID));
    _width = (int)MIN(_width, _height * aspect) & ~1;
    _height = (int)MIN(_height, _width / aspect) & ~1;
    if (_width < 2 || _height < 2 || ![self createEncoder]) {
        [self fail:BOTORA_MACOS_ENCODER_ERROR];
        return;
    }

    Class configurationClass = NSClassFromString(@"SCStreamConfiguration");
    Class filterClass = NSClassFromString(@"SCContentFilter");
    Class streamClass = NSClassFromString(@"SCStream");
    SCStreamConfiguration *configuration = [[configurationClass alloc] init];
    configuration.width = _width;
    configuration.height = _height;
    // A strict 1/30 capture interval can skip slightly early updates on a 30 Hz display.
    _paceSoftwareFrames = !_hardwareEncoder && _fps == 30;
    configuration.minimumFrameInterval = CMTimeMake(1, _paceSoftwareFrames ? 2 * _fps : _fps);
    configuration.queueDepth = 3;
    configuration.showsCursor = NO;
    configuration.pixelFormat = _pixelFormat;
    SCContentFilter *filter = [[filterClass alloc] initWithDisplay:display excludingWindows:@[]];
    _stream = [[streamClass alloc] initWithFilter:filter configuration:configuration delegate:self];
    dispatch_queue_t sampleQueue = _queue;
    if (!_hardwareEncoder) {
        dispatch_queue_attr_t attributes = dispatch_queue_attr_make_with_autorelease_frequency(
            DISPATCH_QUEUE_SERIAL, DISPATCH_AUTORELEASE_FREQUENCY_WORK_ITEM);
        sampleQueue = dispatch_queue_create("botora.desktop.capture.samples", attributes);
    }
    NSError *error = nil;
    if (![_stream addStreamOutput:self type:SCStreamOutputTypeScreen sampleHandlerQueue:sampleQueue error:&error]) {
        [self failStream:"addStreamOutput" error:error status:BOTORA_MACOS_STREAM_ERROR];
        return;
    }
    __weak BotoraDesktopCapture *weakCapture = self;
    [_stream startCaptureWithCompletionHandler:^(NSError *startError) {
        if (startError) {
            // A display driver can reject NV12 even when it supports BGRA.
            BOOL retryFormat = [startError.domain isEqualToString:@"CoreGraphicsErrorDomain"] ||
                               startError.code == SCStreamErrorFailedToStart;
            [weakCapture failStream:"startCapture" error:startError
                             status:retryFormat ? BOTORA_MACOS_STREAM_START_ERROR : BOTORA_MACOS_STREAM_ERROR];
        }
    }];

    // Keep the media track alive when ScreenCaptureKit reports idle frames.
    _idleTimer = dispatch_source_create(DISPATCH_SOURCE_TYPE_TIMER, 0, 0, _queue);
    uint64_t interval = NSEC_PER_SEC / fallbackFPS;
    dispatch_source_set_timer(_idleTimer, dispatch_time(DISPATCH_TIME_NOW, interval), interval, NSEC_PER_MSEC * 10);
    dispatch_source_set_event_handler(_idleTimer, ^{
        [weakCapture repeatIdleFrame];
    });
    dispatch_resume(_idleTimer);
}

- (void)repeatIdleFrame {
    if ([self isStopped]) {
        return;
    }
    if (!CGDisplayIsActive(_displayID) || CGMainDisplayID() != _displayID ||
        !CGRectEqualToRect(_bounds, CGDisplayBounds(_displayID))) {
        [self fail:BOTORA_MACOS_NO_DISPLAY];
        return;
    }
    if (_lastImage && clock_gettime_nsec_np(CLOCK_UPTIME_RAW) - _lastEncodeTime >= NSEC_PER_SEC / fallbackFPS) {
        [self encode:_lastImage];
    }
}

- (void)encode:(CVPixelBufferRef)image {
    [_condition lock];
    BOOL force = _forceKeyframe || _awaitKeyframe;
    _forceKeyframe = NO;
    [_condition unlock];
    NSDictionary *properties = force ? @{(__bridge NSString *)kVTEncodeFrameOptionKey_ForceKeyFrame: @YES} : nil;
    // The capture cadence can differ from the selected FPS, especially when the screen is idle.
    uint64_t now = clock_gettime_nsec_np(CLOCK_UPTIME_RAW);
    if (_lastEncodeTime == 0) {
        _firstEncodeTime = now;
    }
    _lastEncodeTime = MAX(now, _lastEncodeTime + 1);
    CMTime presentation = CMTimeMake((int64_t)(_lastEncodeTime - _firstEncodeTime), NSEC_PER_SEC);
    CMTime duration = CMTimeMake(1, _fps);
    OSStatus status = VTCompressionSessionEncodeFrame(_encoder, image, presentation, duration,
        (__bridge CFDictionaryRef)properties, NULL, NULL);
    if (status == noErr && !_hardwareEncoder) {
        // The software encoder can buffer frames even in real-time mode.
        status = VTCompressionSessionCompleteFrames(_encoder, presentation);
    }
    if (status != noErr) {
        [self fail:BOTORA_MACOS_ENCODER_ERROR];
    }
}

- (void)processImage:(CVPixelBufferRef)image {
    if (image != _lastImage) {
        if (_lastImage) {
            CVPixelBufferRelease(_lastImage);
        }
        _lastImage = image ? CVPixelBufferRetain(image) : NULL;
    }
    if (!image) {
        _nextCaptureEncodeTime = 0;
        return;
    }
    if (_paceSoftwareFrames) {
        uint64_t now = clock_gettime_nsec_np(CLOCK_UPTIME_RAW);
        uint64_t interval = NSEC_PER_SEC / _fps;
        uint64_t tolerance = interval / 4;
        if (now + tolerance < _nextCaptureEncodeTime) {
            return;
        }
        // Advance from the previous deadline, resetting the cadence after a gap.
        _nextCaptureEncodeTime = MAX(_nextCaptureEncodeTime + interval, now + interval - tolerance);
    }
    [self encode:image];
}

- (void)processPendingImage {
    [_condition lock];
    CVPixelBufferRef image = _pendingImage;
    _pendingImage = NULL;
    _imageScheduled = NO;
    BOOL stopped = _stopped || _failure;
    [_condition unlock];
    if (!stopped) {
        [self processImage:image];
    }
    if (image) {
        CVPixelBufferRelease(image);
    }
}

- (void)submitImage:(CVPixelBufferRef)image {
    [_condition lock];
    if (_stopped || _failure) {
        [_condition unlock];
        return;
    }
    if (_hardwareEncoder) {
        [_condition unlock];
        [self processImage:image];
        return;
    }
    // During software encoding, keep only the latest capture waiting for the encoder.
    CVPixelBufferRef replaced = _pendingImage;
    _pendingImage = image ? CVPixelBufferRetain(image) : NULL;
    if (!_imageScheduled) {
        _imageScheduled = YES;
        dispatch_async(_queue, ^{
            [self processPendingImage];
        });
    }
    [_condition unlock];
    if (replaced) {
        CVPixelBufferRelease(replaced);
    }
}

- (void)stream:(SCStream *)stream didOutputSampleBuffer:(CMSampleBufferRef)sample ofType:(SCStreamOutputType)type {
    if (type != SCStreamOutputTypeScreen || !CMSampleBufferIsValid(sample)) {
        return;
    }
    NSArray *attachments = (__bridge NSArray *)CMSampleBufferGetSampleAttachmentsArray(sample, false);
    NSNumber *status = attachments.firstObject[_statusKey];
    if (status) {
        if (status.integerValue == SCFrameStatusBlank || status.integerValue == SCFrameStatusSuspended ||
            status.integerValue == SCFrameStatusStopped) {
            [self submitImage:NULL];
            return;
        }
        if (status.integerValue != SCFrameStatusComplete && status.integerValue != SCFrameStatusStarted) {
            return;
        }
    }
    CVPixelBufferRef image = CMSampleBufferGetImageBuffer(sample);
    if (image) {
        [self submitImage:image];
    }
}

- (void)stream:(SCStream *)stream didStopWithError:(NSError *)error {
    [self failStream:"didStopWithError" error:error status:BOTORA_MACOS_STREAM_ERROR];
}

- (void)receiveEncodedFrame:(CMSampleBufferRef)sample {
    CMBlockBufferRef block = CMSampleBufferGetDataBuffer(sample);
    size_t length = block ? CMBlockBufferGetDataLength(block) : 0;
    if (length == 0 || length > maxAccessUnitBytes) {
        return;
    }
    NSArray *attachments = (__bridge NSArray *)CMSampleBufferGetSampleAttachmentsArray(sample, false);
    BOOL keyframe = ![attachments.firstObject[(__bridge NSString *)kCMSampleAttachmentKey_NotSync] boolValue];
    CMFormatDescriptionRef format = CMSampleBufferGetFormatDescription(sample);
    size_t parameterSetCount = 0;
    int headerLength = 0;
    if (!format || CMVideoFormatDescriptionGetH264ParameterSetAtIndex(format, 0, NULL, NULL,
            &parameterSetCount, &headerLength) != noErr || headerLength < 1 || headerLength > 4) {
        [self fail:BOTORA_MACOS_ENCODER_ERROR];
        return;
    }
    NSMutableData *unit = [NSMutableData dataWithCapacity:length + 64];
    [unit appendBytes:annexBDelimiter length:sizeof(annexBDelimiter)];
    if (keyframe) {
        for (size_t i = 0; i < parameterSetCount; i++) {
            const uint8_t *parameters = NULL;
            size_t size = 0;
            if (CMVideoFormatDescriptionGetH264ParameterSetAtIndex(format, i, &parameters, &size, NULL, NULL) != noErr ||
                !parameters || size == 0 || size > 64 * 1024) {
                [self fail:BOTORA_MACOS_ENCODER_ERROR];
                return;
            }
            [unit appendBytes:annexBStartCode length:sizeof(annexBStartCode)];
            [unit appendBytes:parameters length:size];
        }
    }
    char *contiguous = NULL;
    size_t firstLength = 0;
    __attribute__((objc_precise_lifetime)) NSMutableData *copy = nil;
    if (CMBlockBufferGetDataPointer(block, 0, &firstLength, NULL, &contiguous) != noErr || firstLength < length) {
        copy = [NSMutableData dataWithLength:length];
        contiguous = copy.mutableBytes;
        if (CMBlockBufferCopyDataBytes(block, 0, length, contiguous) != noErr) {
            [self fail:BOTORA_MACOS_ENCODER_ERROR];
            return;
        }
    }
    const uint8_t *bytes = (const uint8_t *)contiguous;
    for (size_t offset = 0; offset < length;) {
        if (length - offset < (size_t)headerLength) {
            [self fail:BOTORA_MACOS_ENCODER_ERROR];
            return;
        }
        size_t naluLength = 0;
        for (int i = 0; i < headerLength; i++) {
            naluLength = (naluLength << 8) | bytes[offset++];
        }
        if (naluLength == 0 || naluLength > length - offset) {
            [self fail:BOTORA_MACOS_ENCODER_ERROR];
            return;
        }
        // Keep a single AUD even if the encoder supplied its own.
        if ((bytes[offset] & 0x1f) != 9) {
            [unit appendBytes:annexBStartCode length:sizeof(annexBStartCode)];
            [unit appendBytes:bytes + offset length:naluLength];
            if (unit.length > maxAccessUnitBytes) {
                [self fail:BOTORA_MACOS_ENCODER_ERROR];
                return;
            }
        }
        offset += naluLength;
    }

    [_condition lock];
    if (!_stopped && !_failure) {
        if (_pending.count >= 2) {
            [_pending removeAllObjects];
            _awaitKeyframe = YES;
            _forceKeyframe = YES;
        }
        if (!_awaitKeyframe || keyframe) {
            _awaitKeyframe = NO;
            _ready = YES;
            [_pending addObject:unit];
            [_condition broadcast];
        }
    }
    [_condition unlock];
}

- (int)waitForFrame:(int)milliseconds {
    @autoreleasepool {
        NSDate *deadline = [NSDate dateWithTimeIntervalSinceNow:milliseconds / 1000.0];
        [_condition lock];
        while (!_ready && !_failure && !_stopped && [_condition waitUntilDate:deadline]) {
        }
        int status = _stopped ? BOTORA_MACOS_CLOSED : _failure ? _failure :
                     _ready ? BOTORA_MACOS_READY : BOTORA_MACOS_PENDING;
        [_condition unlock];
        return status;
    }
}

- (int)loadReadableUnit {
    while (!_readUnit && !_pending.count && !_failure && !_stopped) {
        [_condition wait];
    }
    if (_stopped || _failure) {
        return _failure;
    }
    if (!_readUnit) {
        _readUnit = _pending.firstObject;
        [_pending removeObjectAtIndex:0];
        _readOffset = 0;
    }
    return (int)(_readUnit.length - _readOffset);
}

- (int)reserveUnit {
    [_condition lock];
    int length = [self loadReadableUnit];
    [_condition unlock];
    return length;
}

- (int)read:(uint8_t *)buffer capacity:(size_t)capacity {
    [_condition lock];
    int result = [self loadReadableUnit];
    if (result > 0) {
        size_t count = MIN(capacity, (size_t)result);
        [_readUnit getBytes:buffer range:NSMakeRange(_readOffset, count)];
        _readOffset += count;
        if (_readOffset == _readUnit.length) {
            _readUnit = nil;
        }
        result = (int)count;
    }
    [_condition unlock];
    return result;
}

- (void)requestKeyframe {
    [_condition lock];
    _forceKeyframe = YES;
    [_condition unlock];
    __weak BotoraDesktopCapture *weakCapture = self;
    dispatch_async(_queue, ^{
        BotoraDesktopCapture *capture = weakCapture;
        if (capture && ![capture isStopped] && capture->_lastImage) {
            [capture encode:capture->_lastImage];
        }
    });
}

- (BOOL)setBitrate:(int)bitrate {
    __block BOOL changed = NO;
    dispatch_sync(_queue, ^{
        if (![self isStopped] && self->_encoder) {
            changed = configureBitrate(self->_encoder, bitrate);
        }
    });
    return changed;
}

- (BOOL)hardwareEncoder {
    [_condition lock];
    BOOL hardware = _hardwareEncoder;
    [_condition unlock];
    return hardware;
}

- (void)stop {
    [_condition lock];
    _stopped = YES;
    [_pending removeAllObjects];
    _readUnit = nil;
    [_condition broadcast];
    [_condition unlock];
    dispatch_sync(_queue, ^{
        if (self->_idleTimer) {
            dispatch_source_cancel(self->_idleTimer);
            self->_idleTimer = nil;
        }
        if (self->_stream) {
            [self->_stream removeStreamOutput:self type:SCStreamOutputTypeScreen error:NULL];
            [self->_stream stopCaptureWithCompletionHandler:^(NSError *error) {}];
            self->_stream = nil;
        }
        if (self->_encoder) {
            VTCompressionSessionInvalidate(self->_encoder);
            CFRelease(self->_encoder);
            self->_encoder = NULL;
        }
        if (self->_lastImage) {
            CVPixelBufferRelease(self->_lastImage);
            self->_lastImage = NULL;
        }
    });
}
@end

void *botora_macos_open_video(int width, int height, int fps, int bitrate, int bgra, botora_macos_rect *bounds, int *status) {
    if (@available(macOS 12.3, *)) {
        @autoreleasepool {
            CGDirectDisplayID display = CGMainDisplayID();
            CGRect frame = CGDisplayBounds(display);
            if (!display || !CGDisplayIsActive(display) || CGRectIsEmpty(frame)) {
                *status = BOTORA_MACOS_NO_DISPLAY;
                return NULL;
            }
            if (!CGPreflightScreenCaptureAccess()) {
                static dispatch_once_t requestPermission;
                dispatch_once(&requestPermission, ^{
                    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
                        CGRequestScreenCaptureAccess();
                    });
                });
                *status = BOTORA_MACOS_SCREEN_PERMISSION;
                return NULL;
            }
            static void *framework;
            static dispatch_once_t loaded;
            dispatch_once(&loaded, ^{
                framework = dlopen("/System/Library/Frameworks/ScreenCaptureKit.framework/ScreenCaptureKit", RTLD_LAZY | RTLD_LOCAL);
            });
            const void **symbol = framework ? dlsym(framework, "SCStreamFrameInfoStatus") : NULL;
            NSString *key = symbol ? (__bridge NSString *)*symbol : nil;
            if (!key || !NSClassFromString(@"SCShareableContent")) {
                *status = BOTORA_MACOS_UNAVAILABLE;
                return NULL;
            }

            *bounds = (botora_macos_rect){(int)frame.origin.x, (int)frame.origin.y, (int)frame.size.width, (int)frame.size.height};
            OSType pixelFormat = bgra ? kCVPixelFormatType_32BGRA : kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange;
            BotoraDesktopCapture *capture = [[BotoraDesktopCapture alloc] initWithWidth:width height:height fps:fps
                bitrate:bitrate pixelFormat:pixelFormat display:display bounds:frame statusKey:key];
            [capture start];
            *status = BOTORA_MACOS_PENDING;
            return (__bridge_retained void *)capture;
        }
    }
    *status = BOTORA_MACOS_UNAVAILABLE;
    return NULL;
}

int botora_macos_wait_video(void *handle, int milliseconds) {
    if (@available(macOS 12.3, *)) {
        return [(__bridge BotoraDesktopCapture *)handle waitForFrame:milliseconds];
    }
    return BOTORA_MACOS_UNAVAILABLE;
}

int botora_macos_reserve_video_unit(void *handle) {
    if (@available(macOS 12.3, *)) {
        return [(__bridge BotoraDesktopCapture *)handle reserveUnit];
    }
    return BOTORA_MACOS_UNAVAILABLE;
}

int botora_macos_read_video(void *handle, uint8_t *bytes, size_t capacity) {
    if (@available(macOS 12.3, *)) {
        return [(__bridge BotoraDesktopCapture *)handle read:bytes capacity:capacity];
    }
    return BOTORA_MACOS_UNAVAILABLE;
}

void botora_macos_keyframe(void *handle) {
    if (@available(macOS 12.3, *)) {
        [(__bridge BotoraDesktopCapture *)handle requestKeyframe];
    }
}

int botora_macos_set_bitrate(void *handle, int bitrate) {
    if (@available(macOS 12.3, *)) {
        @autoreleasepool {
            return [(__bridge BotoraDesktopCapture *)handle setBitrate:bitrate];
        }
    }
    return 0;
}

int botora_macos_hardware_encoder(void *handle) {
    if (@available(macOS 12.3, *)) {
        return [(__bridge BotoraDesktopCapture *)handle hardwareEncoder];
    }
    return 0;
}

void botora_macos_stop_video(void *handle) {
    if (@available(macOS 12.3, *)) {
        @autoreleasepool {
            [(__bridge BotoraDesktopCapture *)handle stop];
        }
    }
}

void botora_macos_release_video(void *handle) {
    CFRelease(handle);
}
