//go:build cgo

#import <Cocoa/Cocoa.h>

extern void botora_stop_desktop_service(void);

@interface BotoraAppDelegate : NSObject <NSApplicationDelegate, NSMenuItemValidation>
@property(nonatomic, strong) NSURL *panelURL;
@property(nonatomic, copy) NSString *setupCode;
@property(nonatomic) BOOL stopping;
@property(nonatomic) BOOL stopped;
- (void)openPanel:(id)sender;
- (void)showSetupCode:(id)sender;
@end

static BotoraAppDelegate *botoraDelegate;

static void showAlert(NSString *title, NSString *message) {
    NSAlert *alert = [NSAlert new];
    alert.messageText = title;
    alert.informativeText = message;
    [alert addButtonWithTitle:@"确定"];
    [alert runModal];
}

@implementation BotoraAppDelegate
- (void)openPanel:(id)sender {
    if (self.panelURL && !self.stopping && ![[NSWorkspace sharedWorkspace] openURL:self.panelURL]) {
        showAlert(@"无法打开浏览器", self.panelURL.absoluteString);
    }
}

- (void)showSetupCode:(id)sender {
    NSAlert *alert = [NSAlert new];
    alert.messageText = @"远程初始化码";
    alert.informativeText = [NSString stringWithFormat:@"在远程网页首次设置管理员时输入此码。\n\n%@", self.setupCode];
    [alert addButtonWithTitle:@"复制初始化码"];
    [alert addButtonWithTitle:@"关闭"];
    if ([alert runModal] == NSAlertFirstButtonReturn) {
        NSPasteboard *clipboard = [NSPasteboard generalPasteboard];
        [clipboard clearContents];
        [clipboard setString:self.setupCode forType:NSPasteboardTypeString];
    }
}

- (BOOL)validateMenuItem:(NSMenuItem *)item {
    if (item.action == @selector(showSetupCode:)) {
        return self.setupCode.length > 0 && !self.stopping;
    }
    return self.panelURL != nil && !self.stopping;
}

- (BOOL)applicationShouldHandleReopen:(NSApplication *)sender hasVisibleWindows:(BOOL)hasVisibleWindows {
    [self openPanel:sender];
    return NO;
}

- (NSApplicationTerminateReply)applicationShouldTerminate:(NSApplication *)sender {
    if (self.stopped) {
        return NSTerminateNow;
    }
    if (!self.stopping) {
        self.stopping = YES;
        botora_stop_desktop_service();
    }
    return NSTerminateLater;
}
@end

int botora_is_app_bundle(void) {
    @autoreleasepool {
        return [[NSBundle mainBundle].bundleIdentifier isEqualToString:@"io.github.yuluo688.botora"];
    }
}

void botora_run_app(void) {
    @autoreleasepool {
        NSApplication *app = [NSApplication sharedApplication];
        botoraDelegate = [BotoraAppDelegate new];
        app.delegate = botoraDelegate;
        [app setActivationPolicy:NSApplicationActivationPolicyRegular];

        NSMenu *menuBar = [NSMenu new];
        NSMenuItem *appItem = [NSMenuItem new];
        [menuBar addItem:appItem];
        NSMenu *appMenu = [[NSMenu alloc] initWithTitle:@"Botora"];
        NSMenuItem *panel = [appMenu addItemWithTitle:@"打开 Botora" action:@selector(openPanel:) keyEquivalent:@"o"];
        panel.target = botoraDelegate;
        NSMenuItem *setup = [appMenu addItemWithTitle:@"远程初始化码…" action:@selector(showSetupCode:) keyEquivalent:@""];
        setup.target = botoraDelegate;
        [appMenu addItem:[NSMenuItem separatorItem]];
        NSMenuItem *quit = [appMenu addItemWithTitle:@"退出 Botora" action:@selector(terminate:) keyEquivalent:@"q"];
        quit.target = app;
        appItem.submenu = appMenu;
        app.mainMenu = menuBar;
        [app run];
    }
}

void botora_app_ready(const char *origin, const char *setup_code) {
    @autoreleasepool {
        NSURL *url = [NSURL URLWithString:[NSString stringWithUTF8String:origin]];
        NSString *code = [NSString stringWithUTF8String:setup_code];
        dispatch_async(dispatch_get_main_queue(), ^{
            botoraDelegate.panelURL = url;
            botoraDelegate.setupCode = code;
            [botoraDelegate openPanel:nil];
        });
    }
}

void botora_app_finished(const char *message) {
    @autoreleasepool {
        NSString *error = message ? [NSString stringWithUTF8String:message] : nil;
        dispatch_async(dispatch_get_main_queue(), ^{
            botoraDelegate.stopped = YES;
            if (botoraDelegate.stopping) {
                [NSApp replyToApplicationShouldTerminate:YES];
                return;
            }
            if (error.length > 0) {
                showAlert(@"Botora 启动失败", error);
            }
            [NSApp terminate:nil];
        });
    }
}
