// Local Control Fixture media. No screen or device APIs are used here.
#import <Foundation/Foundation.h>
#import <CoreText/CoreText.h>
#import <VideoToolbox/VideoToolbox.h>

enum { width = 1328, height = 2896, rowHeight = 213 };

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

int main(int argc, char **argv) {
    @autoreleasepool {
        if (argc != 3)
            return 4;
        int fps = atoi(argv[1]), travel = atoi(argv[2]);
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
        check(VTSessionSetProperty(encoder, kVTCompressionPropertyKey_ExpectedFrameRate,
                                   (__bridge CFNumberRef) @(fps)));
        check(VTSessionSetProperty(encoder, kVTCompressionPropertyKey_AverageBitRate,
                                   (__bridge CFNumberRef) @5000000));
        check(VTCompressionSessionPrepareToEncodeFrames(encoder));
        CGColorSpaceRef rgb = CGColorSpaceCreateDeviceRGB();
        for (int i = 0; i < fps * (12 + travel); i++)
            @autoreleasepool {
                CVPixelBufferRef image = NULL;
                check(CVPixelBufferPoolCreatePixelBuffer(
                    NULL, VTCompressionSessionGetPixelBufferPool(encoder), &image));
                check(CVPixelBufferLockBaseAddress(image, 0));
                CGContextRef ctx =
                    CGBitmapContextCreate(CVPixelBufferGetBaseAddress(image), width, height, 8,
                                          CVPixelBufferGetBytesPerRow(image), rgb,
                                          kCGBitmapByteOrder32Little | kCGImageAlphaPremultipliedFirst);
                if (!ctx)
                    return 5;
                draw(ctx, (double)i / fps, travel);
                CGContextRelease(ctx);
                check(CVPixelBufferUnlockBaseAddress(image, 0));
                check(VTCompressionSessionEncodeFrame(encoder, image, CMTimeMake(i, fps),
                                                      CMTimeMake(1, fps), NULL, NULL, NULL));
                CVBufferRelease(image);
            }
        check(VTCompressionSessionCompleteFrames(encoder, kCMTimeInvalid));
        VTCompressionSessionInvalidate(encoder);
        CFRelease(encoder);
        CGColorSpaceRelease(rgb);
    }
    return 0;
}
