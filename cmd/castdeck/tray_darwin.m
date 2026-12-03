//go:build darwin && cgo

#import <Cocoa/Cocoa.h>
#import "tray_darwin.h"

extern void goTrayAction(const char *action);

@interface MacastStayOpenItemView : NSView
@property (copy, nonatomic) NSString *titleText;
@property (copy, nonatomic) NSString *actionKey;
@property (copy, nonatomic) NSString *groupKey;
@property (assign, nonatomic) BOOL checked;
@property (assign, nonatomic) BOOL hovered;
@property (copy, nonatomic) void (^onClick)(MacastStayOpenItemView *sender);
+ (CGFloat)preferredWidthForTitle:(NSString *)title;
@end

@implementation MacastStayOpenItemView

+ (NSFont *)menuLabelFont {
    return [NSFont menuFontOfSize:13.0];
}

+ (CGFloat)preferredWidthForTitle:(NSString *)title {
    NSDictionary *attrs = @{ NSFontAttributeName: [self menuLabelFont] };
    NSSize sz = [title sizeWithAttributes:attrs];
    return ceil(24.0 + sz.width + 20.0);
}

- (instancetype)initWithTitle:(NSString *)title
                    actionKey:(NSString *)actionKey
                     groupKey:(NSString *)groupKey
                      checked:(BOOL)checked
                        width:(CGFloat)width {
    self = [super initWithFrame:NSMakeRect(0, 0, MAX(width, 160.0), 22.0)];
    if (self) {
        _titleText = [title copy];
        _actionKey = [actionKey copy];
        _groupKey = [groupKey copy];
        _checked = checked;
        self.autoresizingMask = NSViewWidthSizable;
    }
    return self;
}

- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    for (NSTrackingArea *area in [self.trackingAreas copy]) {
        [self removeTrackingArea:area];
    }
    NSTrackingAreaOptions opts = NSTrackingMouseEnteredAndExited | NSTrackingActiveAlways | NSTrackingInVisibleRect;
    NSTrackingArea *area = [[NSTrackingArea alloc] initWithRect:self.bounds options:opts owner:self userInfo:nil];
    [self addTrackingArea:area];
}

- (void)viewWillMoveToWindow:(NSWindow *)newWindow {
    [super viewWillMoveToWindow:newWindow];
    if (newWindow == nil && self.hovered) {
        self.hovered = NO;
        [self setNeedsDisplay:YES];
    }
}

- (void)mouseEntered:(NSEvent *)event {
    self.hovered = YES;
    [self setNeedsDisplay:YES];
}

- (void)mouseExited:(NSEvent *)event {
    self.hovered = NO;
    [self setNeedsDisplay:YES];
}

- (BOOL)acceptsFirstMouse:(NSEvent *)event {
    return YES;
}

- (void)mouseDown:(NSEvent *)event {
    // Keep tracking so mouseUp fires without dismissing the enclosing NSMenu.
}

- (void)mouseUp:(NSEvent *)event {
    NSPoint pt = [self convertPoint:event.locationInWindow fromView:nil];
    if (!NSPointInRect(pt, self.bounds)) {
        return;
    }
    if (self.onClick) {
        self.onClick(self);
    }
}

- (void)drawRect:(NSRect)dirtyRect {
    [super drawRect:dirtyRect];

    if (self.hovered) {
        NSRect bgRect = NSInsetRect(self.bounds, 5.0, 0.5);
        NSBezierPath *path = [NSBezierPath bezierPathWithRoundedRect:bgRect xRadius:5.0 yRadius:5.0];
        [[NSColor selectedContentBackgroundColor] setFill];
        [path fill];
    }

    NSColor *textColor = self.hovered ? [NSColor alternateSelectedControlTextColor] : [NSColor labelColor];
    NSFont *font = [MacastStayOpenItemView menuLabelFont];

    if (self.checked) {
        NSDictionary *checkAttrs = @{
            NSFontAttributeName: [NSFont systemFontOfSize:12.5 weight:NSFontWeightSemibold],
            NSForegroundColorAttributeName: textColor,
        };
        NSSize csz = [@"✓" sizeWithAttributes:checkAttrs];
        CGFloat cy = floor((NSHeight(self.bounds) - csz.height) / 2.0);
        [@"✓" drawAtPoint:NSMakePoint(9.0, cy) withAttributes:checkAttrs];
    }

    NSDictionary *attrs = @{
        NSFontAttributeName: font,
        NSForegroundColorAttributeName: textColor,
    };
    NSSize tsz = [self.titleText sizeWithAttributes:attrs];
    CGFloat ty = floor((NSHeight(self.bounds) - tsz.height) / 2.0);
    [self.titleText drawAtPoint:NSMakePoint(24.0, ty) withAttributes:attrs];
}

