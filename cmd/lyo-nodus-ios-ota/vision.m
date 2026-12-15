#import <Foundation/Foundation.h>
#import <CoreML/CoreML.h>
#import <Vision/Vision.h>
#import <VideoToolbox/VideoToolbox.h>
#import <CoreText/CoreText.h>
#import <Accelerate/Accelerate.h>
#import "video.h"

// A small luma grid lets the command loop reject a moved target while
// recognition is running. Never hold the decoder lock during either pass.
int control_grid(void *buffer, uint8_t *out, int width, int height) {
    CVPixelBufferRef image = buffer;
    if (!image || CVPixelBufferGetPlaneCount(image) != 2 ||
        CVPixelBufferLockBaseAddress(image, kCVPixelBufferLock_ReadOnly)) return 0;
    vImage_Buffer luma = { CVPixelBufferGetBaseAddressOfPlane(image, 0),
        CVPixelBufferGetHeightOfPlane(image, 0), CVPixelBufferGetWidthOfPlane(image, 0),
        CVPixelBufferGetBytesPerRowOfPlane(image, 0) };
    vImage_Buffer grid = { out, (size_t)height, (size_t)width, (size_t)width };
    vImage_Error status = vImageScale_Planar8(&luma, &grid, NULL, kvImageNoFlags);
    CVPixelBufferUnlockBaseAddress(image, kCVPixelBufferLock_ReadOnly);
    return status == kvImageNoError;
}

// Don't switch script models as clipped glyphs scroll through a live band.
// The on-demand reader can spend time detecting the language.
static VNRecognizeTextRequest *textRequest(BOOL live) {
    VNRecognizeTextRequest *request = [[[VNRecognizeTextRequest alloc] init] autorelease];
    request.recognitionLevel = VNRequestTextRecognitionLevelAccurate;
    if (live) {
        // Revision 3 can spend several seconds recompiling even when warm.
        const NSUInteger liveRevision = 2;
        if (![VNRecognizeTextRequest.supportedRevisions containsIndex:liveRevision]) return nil;
        request.revision = liveRevision;
        // Request the advertised CPU for this bounded recognition pass.
        // VideoToolbox independently chooses the video decoder.
        NSArray *devices = [request supportedComputeStageDevicesAndReturnError:NULL][VNComputeStageMain];
        for (id<MLComputeDeviceProtocol> device in devices) {
            if ([device isKindOfClass:MLCPUComputeDevice.class]) {
                [request setComputeDevice:device forComputeStage:VNComputeStageMain];
                break;
            }
        }
        if (![[request computeDeviceForComputeStage:VNComputeStageMain] isKindOfClass:MLCPUComputeDevice.class]) return nil;
    }
    request.automaticallyDetectsLanguage = !live;
    request.usesLanguageCorrection = NO;
    return request;
}

static NSArray<NSString *> *supportedLanguages(BOOL live) {
    static NSArray<NSString *> *languages[2];
    static dispatch_once_t once[2];
    dispatch_once(&once[live], ^{
        VNRecognizeTextRequest *request = textRequest(live);
        NSArray *available = [request supportedRecognitionLanguagesAndReturnError:NULL];
        NSMutableOrderedSet *order = [NSMutableOrderedSet orderedSet];
        for (NSString *lang in @[@"zh-Hans", @"zh-Hant", @"en-US"]) {
            if ([available containsObject:lang]) [order addObject:lang];
        }
        if (available) [order addObjectsFromArray:available];
        languages[live] = [order.array copy];
    });
    return languages[live];
}

char *control_languages(int live) {
    @autoreleasepool {
        return strdup([supportedLanguages(live != 0) componentsJoinedByString:@","].UTF8String);
    }
}

// The worker receives only the requested rows. A CGImage must never
// retain a pointer into the Go reader's reusable input buffer.
static CGImageRef lumaImage(const uint8_t *pixels, size_t count, size_t w) {
    if (!pixels || !w || !count || count % w) return NULL;
    size_t h = count / w;
    NSData *gray = [NSData dataWithBytes:pixels length:count];
    CGDataProviderRef source = CGDataProviderCreateWithCFData((CFDataRef)gray);
    CGColorSpaceRef space = CGColorSpaceCreateDeviceGray();
    CGImageRef result = CGImageCreate(w, h, 8, 8, w, space, (CGBitmapInfo)kCGImageAlphaNone,
                                     source, NULL, false, kCGRenderingIntentDefault);
    CGColorSpaceRelease(space);
    CGDataProviderRelease(source);
    return result;
}

