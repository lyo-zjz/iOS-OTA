#import <Foundation/Foundation.h>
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

static NSArray<NSString *> *supportedLanguages(void) {
    static NSArray<NSString *> *languages;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        VNRecognizeTextRequest *request = [[[VNRecognizeTextRequest alloc] init] autorelease];
        request.recognitionLevel = VNRequestTextRecognitionLevelAccurate;
        NSArray *available = [request supportedRecognitionLanguagesAndReturnError:NULL];
        NSMutableOrderedSet *order = [NSMutableOrderedSet orderedSet];
        for (NSString *lang in @[@"zh-Hans", @"zh-Hant", @"en-US"]) {
            if ([available containsObject:lang]) [order addObject:lang];
        }
        [order addObjectsFromArray:available];
        languages = [order.array copy];
    });
    return languages;
}

char *control_languages(void) {
    @autoreleasepool {
        return strdup([supportedLanguages() componentsJoinedByString:@","].UTF8String);
    }
}

void *control_text(void *buffer, const uint8_t *png, size_t count, const uint8_t **bytes, size_t *length) {
    @autoreleasepool {
        VNRecognizeTextRequest *request = [[[VNRecognizeTextRequest alloc] init] autorelease];
        request.recognitionLevel = VNRequestTextRecognitionLevelAccurate;
        request.recognitionLanguages = supportedLanguages();
        request.automaticallyDetectsLanguage = YES;
        request.usesLanguageCorrection = NO;
        VNImageRequestHandler *handler;
        if (buffer) {
            handler = [[[VNImageRequestHandler alloc] initWithCVPixelBuffer:(CVPixelBufferRef)buffer options:@{}] autorelease];
        } else {
            if (!png || !count) return NULL;
            NSData *image = [NSData dataWithBytes:png length:count];
            handler = [[[VNImageRequestHandler alloc] initWithData:image options:@{}] autorelease];
        }
        if (![handler performRequests:@[request] error:NULL]) return NULL;
        NSMutableArray *lines = [NSMutableArray array];
        for (VNRecognizedTextObservation *observation in request.results) {
            VNRecognizedText *candidate = [observation topCandidates:1].firstObject;
            if (!candidate.string.length || candidate.string.length > 2048) continue;
            CGRect box = CGRectIntersection(observation.boundingBox, CGRectMake(0,0,1,1));
            if (CGRectIsEmpty(box)) continue;
            [lines addObject:@{@"text": candidate.string, @"confidence": @(candidate.confidence),
                @"bounds": @[@(box.origin.x), @(1-CGRectGetMaxY(box)), @(box.size.width), @(box.size.height)]}];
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
        if (CVPixelBufferCreate(NULL, 768, 384, kCVPixelFormatType_32BGRA, NULL, &buffer)) return NULL;
        if (CVPixelBufferLockBaseAddress(buffer, 0)) { CVBufferRelease(buffer); return NULL; }
        CGColorSpaceRef rgb = CGColorSpaceCreateDeviceRGB();
        CGContextRef ctx = CGBitmapContextCreate(CVPixelBufferGetBaseAddress(buffer), 768, 384, 8,
            CVPixelBufferGetBytesPerRow(buffer), rgb, kCGBitmapByteOrder32Little|kCGImageAlphaPremultipliedFirst);
        CGColorSpaceRelease(rgb);
        if (ctx) {
            CGContextSetRGBFillColor(ctx, 1, 1, 1, 1);
            CGContextFillRect(ctx, CGRectMake(0,0,768,384));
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
