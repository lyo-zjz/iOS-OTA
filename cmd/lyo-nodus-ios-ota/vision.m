#import <Foundation/Foundation.h>
#import <Vision/Vision.h>
#import <VideoToolbox/VideoToolbox.h>
#import <CoreText/CoreText.h>
#import <Accelerate/Accelerate.h>
#import "video.h"

// A small luma grid lets the command loop reject a moved target while
// recognition is running. Never hold the decoder lock during either pass.
int control_grid(void *buffer, uint8_t *out, int width, int height, double top, double bottom) {
    CVPixelBufferRef image = buffer;
    if (!image || !(0 <= top && top < bottom && bottom <= 1) || CVPixelBufferGetPlaneCount(image) != 2 ||
        CVPixelBufferLockBaseAddress(image, kCVPixelBufferLock_ReadOnly)) return 0;
    size_t lines = CVPixelBufferGetHeightOfPlane(image, 0);
    size_t stride = CVPixelBufferGetBytesPerRowOfPlane(image, 0);
    size_t start = (size_t)(lines * top), end = (size_t)ceil(lines * bottom);
    uint8_t *base = CVPixelBufferGetBaseAddressOfPlane(image, 0);
    vImage_Buffer luma = { base + start * stride, end - start,
        CVPixelBufferGetWidthOfPlane(image, 0), stride };
    vImage_Buffer grid = { out, (size_t)height, (size_t)width, (size_t)width };
    vImage_Error status = vImageScale_Planar8(&luma, &grid, NULL, kvImageNoFlags);
    CVPixelBufferUnlockBaseAddress(image, kCVPixelBufferLock_ReadOnly);
    return status == kvImageNoError;
}

// The on-demand reader and passive watch retain Vision's automatic
// script selection. The live worker loads a fixed Core ML model pair.
static VNRecognizeTextRequest *textRequest(void) {
    VNRecognizeTextRequest *request = [[[VNRecognizeTextRequest alloc] init] autorelease];
    request.recognitionLevel = VNRequestTextRecognitionLevelAccurate;
    request.automaticallyDetectsLanguage = YES;
    request.usesLanguageCorrection = NO;
    return request;
}

static NSArray<NSString *> *supportedLanguages(void) {
    static NSArray<NSString *> *languages;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        NSArray *available = [textRequest() supportedRecognitionLanguagesAndReturnError:NULL];
        NSMutableOrderedSet *order = [NSMutableOrderedSet orderedSet];
        for (NSString *lang in @[@"zh-Hans", @"zh-Hant", @"en-US"]) {
            if ([available containsObject:lang]) [order addObject:lang];
        }
        if (available) [order addObjectsFromArray:available];
        languages = [order.array copy];
    });
    return languages;
}

char *control_languages(void) {
    @autoreleasepool {
        return strdup([supportedLanguages() componentsJoinedByString:@","].UTF8String);
    }
}

static NSArray *visionLines(void *buffer, const uint8_t *input, size_t count) {
    VNRecognizeTextRequest *request = textRequest();
    if (!request || !supportedLanguages().count) return nil;
    request.recognitionLanguages = supportedLanguages();
    VNImageRequestHandler *handler;
    if (buffer) {
        handler = [[[VNImageRequestHandler alloc] initWithCVPixelBuffer:(CVPixelBufferRef)buffer options:@{}] autorelease];
    } else {
        if (!input || !count) return nil;
        NSData *image = [NSData dataWithBytes:input length:count];
        handler = [[[VNImageRequestHandler alloc] initWithData:image options:@{}] autorelease];
    }
    if (![handler performRequests:@[request] error:NULL]) return nil;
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
    return lines;
}

void *control_text(void *buffer, const uint8_t *input, size_t count, int lumaWidth,
                   const uint8_t **bytes, size_t *length) {
    @autoreleasepool {
        NSArray *lines = lumaWidth ? control_live_lines(input, lumaWidth, (int)(count / lumaWidth))
                                   : visionLines(buffer, input, count);
        if (!lines) return NULL;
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
