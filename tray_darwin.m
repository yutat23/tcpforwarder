#import <Cocoa/Cocoa.h>
#import "tray_darwin.h"

@interface TCPForwarderTrayDelegate : NSObject
- (void)showWindow:(id)sender;
- (void)startAll:(id)sender;
- (void)stopAll:(id)sender;
- (void)quit:(id)sender;
@end

@implementation TCPForwarderTrayDelegate
- (void)showWindow:(id)sender { trayGoShowWindow(); }
- (void)startAll:(id)sender { trayGoStartAll(); }
- (void)stopAll:(id)sender { trayGoStopAll(); }
- (void)quit:(id)sender { trayGoQuit(); }
@end

static NSStatusItem *tcpStatusItem;
static NSMenuItem *tcpSummaryItem;
static TCPForwarderTrayDelegate *tcpTrayDelegate;
static NSImage *tcpTrayImage;
static NSImage *tcpTrayAttentionImage;

static NSImage *createPixelTrayImage(BOOL attention) {
    NSImage *image = [[NSImage alloc] initWithSize:NSMakeSize(18.0, 18.0)];
    [image lockFocus];
    [[NSGraphicsContext currentContext] setShouldAntialias:NO];
    [[NSColor blackColor] setFill];

    // A simple forwarding pipe that stays recognisable at menu-bar size.
    NSRectFill(NSMakeRect(2.0, 10.0, 14.0, 4.0));
    NSRectFill(NSMakeRect(4.0, 3.0, 10.0, 7.0));

    // Pixel opening and a small highlight separate the rim from the body.
    NSRectFillUsingOperation(NSMakeRect(5.0, 12.0, 8.0, 1.0), NSCompositingOperationClear);
    NSRectFillUsingOperation(NSMakeRect(5.0, 5.0, 1.0, 4.0), NSCompositingOperationClear);

    if (attention) {
        NSRectFill(NSMakeRect(16.0, 16.0, 2.0, 2.0));
    }
    [image unlockFocus];
    image.template = YES;
    return image;
}

static BOOL createTrayOnMainThread(void) {
    if (tcpStatusItem != nil) {
        return YES;
    }

    tcpTrayDelegate = [[TCPForwarderTrayDelegate alloc] init];
    tcpTrayImage = createPixelTrayImage(NO);
    tcpTrayAttentionImage = createPixelTrayImage(YES);
    tcpStatusItem = [[[NSStatusBar systemStatusBar] statusItemWithLength:NSSquareStatusItemLength] retain];
    tcpStatusItem.button.image = tcpTrayImage;
    tcpStatusItem.button.imagePosition = NSImageOnly;
    tcpStatusItem.button.toolTip = @"tcpforwarder";

    NSMenu *menu = [[NSMenu alloc] initWithTitle:@"tcpforwarder"];
    tcpSummaryItem = [[NSMenuItem alloc] initWithTitle:@"0 running · 0 attention" action:nil keyEquivalent:@""];
    tcpSummaryItem.enabled = NO;
    [menu addItem:tcpSummaryItem];
    [menu addItem:[NSMenuItem separatorItem]];

    NSMenuItem *showItem = [[NSMenuItem alloc] initWithTitle:@"Show tcpforwarder" action:@selector(showWindow:) keyEquivalent:@""];
    showItem.target = tcpTrayDelegate;
    [menu addItem:showItem];
    [showItem release];

    NSMenuItem *startItem = [[NSMenuItem alloc] initWithTitle:@"Start All Rules" action:@selector(startAll:) keyEquivalent:@""];
    startItem.target = tcpTrayDelegate;
    [menu addItem:startItem];
    [startItem release];

    NSMenuItem *stopItem = [[NSMenuItem alloc] initWithTitle:@"Stop All Rules" action:@selector(stopAll:) keyEquivalent:@""];
    stopItem.target = tcpTrayDelegate;
    [menu addItem:stopItem];
    [stopItem release];

    [menu addItem:[NSMenuItem separatorItem]];
    NSMenuItem *quitItem = [[NSMenuItem alloc] initWithTitle:@"Quit tcpforwarder" action:@selector(quit:) keyEquivalent:@"q"];
    quitItem.target = tcpTrayDelegate;
    [menu addItem:quitItem];
    [quitItem release];
    tcpStatusItem.menu = menu;
    [menu release];
    return tcpStatusItem != nil && tcpStatusItem.button != nil;
}

int tray_create(void) {
    if ([NSThread isMainThread]) {
        return createTrayOnMainThread() ? 1 : 0;
    }
    __block BOOL created = NO;
    dispatch_sync(dispatch_get_main_queue(), ^{
        created = createTrayOnMainThread();
    });
    return created ? 1 : 0;
}

void tray_update(int running, int errors, int total) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (tcpStatusItem == nil || tcpSummaryItem == nil) {
            return;
        }
        tcpSummaryItem.title = [NSString stringWithFormat:@"%d running · %d attention · %d total", running, errors, total];
        tcpStatusItem.button.image = errors > 0 ? tcpTrayAttentionImage : tcpTrayImage;
        tcpStatusItem.button.toolTip = [NSString stringWithFormat:@"tcpforwarder — %d running", running];
    });
}

void tray_destroy(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (tcpStatusItem != nil) {
            [[NSStatusBar systemStatusBar] removeStatusItem:tcpStatusItem];
            [tcpStatusItem release];
        }
        [tcpSummaryItem release];
        [tcpTrayDelegate release];
        [tcpTrayImage release];
        [tcpTrayAttentionImage release];
        tcpStatusItem = nil;
        tcpSummaryItem = nil;
        tcpTrayDelegate = nil;
        tcpTrayImage = nil;
        tcpTrayAttentionImage = nil;
    });
}
