// Synthetic Control Fixture media or raw simulator IOSurfaces from stdin.
// This encoder does not open a device or capture a display.
#import <Foundation/Foundation.h>
#import <CoreText/CoreText.h>
#import <VideoToolbox/VideoToolbox.h>

enum { rowHeight = 213 };
static int width = 1328, height = 2896;

static void check(OSStatus status) {
    if (status != noErr) {
        fprintf(stderr, "Control Fixture failed (%d)\n", (int)status);
        exit(1);
    }
}

static void word(CGContextRef ctx, NSString *text, int x, int y, CGFloat size) {
    CTFontRef font = CTFontCreateWithName(CFSTR("PingFangSC-Medium"), size, NULL);
    NSAttributedString *value = [[NSAttributedString alloc]
        initWithString:text
            attributes:@{(__bridge id)kCTFontAttributeName : (__bridge id)font}];
    CTLineRef line = CTLineCreateWithAttributedString((__bridge CFAttributedStringRef)value);
    CGContextSetTextPosition(ctx, x, height - y);
    CTLineDraw(line, ctx);
    CFRelease(line);
    CFRelease(font);
}

// Each frame represents the new page after one navigation gesture.
// Alternate the row height so reusing a coordinate will miss the next target.
static void drawMenu(CGContextRef ctx, int page) {
    NSArray *names = @[@"Settings", @"General", @"Keyboard", @"Languages",
                       @"English", @"Layout", @"Details", @"Finish"];
    CGContextSetGrayFillColor(ctx, 1, 1);
    CGContextFillRect(ctx, CGRectMake(0, 0, width, height));
    word(ctx, names[page], 420, 206, 86);
    word(ctx, names[page + 1], 173, page % 2 ? 1105 : 707, 74);
    word(ctx, @"Information", 173, 1554, 62);
    word(ctx, @"Help", 173, 1882, 62);
}

// The first change is confined to one row. The list then scrolls under a
// stationary title before the entire view changes to a dark page.
static void draw(CGContextRef ctx, double seconds, int travel) {
    bool detail = seconds >= 9 + travel;
    CGContextSetGrayFillColor(ctx, detail ? 0.17 : 1, 1);
    CGContextFillRect(ctx, CGRectMake(0, 0, width, height));
    if (detail) {
        CGContextSetGrayFillColor(ctx, 1, 1);
        CGContextFillRect(ctx, CGRectMake(96, height / 2, width - 192, 200));
        word(ctx, @"Details", 450, height / 2 - 74, 80);
        return;
    }
    word(ctx, @"Control", 84, 140, 75);
    word(ctx, @"实时识别", 930, 138, 57);
    CGContextSaveGState(ctx);
    CGContextClipToRect(ctx, CGRectMake(0, 126, width, height - 373));
    double shift = fmin(travel, fmax(0, seconds - 6)) * rowHeight * 4;
    for (int i = 0; i < travel * 4 + 15; i++) {
        int y = 397 + i * rowHeight - (int)round(shift);
        if (y < 100 || y > height + 200)
            continue;
        CGFloat shade = 0.1 + 0.07 * ((7 * i + 2) % 11);
        CGContextSetRGBFillColor(ctx, shade, shade * 0.8, 0.47, 1);
        CGContextFillRect(ctx, CGRectMake(48, height - y - 35, 132, 118));
        CGContextSetGrayFillColor(ctx, 0.83, 1);
        CGContextFillRect(ctx, CGRectMake(214, height - y - 65, width - 214, 2));
        NSString *name = [NSString stringWithFormat:@"Project %d", 100 + i];
        if (i == 1)
            name = @"Résumé";
        if (i == 2)
            name = @"アカウント";
        if (i == 4)
            name = seconds < 3 ? @"Original" : @"Updated";
        if (i == 28)
            name = @"Harbor";
        if (i == 34)
            name = @"日历";
        if (i == travel * 4 + 4)
            name = @"Notebook";
        word(ctx, name, 237, y, 57);
    }
    CGContextRestoreGState(ctx);
}

static void writeSize(NSMutableData *data, uint32_t size) {
    uint32_t n = CFSwapInt32HostToBig(size);
    [data appendBytes:&n length:sizeof(n)];
}

static void encoded(void *context, void *ref, OSStatus status, VTEncodeInfoFlags flags,
                    CMSampleBufferRef sample) {
    @autoreleasepool {
        check(status);
        if (!sample || (flags & kVTEncodeInfo_FrameDropped))
            exit(2);
        NSMutableData *frame = [NSMutableData data];
        if (CMSampleBufferGetPresentationTimeStamp(sample).value == 0) {
            CMFormatDescriptionRef desc = CMSampleBufferGetFormatDescription(sample);
            size_t count = 0;
            check(CMVideoFormatDescriptionGetHEVCParameterSetAtIndex(desc, 0, NULL, NULL, &count, NULL));
            for (size_t n = 0; n < count; n++) {
                const uint8_t *bytes = NULL;
                size_t length = 0;
                check(CMVideoFormatDescriptionGetHEVCParameterSetAtIndex(desc, n, &bytes, &length, NULL,
                                                                         NULL));
                writeSize(frame, (uint32_t)length);
                [frame appendBytes:bytes length:length];
            }
        }
        CMBlockBufferRef block = CMSampleBufferGetDataBuffer(sample);
        size_t length = CMBlockBufferGetDataLength(block), offset = frame.length;
        [frame increaseLengthBy:length];
        check(CMBlockBufferCopyDataBytes(block, 0, length, (char *)frame.mutableBytes + offset));
        uint32_t size = CFSwapInt32HostToBig((uint32_t)frame.length);
        if (fwrite(&size, sizeof(size), 1, stdout) != 1 ||
            fwrite(frame.bytes, frame.length, 1, stdout) != 1)
            exit(3);
    }
}

