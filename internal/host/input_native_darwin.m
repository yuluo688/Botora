//go:build darwin && cgo

#import "desktop_video_darwin.h"

#import <ApplicationServices/ApplicationServices.h>
#include <math.h>

int botora_macos_input_allowed(void) {
    return AXIsProcessTrusted();
}

int botora_macos_point_visible(int x, int y) {
    uint32_t count = 0;
    CGDirectDisplayID display;
    return CGGetDisplaysWithPoint(CGPointMake(x, y), 1, &display, &count) == kCGErrorSuccess && count > 0;
}

int botora_macos_cursor_position(int *x, int *y) {
    CGEventRef event = CGEventCreate(NULL);
    if (!event) {
        return 0;
    }
    CGPoint point = CGEventGetLocation(event);
    CFRelease(event);
    *x = (int)floor(point.x);
    *y = (int)floor(point.y);
    return 1;
}

static int post(CGEventRef event) {
    if (!event) {
        return 0;
    }
    CGEventPost(kCGHIDEventTap, event);
    CFRelease(event);
    return 1;
}

int botora_macos_mouse_event(int action, int button, int x, int y, int clicks) {
    const CGEventType down[] = {kCGEventLeftMouseDown, kCGEventRightMouseDown, kCGEventOtherMouseDown};
    const CGEventType up[] = {kCGEventLeftMouseUp, kCGEventRightMouseUp, kCGEventOtherMouseUp};
    const CGEventType drag[] = {kCGEventLeftMouseDragged, kCGEventRightMouseDragged, kCGEventOtherMouseDragged};
    CGEventType type = kCGEventMouseMoved;
    if (button == -1) {
        button = kCGMouseButtonLeft;
        for (int i = 0; i < 3; i++) {
            if (CGEventSourceButtonState(kCGEventSourceStateCombinedSessionState, (CGMouseButton)i)) {
                button = i;
                type = drag[i];
                break;
            }
        }
    }
    if (button < 0 || button > 2) {
        return 0;
    }
    if (action == BOTORA_MOUSE_DOWN) {
        type = down[button];
    } else if (action == BOTORA_MOUSE_UP) {
        type = up[button];
    } else if (action == BOTORA_MOUSE_DRAG) {
        type = drag[button];
    }
    CGEventRef event = CGEventCreateMouseEvent(NULL, type, CGPointMake(x, y), (CGMouseButton)button);
    if (event && clicks) {
        CGEventSetIntegerValueField(event, kCGMouseEventClickState, clicks);
    }
    return post(event);
}

int botora_macos_scroll(int x, int y, int dx, int dy) {
    // Quartz wheel 2 is positive to the left. Botora uses positive to the right.
    CGEventRef event = CGEventCreateScrollWheelEvent2(NULL, kCGScrollEventUnitLine, 2, dy, -dx, 0);
    if (event) {
        CGEventSetLocation(event, CGPointMake(x, y));
    }
    return post(event);
}

int botora_macos_key_event(int key, int down, uint64_t flags, int modifier, const uint16_t *text, size_t text_length) {
    CGEventRef event = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)key, down != 0);
    if (event) {
        if (modifier) {
            CGEventSetType(event, kCGEventFlagsChanged);
        }
        CGEventSetFlags(event, flags);
        if (text_length) {
            CGEventKeyboardSetUnicodeString(event, text_length, text);
        }
    }
    return post(event);
}