@end

@interface MacastTrayDelegate : NSObject <NSApplicationDelegate, NSMenuDelegate>
@property (strong, nonatomic) NSStatusItem *statusItem;
@property (strong, nonatomic) NSData *iconData;
@property (copy, nonatomic) NSString *menuJSON;
@property (copy, nonatomic) NSString *pendingMenuJSON;
@property (strong, nonatomic) NSMenu *rootMenu;
@property (strong, nonatomic) NSMutableDictionary<NSString *, NSMutableArray<MacastStayOpenItemView *> *> *groupViews;
@property (assign, nonatomic) BOOL isMenuOpen;
@property (assign, nonatomic) NSInteger currentIconMode;
@property (assign, nonatomic) BOOL hasIconMode;
- (void)rebuildMenuFromJSON:(NSString *)jsonStr;
- (void)applyIconOnlyFromJSON:(NSString *)jsonStr;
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
    if (!self.hasIconMode || self.currentIconMode != iconMode) {
        self.currentIconMode = iconMode;
        self.hasIconMode = YES;
        if (self.iconData.length > 0) {
            NSImage *img = [[NSImage alloc] initWithData:self.iconData];
            if (img != nil) {
                [img setSize:NSMakeSize(18, 18)];
                [img setTemplate:(iconMode != 1)];
                self.statusItem.button.image = img;
                self.statusItem.button.title = @"";
            } else {
                self.statusItem.button.title = @"CastDeck";
            }
        } else {
            self.statusItem.button.title = @"CastDeck";
        }
    }
    self.statusItem.button.toolTip = tooltip ?: @"CastDeck";
}

- (void)applyIconOnlyFromJSON:(NSString *)jsonStr {
    if (self.statusItem == nil || jsonStr == nil) {
        return;
    }
    NSData *data = [jsonStr dataUsingEncoding:NSUTF8StringEncoding];
    if (data == nil) {
        return;
    }
    NSDictionary *state = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    if (![state isKindOfClass:[NSDictionary class]]) {
        return;
    }
    NSString *headerTitle = state[@"header_title"] ?: @"CastDeck";
    NSInteger iconMode = [state[@"menubar_icon"] integerValue];
    if (self.hasIconMode && self.currentIconMode == iconMode) {
        return;
    }
    [self applyIconMode:iconMode tooltip:headerTitle];
}

- (NSMenuItem *)makeActionItem:(NSString *)title actionKey:(NSString *)actionKey checked:(BOOL)checked keyEquiv:(NSString *)keyEquiv {
    NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:title action:@selector(onMenuAction:) keyEquivalent:(keyEquiv ?: @"")];
    [item setTarget:self];
    [item setRepresentedObject:actionKey];
    [item setState:(checked ? NSControlStateValueOn : NSControlStateValueOff)];
    return item;
}

- (NSMenuItem *)makeStayOpenItem:(NSString *)title
                       actionKey:(NSString *)actionKey
                        groupKey:(NSString *)groupKey
                         checked:(BOOL)checked {
    CGFloat w = [MacastStayOpenItemView preferredWidthForTitle:title];
    MacastStayOpenItemView *view = [[MacastStayOpenItemView alloc] initWithTitle:title
                                                                       actionKey:actionKey
                                                                        groupKey:groupKey
                                                                         checked:checked
                                                                           width:w];
    __weak typeof(self) weakSelf = self;
    view.onClick = ^(MacastStayOpenItemView *sender) {
        [weakSelf handleStayOpenClick:sender];
    };
    if (groupKey.length > 0) {
        NSMutableArray<MacastStayOpenItemView *> *arr = self.groupViews[groupKey];
        if (arr == nil) {
            arr = [NSMutableArray array];
            self.groupViews[groupKey] = arr;
        }
        [arr addObject:view];
    }
    NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:title action:nil keyEquivalent:@""];
    item.view = view;
    return item;
}