static bool readImage(CVPixelBufferRef image, NSMutableData *surface, size_t sourceStride) {
    size_t count = fread(surface.mutableBytes, 1, surface.length, stdin);
    if (count == 0 && feof(stdin)) return false;
    if (count != surface.length) exit(6);
    const uint8_t *source = surface.bytes;
    size_t bytes = (size_t)width * 4;
    size_t stride = CVPixelBufferGetBytesPerRow(image);
    uint8_t *base = CVPixelBufferGetBaseAddress(image);
    for (int y = 0; y < height; ++y)
        memcpy(base + y * stride, source + y * sourceStride, bytes);
    return true;
}

int main(int argc, char **argv) {
    @autoreleasepool {
        bool menu = argc == 2 && !strcmp(argv[1], "menu");
        bool live = argc == 6 && !strcmp(argv[1], "bgra");
        size_t sourceStride = 0;
        NSMutableData *surface = nil;
        if (!live && !menu && argc != 3) return 4;
        if (live) {
            width = atoi(argv[2]);
            height = atoi(argv[3]);
            sourceStride = strtoul(argv[4], NULL, 10);
            size_t size = strtoul(argv[5], NULL, 10);
            if (width <= 0 || height <= width || (int64_t)width * height > (16 << 20) ||
                sourceStride < (size_t)width * 4 || sourceStride > 65536 ||
                size < sourceStride * height || size > (80 << 20))
                return 4;
            surface = [NSMutableData dataWithLength:size];
            setvbuf(stdout, NULL, _IONBF, 0);
        }
        int fps = live || menu ? 30 : atoi(argv[1]), travel = live || menu ? 1 : atoi(argv[2]);
        if ((fps != 30 && fps != 60) || travel < 1 || travel > 30)
            return 4;
        VTCompressionSessionRef encoder = NULL;
        NSDictionary *pixel = @{
            (id)kCVPixelBufferPixelFormatTypeKey : @(kCVPixelFormatType_32BGRA),
            (id)kCVPixelBufferIOSurfacePropertiesKey : @{}
        };
        check(VTCompressionSessionCreate(NULL, width, height, kCMVideoCodecType_HEVC, NULL,
                                         (__bridge CFDictionaryRef)pixel, NULL, encoded, NULL,
                                         &encoder));
        check(VTSessionSetProperty(encoder, kVTCompressionPropertyKey_AllowFrameReordering,
                                   kCFBooleanFalse));
        if (live) check(VTSessionSetProperty(encoder, kVTCompressionPropertyKey_RealTime, kCFBooleanTrue));
        check(VTSessionSetProperty(encoder, kVTCompressionPropertyKey_ExpectedFrameRate,
                                   (__bridge CFNumberRef) @(fps)));
        check(VTSessionSetProperty(encoder, kVTCompressionPropertyKey_AverageBitRate,
                                   (__bridge CFNumberRef) @5000000));
        check(VTCompressionSessionPrepareToEncodeFrames(encoder));
        CGColorSpaceRef rgb = CGColorSpaceCreateDeviceRGB();
        for (int i = 0; live || i < (menu ? 7 : fps * (12 + travel)); i++)
            @autoreleasepool {
                CVPixelBufferRef image = NULL;
                check(CVPixelBufferPoolCreatePixelBuffer(
                    NULL, VTCompressionSessionGetPixelBufferPool(encoder), &image));
                check(CVPixelBufferLockBaseAddress(image, 0));
                if (live) {
                    if (!readImage(image, surface, sourceStride)) {
                        CVPixelBufferUnlockBaseAddress(image, 0);
                        CVBufferRelease(image);
                        break;
                    }
                } else {
                    CGContextRef ctx =
                        CGBitmapContextCreate(CVPixelBufferGetBaseAddress(image), width, height, 8,
                                              CVPixelBufferGetBytesPerRow(image), rgb,
                                              kCGBitmapByteOrder32Little | kCGImageAlphaPremultipliedFirst);
                    if (!ctx) return 5;
                    if (menu) drawMenu(ctx, i);
                    else draw(ctx, (double)i / fps, travel);
                    CGContextRelease(ctx);
                }
                check(CVPixelBufferUnlockBaseAddress(image, 0));
                check(VTCompressionSessionEncodeFrame(encoder, image, CMTimeMake(i, fps),
                                                      CMTimeMake(1, fps), NULL, NULL, NULL));
                CVBufferRelease(image);
                if (live) check(VTCompressionSessionCompleteFrames(encoder, kCMTimeInvalid));
            }
        check(VTCompressionSessionCompleteFrames(encoder, kCMTimeInvalid));
        VTCompressionSessionInvalidate(encoder);
        CFRelease(encoder);
        CGColorSpaceRelease(rgb);
    }
    return 0;
}
