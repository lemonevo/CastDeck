//go:build darwin && cgo

#import <Cocoa/Cocoa.h>
#import "tray_darwin.h"

extern void goTrayAction(const char *action);

@interface MacastTrayDelegate : NSObject <NSApplicationDelegate>
@property (strong, nonatomic) NSStatusItem *statusItem;
@property (strong, nonatomic) NSData *iconData;
@property (copy, nonatomic) NSString *menuJSON;
- (void)rebuildMenuFromJSON:(NSString *)jsonStr;
@end

static MacastTrayDelegate *gTrayDelegate = nil;

@implementation MacastTrayDelegate

- (void)applicationDidFinishLaunching:(NSNotification *)notification {
    NSStatusBar *bar = [NSStatusBar systemStatusBar];
    self.statusItem = [bar statusItemWithLength:NSVariableStatusItemLength];
    if (self.menuJSON != nil) {
        [self rebuildMenuFromJSON:self.menuJSON];
    }
}

- (void)applyIconMode:(NSInteger)iconMode tooltip:(NSString *)tooltip {
    if (self.statusItem == nil) {
        return;
    }
    if (self.iconData.length > 0) {
        NSImage *img = [[NSImage alloc] initWithData:self.iconData];
        if (img != nil) {
            [img setSize:NSMakeSize(18, 18)];
            [img setTemplate:(iconMode != 1)];
            self.statusItem.button.image = img;
            self.statusItem.button.title = @"";
        } else {
            self.statusItem.button.title = @"Macast";
        }
    } else {
        self.statusItem.button.title = @"Macast";
    }
    self.statusItem.button.toolTip = tooltip ?: @"Macast RTX (Go)";
}

- (NSMenuItem *)makeActionItem:(NSString *)title actionKey:(NSString *)actionKey checked:(BOOL)checked keyEquiv:(NSString *)keyEquiv {
    NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:title action:@selector(onMenuAction:) keyEquivalent:(keyEquiv ?: @"")];
    [item setTarget:self];
    [item setRepresentedObject:actionKey];
    [item setState:(checked ? NSControlStateValueOn : NSControlStateValueOff)];
    return item;
}

- (NSMenuItem *)makeSubmenuItem:(NSString *)title submenu:(NSMenu *)submenu {
    NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:title action:nil keyEquivalent:@""];
    [item setSubmenu:submenu];
    return item;
}

