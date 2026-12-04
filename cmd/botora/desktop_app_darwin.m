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

static NSString *botoraLangTag(void) {
    NSString *lang = [NSLocale preferredLanguages].firstObject.lowercaseString;
    if ([lang hasPrefix:@"zh-hant"] || [lang hasPrefix:@"zh-tw"] || [lang hasPrefix:@"zh-hk"] || [lang hasPrefix:@"zh-mo"]) {
        return @"zh-TW";
    }
    if ([lang hasPrefix:@"zh"]) {
        return @"zh-CN";
    }
    if ([lang hasPrefix:@"ja"]) {
        return @"ja";
    }
    return @"en";
}

static NSString *botoraText(NSString *zhCN, NSString *zhTW, NSString *en, NSString *ja) {
    NSString *lang = botoraLangTag();
    if ([lang isEqualToString:@"zh-TW"]) {
        return zhTW;
    }
    if ([lang isEqualToString:@"zh-CN"]) {
        return zhCN;
    }
    if ([lang isEqualToString:@"ja"]) {
        return ja;
    }
    return en;
}

static void showAlert(NSString *title, NSString *message) {
    NSAlert *alert = [NSAlert new];
    alert.messageText = title;
    alert.informativeText = message;
    [alert addButtonWithTitle:botoraText(@"确定", @"確定", @"OK", @"OK")];
    [alert runModal];
}

@implementation BotoraAppDelegate
- (void)openPanel:(id)sender {
    if (self.panelURL && !self.stopping && ![[NSWorkspace sharedWorkspace] openURL:self.panelURL]) {
        showAlert(botoraText(@"无法打开浏览器", @"無法開啟瀏覽器", @"Unable to Open Browser", @"ブラウザを開けません"), self.panelURL.absoluteString);
    }
}

- (void)showSetupCode:(id)sender {
    NSAlert *alert = [NSAlert new];
    alert.messageText = botoraText(@"远程初始化码", @"遠端初始化碼", @"Remote Setup Code", @"リモートセットアップコード");
    NSString *fmt = botoraText(
        @"在远程网页首次设置管理员时输入此码。\n\n%@",
        @"在遠端網頁首次設定管理員時輸入此碼。\n\n%@",
        @"Enter this code when setting up the administrator on the remote web page.\n\n%@",
        @"リモート Web ページで管理者を設定する際にこのコードを入力してください。\n\n%@"
    );
    alert.informativeText = [NSString stringWithFormat:fmt, self.setupCode];
    [alert addButtonWithTitle:botoraText(@"复制初始化码", @"複製初始化碼", @"Copy Setup Code", @"コードをコピー")];
    [alert addButtonWithTitle:botoraText(@"关闭", @"關閉", @"Close", @"閉じる")];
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
        NSMenuItem *panel = [appMenu addItemWithTitle:botoraText(@"打开 Botora", @"開啟 Botora", @"Open Botora", @"Botora を開く") action:@selector(openPanel:) keyEquivalent:@"o"];
        panel.target = botoraDelegate;
        NSMenuItem *setup = [appMenu addItemWithTitle:botoraText(@"远程初始化码…", @"遠端初始化碼…", @"Remote Setup Code…", @"リモートセットアップコード…") action:@selector(showSetupCode:) keyEquivalent:@""];
        setup.target = botoraDelegate;
        [appMenu addItem:[NSMenuItem separatorItem]];
        NSMenuItem *quit = [appMenu addItemWithTitle:botoraText(@"退出 Botora", @"結束 Botora", @"Quit Botora", @"Botora を終了") action:@selector(terminate:) keyEquivalent:@"q"];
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
                showAlert(botoraText(@"Botora 启动失败", @"Botora 啟動失敗", @"Botora Failed to Start", @"Botora の起動に失敗しました"), error);
            }
            [NSApp terminate:nil];
        });
    }
}