void *control_text(void *buffer, const uint8_t *input, size_t count, int lumaWidth,
                   const uint8_t **bytes, size_t *length) {
    @autoreleasepool {
        BOOL live = lumaWidth > 0;
        VNRecognizeTextRequest *request = textRequest(live);
        if (!request || !supportedLanguages(live).count) return NULL;
        request.recognitionLanguages = supportedLanguages(live);
        VNImageRequestHandler *handler;
        if (live) {
            CGImageRef image = lumaImage(input, count, lumaWidth);
            if (!image) return NULL;
            handler = [[[VNImageRequestHandler alloc] initWithCGImage:image options:@{}] autorelease];
            CGImageRelease(image);
        } else if (buffer) {
            handler = [[[VNImageRequestHandler alloc] initWithCVPixelBuffer:(CVPixelBufferRef)buffer options:@{}] autorelease];
        } else {
            if (!input || !count) return NULL;
            NSData *image = [NSData dataWithBytes:input length:count];
            handler = [[[VNImageRequestHandler alloc] initWithData:image options:@{}] autorelease];
        }
        if (![handler performRequests:@[request] error:NULL]) return NULL;
        NSMutableArray *lines = [NSMutableArray array];
        for (VNRecognizedTextObservation *observation in request.results) {
            VNRecognizedText *candidate = [observation topCandidates:1].firstObject;
            if (!candidate.string.length || candidate.string.length > 2048) continue;
            CGRect box = CGRectIntersection(observation.boundingBox, CGRectMake(0,0,1,1));
            if (CGRectIsEmpty(box)) continue;
            double y = 1 - CGRectGetMaxY(box);
            double h = box.size.height;
            [lines addObject:@{@"text": candidate.string, @"confidence": @(candidate.confidence),
                @"bounds": @[@(box.origin.x), @(y), @(box.size.width), @(h)]}];
            if (lines.count >= 512) break;
        }
        NSData *data = [NSJSONSerialization dataWithJSONObject:lines options:0 error:NULL];
        if (!data || data.length > (1 << 20)) return NULL;
        *bytes = data.bytes;
        *length = data.length;
        return (void *)CFRetain((CFTypeRef)data);
    }
}

// Exercise the real recognition path without acquiring any phone content.
void *control_test_image(void) {
    @autoreleasepool {
        CVPixelBufferRef buffer = NULL;
        if (CVPixelBufferCreate(NULL, ControlTestWidth, ControlTestHeight, kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange, NULL, &buffer)) return NULL;
        if (CVPixelBufferLockBaseAddress(buffer, 0)) { CVBufferRelease(buffer); return NULL; }
        memset(CVPixelBufferGetBaseAddressOfPlane(buffer, 1), 128,
               CVPixelBufferGetBytesPerRowOfPlane(buffer, 1) * CVPixelBufferGetHeightOfPlane(buffer, 1));
        CGColorSpaceRef gray = CGColorSpaceCreateDeviceGray();
        CGContextRef ctx = CGBitmapContextCreate(CVPixelBufferGetBaseAddressOfPlane(buffer, 0), ControlTestWidth, ControlTestHeight, 8,
            CVPixelBufferGetBytesPerRowOfPlane(buffer, 0), gray, (CGBitmapInfo)kCGImageAlphaNone);
        CGColorSpaceRelease(gray);
        if (ctx) {
            CGContextSetGrayFillColor(ctx, 235.0/255, 1);
            CGContextFillRect(ctx, CGRectMake(0,0,ControlTestWidth,ControlTestHeight));
            CTFontRef font = CTFontCreateWithName(CFSTR("PingFangSC-Medium"), 64, NULL);
            CGFloat y = 235;
            for (NSString *text in @[@"Screen Control", @"实时识别"]) {
                NSAttributedString *line = [[[NSAttributedString alloc] initWithString:text
                    attributes:@{(id)kCTFontAttributeName: (id)font}] autorelease];
                CTLineRef rendered = CTLineCreateWithAttributedString((CFAttributedStringRef)line);
                CGContextSetTextPosition(ctx, 80, y);
                CTLineDraw(rendered, ctx);
                CFRelease(rendered);
                y -= 135;
            }
            CFRelease(font);
            CGContextRelease(ctx);
        }
        CVPixelBufferUnlockBaseAddress(buffer, 0);
        if (!ctx) { CVBufferRelease(buffer); return NULL; }
        return buffer;
    }
}