- (void)rebuildMenuFromJSON:(NSString *)jsonStr {
    if (self.statusItem == nil || jsonStr == nil) {
        return;
    }
    NSData *data = [jsonStr dataUsingEncoding:NSUTF8StringEncoding];
    if (data == nil) {
        return;
    }
    NSError *err = nil;
    NSDictionary *state = [NSJSONSerialization JSONObjectWithData:data options:0 error:&err];
    if (![state isKindOfClass:[NSDictionary class]]) {
        return;
    }

    NSString *headerTitle = state[@"header_title"] ?: @"Macast RTX (Go)";
    NSString *addrLine = state[@"addr_line"] ?: @"";
    NSInteger iconMode = [state[@"menubar_icon"] integerValue];
    [self applyIconMode:iconMode tooltip:headerTitle];

    BOOL isEN = [state[@"is_en"] boolValue];

    NSMenu *menu = [[NSMenu alloc] init];
    [menu setAutoenablesItems:NO];

    NSMenuItem *hdr = [[NSMenuItem alloc] initWithTitle:headerTitle action:nil keyEquivalent:@""];
    [hdr setEnabled:NO];
    [menu addItem:hdr];

    if (addrLine.length > 0) {
        NSArray *addrList = [state[@"addr_list"] isKindOfClass:[NSArray class]] ? state[@"addr_list"] : @[];
        if (addrList.count > 1) {
            NSMenu *addrSub = [[NSMenu alloc] init];
            for (NSString *entry in addrList) {
                [addrSub addItem:[self makeActionItem:entry actionKey:[NSString stringWithFormat:@"copy:%@", entry] checked:NO keyEquiv:@""]];
            }
            [menu addItem:[self makeSubmenuItem:addrLine submenu:addrSub]];
        } else {
            NSMenuItem *addrItem = [[NSMenuItem alloc] initWithTitle:addrLine action:nil keyEquivalent:@""];
            [addrItem setEnabled:NO];
            [menu addItem:addrItem];
        }
    }
    [menu addItem:[NSMenuItem separatorItem]];

    NSMenu *rendererSub = [[NSMenu alloc] init];
    NSString *activeRenderer = state[@"active_renderer"] ?: @"MPV";
    NSArray *renderers = [state[@"renderers"] isKindOfClass:[NSArray class]] ? state[@"renderers"] : @[@"MPV"];
    for (NSString *r in renderers) {
        [rendererSub addItem:[self makeActionItem:r actionKey:[NSString stringWithFormat:@"renderer:%@", r] checked:[r isEqualToString:activeRenderer] keyEquiv:@""]];
    }
    [menu addItem:[self makeSubmenuItem:(isEN ? @"Select Renderer" : @"选择播放器") submenu:rendererSub]];

    NSMenu *protoSub = [[NSMenu alloc] init];
    NSString *activeProtocol = state[@"active_protocol"] ?: @"DLNA";
    NSArray *protocols = [state[@"protocols"] isKindOfClass:[NSArray class]] ? state[@"protocols"] : @[@"DLNA"];
    for (NSString *p in protocols) {
        [protoSub addItem:[self makeActionItem:p actionKey:[NSString stringWithFormat:@"protocol:%@", p] checked:[p isEqualToString:activeProtocol] keyEquiv:@""]];
    }
    [menu addItem:[self makeSubmenuItem:(isEN ? @"Select Protocol" : @"选择协议") submenu:protoSub]];

    NSMenu *extraSub = [[NSMenu alloc] init];
    NSArray *parallelProtos = [state[@"parallel_protocols"] isKindOfClass:[NSArray class]] ? state[@"parallel_protocols"] : @[];
    NSArray *extraProtos = [state[@"extra_protocols"] isKindOfClass:[NSArray class]] ? state[@"extra_protocols"] : @[];
    for (NSString *p in parallelProtos) {
        BOOL enabled = [extraProtos containsObject:p];
        [extraSub addItem:[self makeActionItem:p actionKey:[NSString stringWithFormat:@"extra:%@", p] checked:enabled keyEquiv:@""]];
    }
    [menu addItem:[self makeSubmenuItem:(isEN ? @"Parallel Protocols" : @"并行协议") submenu:extraSub]];

    [menu addItem:[NSMenuItem separatorItem]];

    NSMenuItem *playerHdr = [[NSMenuItem alloc] initWithTitle:(isEN ? @"Player Settings" : @"播放器相关设置") action:nil keyEquivalent:@""];
    [playerHdr setEnabled:NO];
    [menu addItem:playerHdr];

    NSMenu *posSub = [[NSMenu alloc] init];
    NSInteger curPos = [state[@"player_position"] integerValue];
    NSArray *posLabels = isEN
        ? @[@"Top Left", @"Bottom Left", @"Top Right", @"Bottom Right", @"Center"]
        : @[@"左上", @"左下", @"右上", @"右下", @"居中"];
    for (NSUInteger i = 0; i < posLabels.count; i++) {
        [posSub addItem:[self makeActionItem:posLabels[i] actionKey:[NSString stringWithFormat:@"pos:%lu", (unsigned long)i] checked:(curPos == (NSInteger)i) keyEquiv:@""]];
    }
    [menu addItem:[self makeSubmenuItem:(isEN ? @"Player Position" : @"播放器位置") submenu:posSub]];

    NSMenu *sizeSub = [[NSMenu alloc] init];
    NSInteger curSize = [state[@"player_size"] integerValue];
    NSArray *sizeLabels = isEN
        ? @[@"Small", @"Normal", @"Large", @"Fullscreen", @"Auto"]
        : @[@"小", @"标准", @"大", @"全屏", @"自动"];
    for (NSUInteger i = 0; i < sizeLabels.count; i++) {
        [sizeSub addItem:[self makeActionItem:sizeLabels[i] actionKey:[NSString stringWithFormat:@"size:%lu", (unsigned long)i] checked:(curSize == (NSInteger)i) keyEquiv:@""]];
    }
    [menu addItem:[self makeSubmenuItem:(isEN ? @"Player Size" : @"播放器大小") submenu:sizeSub]];

    BOOL hw = [state[@"player_hw"] boolValue];
    BOOL ontop = [state[@"player_ontop"] boolValue];
    [menu addItem:[self makeActionItem:(isEN ? @"Hardware Decoding" : @"硬件解码") actionKey:@"toggle:hw" checked:hw keyEquiv:@""]];
    [menu addItem:[self makeActionItem:(isEN ? @"Always on Top" : @"播放器窗口置顶") actionKey:@"toggle:ontop" checked:ontop keyEquiv:@""]];
    [menu addItem:[self makeActionItem:(isEN ? @"Stop Playback" : @"停止播放") actionKey:@"action:stop" checked:NO keyEquiv:@""]];

    [menu addItem:[NSMenuItem separatorItem]];

    NSMenu *iconSub = [[NSMenu alloc] init];
    NSArray *iconLabels = isEN
        ? @[@"Auto (Template)", @"Color Icon", @"Monochrome"]
        : @[@"自动（自适应）", @"彩色图标", @"黑白模板"];
    for (NSUInteger i = 0; i < iconLabels.count; i++) {
        [iconSub addItem:[self makeActionItem:iconLabels[i] actionKey:[NSString stringWithFormat:@"icon:%lu", (unsigned long)i] checked:(iconMode == (NSInteger)i) keyEquiv:@""]];
    }
    [menu addItem:[self makeSubmenuItem:(isEN ? @"Menubar Icon" : @"状态栏图标") submenu:iconSub]];

    NSMenu *langSub = [[NSMenu alloc] init];
    NSString *curLang = state[@"language"] ?: @"auto";
    [langSub addItem:[self makeActionItem:(isEN ? @"Auto" : @"自动") actionKey:@"lang:auto" checked:[curLang isEqualToString:@"auto"] keyEquiv:@""]];
    [langSub addItem:[self makeActionItem:@"简体中文" actionKey:@"lang:zh_CN" checked:[curLang isEqualToString:@"zh_CN"] keyEquiv:@""]];
    [langSub addItem:[self makeActionItem:@"English" actionKey:@"lang:en_US" checked:[curLang isEqualToString:@"en_US"] keyEquiv:@""]];
    [menu addItem:[self makeSubmenuItem:(isEN ? @"Language" : @"语言") submenu:langSub]];

    BOOL startAtLogin = [state[@"start_at_login"] boolValue];
    BOOL checkUpdate = [state[@"check_update"] boolValue];
    [menu addItem:[self makeActionItem:(isEN ? @"Start at Login" : @"开机自启") actionKey:@"toggle:autostart" checked:startAtLogin keyEquiv:@""]];
    [menu addItem:[self makeActionItem:(isEN ? @"Check Updates Automatically" : @"自动检查更新") actionKey:@"toggle:update" checked:checkUpdate keyEquiv:@""]];
    [menu addItem:[self makeActionItem:(isEN ? @"Open Config Directory" : @"打开配置目录") actionKey:@"action:open_config" checked:NO keyEquiv:@""]];
    [menu addItem:[self makeActionItem:(isEN ? @"Advanced Settings" : @"高级设置") actionKey:@"action:settings" checked:NO keyEquiv:@","]];

    [menu addItem:[NSMenuItem separatorItem]];

    [menu addItem:[self makeActionItem:(isEN ? @"Check for Updates" : @"检查更新") actionKey:@"action:check_update" checked:NO keyEquiv:@""]];
    [menu addItem:[self makeActionItem:(isEN ? @"Help" : @"帮助") actionKey:@"action:help" checked:NO keyEquiv:@""]];

    [menu addItem:[NSMenuItem separatorItem]];
    [menu addItem:[self makeActionItem:(isEN ? @"Quit Macast" : @"退出 Macast") actionKey:@"action:quit" checked:NO keyEquiv:@"q"]];

    self.statusItem.menu = menu;
}