- (void)normalizeStayOpenWidthsInMenu:(NSMenu *)menu {
    CGFloat maxWidth = 160.0;
    BOOL hasStayOpen = NO;
    for (NSMenuItem *item in menu.itemArray) {
        if ([item.view isKindOfClass:[MacastStayOpenItemView class]]) {
            hasStayOpen = YES;
            MacastStayOpenItemView *v = (MacastStayOpenItemView *)item.view;
            CGFloat w = [MacastStayOpenItemView preferredWidthForTitle:v.titleText];
            if (w > maxWidth) {
                maxWidth = w;
            }
        } else if (!item.isSeparatorItem && item.title.length > 0) {
            CGFloat w = [MacastStayOpenItemView preferredWidthForTitle:item.title] + (item.hasSubmenu ? 16.0 : 0.0);
            if (w > maxWidth) {
                maxWidth = w;
            }
        }
    }
    NSImage *blankStateImg = hasStayOpen ? [[NSImage alloc] initWithSize:NSMakeSize(10.0, 10.0)] : nil;
    for (NSMenuItem *item in menu.itemArray) {
        if ([item.view isKindOfClass:[MacastStayOpenItemView class]]) {
            NSRect f = item.view.frame;
            f.size.width = maxWidth;
            item.view.frame = f;
        } else if (hasStayOpen && !item.isSeparatorItem && item.state == NSControlStateValueOff) {
            // Reserve the native checkmark column on standard items so all labels
            // align vertically with stay-open checkmark rows.
            item.offStateImage = blankStateImg;
        }
    }
}

- (void)handleStayOpenClick:(MacastStayOpenItemView *)sender {
    NSString *group = sender.groupKey;
    if ([group isEqualToString:@"protocol"]) {
        NSArray<MacastStayOpenItemView *> *peers = self.groupViews[group];
        NSInteger checkedCount = 0;
        for (MacastStayOpenItemView *v in peers) {
            if (v.checked) {
                checkedCount++;
            }
        }
        // Keep at least one protocol enabled (matches Go SetProtocolEnabled).
        if (sender.checked && checkedCount <= 1) {
            return;
        }
        sender.checked = !sender.checked;
        [sender setNeedsDisplay:YES];
    } else if (group.length > 0) {
        if (sender.checked) {
            return;
        }
        for (MacastStayOpenItemView *v in self.groupViews[group]) {
            BOOL next = (v == sender);
            if (v.checked != next) {
                v.checked = next;
                [v setNeedsDisplay:YES];
            }
        }
    } else {
        sender.checked = !sender.checked;
        [sender setNeedsDisplay:YES];
    }

    if (sender.actionKey.length > 0) {
        goTrayAction([sender.actionKey UTF8String]);
    }
}

- (NSMenuItem *)makeSubmenuItem:(NSString *)title submenu:(NSMenu *)submenu {
    NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:title action:nil keyEquivalent:@""];
    [item setSubmenu:submenu];
    return item;
}

- (void)menuWillOpen:(NSMenu *)menu {
    if (menu == self.rootMenu) {
        self.isMenuOpen = YES;
    }
}

