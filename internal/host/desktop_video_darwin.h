#ifndef BOTORA_DESKTOP_VIDEO_DARWIN_H
#define BOTORA_DESKTOP_VIDEO_DARWIN_H

#include <stddef.h>
#include <stdint.h>

typedef struct {
    int x, y, width, height;
} botora_macos_rect;

enum {
    BOTORA_MACOS_PENDING = 0,
    BOTORA_MACOS_READY = 1,
    BOTORA_MACOS_CLOSED = 2,
    BOTORA_MACOS_UNAVAILABLE = -1,
    BOTORA_MACOS_NO_DISPLAY = -2,
    BOTORA_MACOS_SCREEN_PERMISSION = -3,
    BOTORA_MACOS_ENCODER_ERROR = -4,
    BOTORA_MACOS_STREAM_ERROR = -5,
    BOTORA_MACOS_STREAM_START_ERROR = -6,
};

void *botora_macos_open_video(int width, int height, int fps, int bitrate, int bgra, botora_macos_rect *bounds, int *status);
int botora_macos_wait_video(void *handle, int milliseconds);
int botora_macos_reserve_video_unit(void *handle);
int botora_macos_read_video(void *handle, uint8_t *bytes, size_t capacity);
void botora_macos_keyframe(void *handle);
int botora_macos_set_bitrate(void *handle, int bitrate);
int botora_macos_hardware_encoder(void *handle);
void botora_macos_stop_video(void *handle);
void botora_macos_release_video(void *handle);

enum { BOTORA_MOUSE_MOVE, BOTORA_MOUSE_DOWN, BOTORA_MOUSE_UP, BOTORA_MOUSE_DRAG };
int botora_macos_input_allowed(void);
int botora_macos_point_visible(int x, int y);
int botora_macos_cursor_position(int *x, int *y);
int botora_macos_mouse_event(int event, int button, int x, int y, int clicks);
int botora_macos_scroll(int x, int y, int dx, int dy);
int botora_macos_key_event(int key, int down, uint64_t flags, int modifier, const uint16_t *text, size_t text_length);

#endif