- (void)onMenuAction:(NSMenuItem *)sender {
    NSString *actionKey = sender.representedObject;
    if ([actionKey isKindOfClass:[NSString class]] && actionKey.length > 0) {
        goTrayAction([actionKey UTF8String]);
    }
}

@end

void macastTrayRun(const void *iconBytes, size_t iconLen, const char *menuJSON) {
    @autoreleasepool {
        NSApplication *app = [NSApplication sharedApplication];
        [app setActivationPolicy:NSApplicationActivationPolicyAccessory];
        MacastTrayDelegate *delegate = [[MacastTrayDelegate alloc] init];
        if (iconBytes != NULL && iconLen > 0) {
            delegate.iconData = [NSData dataWithBytes:iconBytes length:iconLen];
            NSImage *appImg = [[NSImage alloc] initWithData:delegate.iconData];
            if (appImg != nil) {
                [app setApplicationIconImage:appImg];
            }
        }
        if (menuJSON != NULL) {
            delegate.menuJSON = [NSString stringWithUTF8String:menuJSON];
        }
        gTrayDelegate = delegate;
        [app setDelegate:delegate];
        [app run];
    }
}

void macastTrayUpdate(const char *menuJSON) {
    if (menuJSON == NULL) {
        return;
    }
    NSString *jsonCopy = [NSString stringWithUTF8String:menuJSON];
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gTrayDelegate != nil && jsonCopy != nil) {
            gTrayDelegate.menuJSON = jsonCopy;
            [gTrayDelegate rebuildMenuFromJSON:jsonCopy];
        }
    });
}

void macastTrayAlert(const char *title, const char *message, const char *openURL) {
    NSString *nsTitle = title ? [NSString stringWithUTF8String:title] : @"Macast RTX (Go)";
    NSString *nsMsg = message ? [NSString stringWithUTF8String:message] : @"";
    NSString *nsURL = openURL ? [NSString stringWithUTF8String:openURL] : nil;
    dispatch_async(dispatch_get_main_queue(), ^{
        [NSApp activateIgnoringOtherApps:YES];
        NSAlert *alert = [[NSAlert alloc] init];
        [alert setAlertStyle:NSAlertStyleInformational];
        [alert setMessageText:nsTitle];
        [alert setInformativeText:nsMsg];
        if (nsURL.length > 0) {
            [alert addButtonWithTitle:@"前往下载 / 打开"];
            [alert addButtonWithTitle:@"关闭"];
        } else {
            [alert addButtonWithTitle:@"确定"];
        }
        NSModalResponse resp = [alert runModal];
        if (nsURL.length > 0 && resp == NSAlertFirstButtonReturn) {
            NSURL *u = [NSURL URLWithString:nsURL];
            if (u != nil) {
                [[NSWorkspace sharedWorkspace] openURL:u];
            }
        }
    });
}

void macastTrayStop(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (NSApp != nil) {
            [NSApp terminate:nil];
        }
    });
}