- (void)menuDidClose:(NSMenu *)menu {
    if (menu == self.rootMenu) {
        self.isMenuOpen = NO;
        if (self.pendingMenuJSON != nil) {
            NSString *next = self.pendingMenuJSON;
            self.pendingMenuJSON = nil;
            self.menuJSON = next;
            [self rebuildMenuFromJSON:next];
        }
    }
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

    self.groupViews = [NSMutableDictionary dictionary];

    NSString *headerTitle = state[@"header_title"] ?: @"CastDeck";
    NSString *addrLine = state[@"addr_line"] ?: @"";
    NSInteger iconMode = [state[@"menubar_icon"] integerValue];
    [self applyIconMode:iconMode tooltip:headerTitle];

    BOOL isEN = [state[@"is_en"] boolValue];

    NSMenu *menu = [[NSMenu alloc] init];
    [menu setAutoenablesItems:NO];
    [menu setDelegate:self];

    // Top-level order: 关于 | 检查更新 / 设置 | 更多 | 投屏 / 播放 | 退出
    [menu addItem:[self makeActionItem:(isEN ? @"About CastDeck" : @"关于 CastDeck") actionKey:@"action:about" checked:NO keyEquiv:@""]];
    [menu addItem:[NSMenuItem separatorItem]];
    [menu addItem:[self makeActionItem:(isEN ? @"Check for Updates" : @"检查更新") actionKey:@"action:check_update" checked:NO keyEquiv:@""]];
    [menu addItem:[self makeActionItem:(isEN ? @"Settings" : @"设置") actionKey:@"action:settings" checked:NO keyEquiv:@","]];
    [menu addItem:[NSMenuItem separatorItem]];

    // 更多：状态栏图标 / 语言 / 开机自启 / 自动检查更新 / 打开配置目录 / 帮助
    NSMenu *moreSub = [[NSMenu alloc] init];
    NSMenu *iconSub = [[NSMenu alloc] init];
    NSArray *iconLabels = isEN
        ? @[@"Auto (Template)", @"Color Icon", @"Monochrome"]
        : @[@"自动（自适应）", @"彩色图标", @"黑白模板"];
    for (NSUInteger i = 0; i < iconLabels.count; i++) {
        [iconSub addItem:[self makeStayOpenItem:iconLabels[i] actionKey:[NSString stringWithFormat:@"icon:%lu", (unsigned long)i] groupKey:@"icon" checked:(iconMode == (NSInteger)i)]];
    }
    [self normalizeStayOpenWidthsInMenu:iconSub];
    [moreSub addItem:[self makeSubmenuItem:(isEN ? @"Menubar Icon" : @"状态栏图标") submenu:iconSub]];

    NSMenu *langSub = [[NSMenu alloc] init];
    NSString *curLang = state[@"language"] ?: @"auto";
    [langSub addItem:[self makeStayOpenItem:(isEN ? @"Auto" : @"自动") actionKey:@"lang:auto" groupKey:@"lang" checked:[curLang isEqualToString:@"auto"]]];
    [langSub addItem:[self makeStayOpenItem:@"简体中文" actionKey:@"lang:zh_CN" groupKey:@"lang" checked:[curLang isEqualToString:@"zh_CN"]]];
    [langSub addItem:[self makeStayOpenItem:@"English" actionKey:@"lang:en_US" groupKey:@"lang" checked:[curLang isEqualToString:@"en_US"]]];
    [self normalizeStayOpenWidthsInMenu:langSub];
    [moreSub addItem:[self makeSubmenuItem:(isEN ? @"Language" : @"语言") submenu:langSub]];
    [moreSub addItem:[NSMenuItem separatorItem]];

    BOOL startAtLogin = [state[@"start_at_login"] boolValue];
    BOOL checkUpdate = [state[@"check_update"] boolValue];
    [moreSub addItem:[self makeStayOpenItem:(isEN ? @"Start at Login" : @"开机自启") actionKey:@"toggle:autostart" groupKey:nil checked:startAtLogin]];
    [moreSub addItem:[self makeStayOpenItem:(isEN ? @"Check Updates Automatically" : @"自动检查更新") actionKey:@"toggle:update" groupKey:nil checked:checkUpdate]];
    [moreSub addItem:[NSMenuItem separatorItem]];
    [moreSub addItem:[self makeActionItem:(isEN ? @"Open Config Directory" : @"打开配置目录") actionKey:@"action:open_config" checked:NO keyEquiv:@""]];
    [moreSub addItem:[self makeActionItem:(isEN ? @"Help" : @"帮助") actionKey:@"action:help" checked:NO keyEquiv:@""]];
    [self normalizeStayOpenWidthsInMenu:moreSub];
    [menu addItem:[self makeSubmenuItem:(isEN ? @"More" : @"更多") submenu:moreSub]];
    [menu addItem:[NSMenuItem separatorItem]];

    // 投屏：地址 / 停止播放 / 投屏协议列表
    NSMenu *castSub = [[NSMenu alloc] init];
    NSArray *addrList = [state[@"addr_list"] isKindOfClass:[NSArray class]] ? state[@"addr_list"] : @[];
    if (addrLine.length > 0) {
        if (addrList.count > 1) {
            NSMenu *addrSub = [[NSMenu alloc] init];
            for (NSString *entry in addrList) {
                [addrSub addItem:[self makeActionItem:entry actionKey:[NSString stringWithFormat:@"copy:%@", entry] checked:NO keyEquiv:@""]];
            }
            [castSub addItem:[self makeSubmenuItem:addrLine submenu:addrSub]];
        } else {
            NSMenuItem *addrItem = [[NSMenuItem alloc] initWithTitle:addrLine action:nil keyEquivalent:@""];
            [addrItem setEnabled:NO];
            [castSub addItem:addrItem];
        }
        [castSub addItem:[NSMenuItem separatorItem]];
    }
    [castSub addItem:[self makeActionItem:(isEN ? @"Stop Playback" : @"停止播放") actionKey:@"action:stop" checked:NO keyEquiv:@""]];
    [castSub addItem:[NSMenuItem separatorItem]];
    NSArray *protocols = [state[@"protocols"] isKindOfClass:[NSArray class]] ? state[@"protocols"] : @[@"DLNA"];
    NSArray *enabledProtos = [state[@"enabled_protocols"] isKindOfClass:[NSArray class]] ? state[@"enabled_protocols"] : @[@"DLNA"];
    for (NSString *p in protocols) {
        BOOL enabled = [enabledProtos containsObject:p];
        [castSub addItem:[self makeStayOpenItem:p actionKey:[NSString stringWithFormat:@"protocol:%@", p] groupKey:@"protocol" checked:enabled]];
    }
    [self normalizeStayOpenWidthsInMenu:castSub];
    [menu addItem:[self makeSubmenuItem:(isEN ? @"Cast" : @"投屏") submenu:castSub]];

    // 播放：渲染器 / 窗口位置 / 窗口大小 / 硬件解码 / 窗口置顶
    NSMenu *playerSub = [[NSMenu alloc] init];
    NSString *activeRenderer = state[@"active_renderer"] ?: @"MPV";
    NSArray *renderers = [state[@"renderers"] isKindOfClass:[NSArray class]] ? state[@"renderers"] : @[@"MPV"];
    for (NSString *r in renderers) {
        [playerSub addItem:[self makeStayOpenItem:r actionKey:[NSString stringWithFormat:@"renderer:%@", r] groupKey:@"renderer" checked:[r isEqualToString:activeRenderer]]];
    }
    [playerSub addItem:[NSMenuItem separatorItem]];

    NSMenu *posSub = [[NSMenu alloc] init];
    NSInteger curPos = [state[@"player_position"] integerValue];
    NSArray *posLabels = isEN
        ? @[@"Top Left", @"Bottom Left", @"Top Right", @"Bottom Right", @"Center"]
        : @[@"左上", @"左下", @"右上", @"右下", @"居中"];
    for (NSUInteger i = 0; i < posLabels.count; i++) {
        [posSub addItem:[self makeStayOpenItem:posLabels[i] actionKey:[NSString stringWithFormat:@"pos:%lu", (unsigned long)i] groupKey:@"pos" checked:(curPos == (NSInteger)i)]];
    }
    [self normalizeStayOpenWidthsInMenu:posSub];
    [playerSub addItem:[self makeSubmenuItem:(isEN ? @"Window Position" : @"窗口位置") submenu:posSub]];

    NSMenu *sizeSub = [[NSMenu alloc] init];
    NSInteger curSize = [state[@"player_size"] integerValue];
    NSArray *sizeLabels = isEN
        ? @[@"Small", @"Normal", @"Large", @"Fullscreen", @"Auto"]
        : @[@"小", @"标准", @"大", @"全屏", @"自动"];
    for (NSUInteger i = 0; i < sizeLabels.count; i++) {
        [sizeSub addItem:[self makeStayOpenItem:sizeLabels[i] actionKey:[NSString stringWithFormat:@"size:%lu", (unsigned long)i] groupKey:@"size" checked:(curSize == (NSInteger)i)]];
    }
    [self normalizeStayOpenWidthsInMenu:sizeSub];
    [playerSub addItem:[self makeSubmenuItem:(isEN ? @"Window Size" : @"窗口大小") submenu:sizeSub]];
    [playerSub addItem:[NSMenuItem separatorItem]];

    BOOL hw = [state[@"player_hw"] boolValue];
    BOOL ontop = [state[@"player_ontop"] boolValue];
    [playerSub addItem:[self makeStayOpenItem:(isEN ? @"Hardware Decoding" : @"硬件解码") actionKey:@"toggle:hw" groupKey:nil checked:hw]];
    [playerSub addItem:[self makeStayOpenItem:(isEN ? @"Always on Top" : @"窗口置顶") actionKey:@"toggle:ontop" groupKey:nil checked:ontop]];
    [self normalizeStayOpenWidthsInMenu:playerSub];
    [menu addItem:[self makeSubmenuItem:(isEN ? @"Play" : @"播放") submenu:playerSub]];

    [menu addItem:[NSMenuItem separatorItem]];
    [menu addItem:[self makeActionItem:(isEN ? @"Quit CastDeck" : @"退出 CastDeck") actionKey:@"action:quit" checked:NO keyEquiv:@"q"]];

    self.rootMenu = menu;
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
            if (gTrayDelegate.isMenuOpen) {
                gTrayDelegate.pendingMenuJSON = jsonCopy;
                [gTrayDelegate applyIconOnlyFromJSON:jsonCopy];
            } else {
                gTrayDelegate.menuJSON = jsonCopy;
                [gTrayDelegate rebuildMenuFromJSON:jsonCopy];
            }
        }
    });
}

void macastTrayAlert(const char *title, const char *message, const char *openURL) {
    NSString *nsTitle = title ? [NSString stringWithUTF8String:title] : @"CastDeck";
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
