#import "video.h"
#import <AppKit/AppKit.h>
#import <AVFoundation/AVFoundation.h>

@interface VideoPreview : NSView <NSWindowDelegate> {
    AVSampleBufferDisplayLayer *display;
    CVImageBufferRef latest;
    CGSize pixels;
    uintptr_t controls;
    NSPoint start;
    NSTimeInterval began;
    BOOL closed;
}
- (instancetype)initWithControls:(uintptr_t)handle;
- (void)present:(CVImageBufferRef)image;
- (void)finish;
@end

@implementation VideoPreview

- (instancetype)initWithControls:(uintptr_t)handle {
    self = [super initWithFrame:NSZeroRect];
    if (self) {
        controls = handle;
        display = [[AVSampleBufferDisplayLayer alloc] init];
        display.videoGravity = AVLayerVideoGravityResizeAspect;
        display.backgroundColor = NSColor.blackColor.CGColor;
        self.wantsLayer = YES;
        self.layer = display;
    }
    return self;
}

- (void)dealloc {
    CVBufferRelease(latest);
    [display release];
    [super dealloc];
}

- (void)present:(CVImageBufferRef)image {
    @synchronized (self) {
        if (closed) return;
        BOOL pending = latest != NULL;
        CVBufferRelease(latest);
        latest = CVBufferRetain(image);
        if (!pending) [self performSelectorOnMainThread:@selector(drawLatest) withObject:nil waitUntilDone:NO];
    }
}

- (void)drawLatest {
    CVImageBufferRef image;
    @synchronized (self) {
        image = latest;
        latest = NULL;
    }
    if (!image) return;
    CGSize size = CGSizeMake(CVPixelBufferGetWidth(image),CVPixelBufferGetHeight(image));
    if (!CGSizeEqualToSize(size,pixels)) {
        pixels = size;
        began = 0;
        NSWindow *window = self.window;
        NSRect screen = (window.screen ?: NSScreen.mainScreen).visibleFrame;
        CGFloat scale = MIN(1.0, MIN(NSWidth(screen)/size.width,NSHeight(screen)/size.height)*0.82);
        window.contentAspectRatio = size;
        [window setContentSize:NSMakeSize(size.width*scale,size.height*scale)];
        [window center];
        [window makeKeyAndOrderFront:nil];
    }
    CMVideoFormatDescriptionRef format = NULL;
    CMSampleBufferRef sample = NULL;
    CMSampleTimingInfo t = { kCMTimeInvalid,CMClockGetTime(CMClockGetHostTimeClock()),kCMTimeInvalid };
    if (!CMVideoFormatDescriptionCreateForImageBuffer(NULL,image,&format)) {
        CMSampleBufferCreateReadyWithImageBuffer(NULL,image,format,&t,&sample);
        CFRelease(format);
    }
    CVBufferRelease(image);
    if (!sample) return;
    CFArrayRef items = CMSampleBufferGetSampleAttachmentsArray(sample,true);
    CFDictionarySetValue((CFMutableDictionaryRef)CFArrayGetValueAtIndex(items,0),
                         kCMSampleAttachmentKey_DisplayImmediately,kCFBooleanTrue);
    AVSampleBufferVideoRenderer *renderer = display.sampleBufferRenderer;
    if (renderer.requiresFlushToResumeDecoding || renderer.status==AVQueuedSampleBufferRenderingStatusFailed) [renderer flush];
    if (renderer.readyForMoreMediaData) [renderer enqueueSampleBuffer:sample];
    CFRelease(sample);
}

- (BOOL)pointForEvent:(NSEvent *)event into:(NSPoint *)point {
    if (closed || pixels.width<=0 || pixels.width>=pixels.height) return NO;
    CGRect rect = AVMakeRectWithAspectRatioInsideRect(pixels,self.bounds);
    NSPoint p = [self convertPoint:event.locationInWindow fromView:nil];
    if (!CGRectContainsPoint(rect,p)) return NO;
    *point = NSMakePoint((p.x-CGRectGetMinX(rect))/rect.size.width,
                         1-(p.y-CGRectGetMinY(rect))/rect.size.height);
    return YES;
}

- (void)mouseDown:(NSEvent *)event {
    began = [self pointForEvent:event into:&start] ? event.timestamp : 0;
}

- (void)mouseUp:(NSEvent *)event {
    NSTimeInterval elapsed = event.timestamp-began;
    NSPoint end;
    if (began && elapsed>=0 && elapsed<=10 && [self pointForEvent:event into:&end]) {
        videoGesture(controls,start.x,start.y,end.x,end.y,(int)round(elapsed*1000));
    }
    began = 0;
}

- (void)windowWillClose:(NSNotification *)notification {
    @synchronized (self) {
        if (!closed) videoGesture(controls,0,0,0,0,-1);
        closed = YES;
    }
}

- (void)finish {
    @synchronized (self) { closed = YES; }
    [self.window orderOut:nil];
    [NSApp stop:nil];
    // A stop delivered from the main run loop needs a wake-up event.
    [NSApp postEvent:[NSEvent otherEventWithType:NSEventTypeApplicationDefined
        location:NSZeroPoint modifierFlags:0 timestamp:0 windowNumber:0 context:nil
        subtype:0 data1:0 data2:0] atStart:YES];
}
@end

void *video_preview_create(uintptr_t handle) {
    @autoreleasepool {
        if (![NSThread isMainThread]) return NULL;
        [NSApplication sharedApplication];
        if (!NSScreen.mainScreen) return NULL;
        [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
        NSWindow *w = [[NSWindow alloc] initWithContentRect:NSZeroRect
            styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskResizable
            backing:NSBackingStoreBuffered defer:NO];
        w.releasedWhenClosed = NO;
        w.title = @"Video";
        w.sharingType = NSWindowSharingNone;
        VideoPreview *view = [[VideoPreview alloc] initWithControls:handle];
        w.contentView = view;
        w.delegate = view;
        [view release];
        return view;
    }
}

void video_preview_present(void *preview, void *buffer) {
    @autoreleasepool {
        [(VideoPreview *)preview present:buffer];
    }
}
void video_preview_run(void *preview) {
    @autoreleasepool { [NSApp run]; }
}
void video_preview_finish(void *preview) {
    @autoreleasepool {
        [(VideoPreview *)preview performSelectorOnMainThread:@selector(finish) withObject:nil waitUntilDone:NO];
    }
}
void video_preview_destroy(void *preview) {
    @autoreleasepool {
        NSWindow *window = [(VideoPreview *)preview window];
        window.delegate = nil;
        [window close];
        [window release];
    }
}
