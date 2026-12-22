#import "video.h"
#import <Foundation/Foundation.h>
#import <VideoToolbox/VideoToolbox.h>
#import <ImageIO/ImageIO.h>
#import <CoreImage/CoreImage.h>

struct VideoDecoder {
    CMVideoFormatDescriptionRef format;
    VTDecompressionSessionRef session;
    CVImageBufferRef image;
    OSStatus status;
    int hardware;
};

static void received(void *context, void *ref, OSStatus status, VTDecodeInfoFlags flags,
                     CVImageBufferRef image, CMTime pts, CMTime duration) {
    VideoDecoder *decoder = context;
    // A callback may report noErr with no usable picture. Never stamp
    // the previous image with this input's sequence or receipt time.
    if (status || !image || (flags & kVTDecodeInfo_FrameDropped)) {
        decoder->status = status ?: kVTVideoDecoderBadDataErr;
        return;
    }
    CVImageBufferRef previous = decoder->image;
    decoder->image = CVBufferRetain(image);
    CVBufferRelease(previous);
    decoder->status = noErr;
}

static void resetDecoder(VideoDecoder *decoder) {
    if (decoder->session) {
        VTDecompressionSessionInvalidate(decoder->session);
        CFRelease(decoder->session);
        decoder->session = NULL;
    }
    if (decoder->format) {
        CFRelease(decoder->format);
        decoder->format = NULL;
    }
}

VideoDecoder *video_decoder_create(void) {
    return calloc(1, sizeof(VideoDecoder));
}

// Keep the same bi-planar luma and color surfaces for recognition, focus
// checks and previews, whichever device service supplied the picture.
VideoDecoder *video_picture_create(const uint8_t *bytes, size_t count, int width, int height) {
    @autoreleasepool {
        NSData *data = [NSData dataWithBytesNoCopy:(void *)bytes length:count freeWhenDone:NO];
        CGImageSourceRef source = CGImageSourceCreateWithData((CFDataRef)data, NULL);
        if (!source) return NULL;
        CGImageRef image = CGImageSourceCreateImageAtIndex(source, 0, (CFDictionaryRef)@{
            (id)kCGImageSourceShouldCacheImmediately: @YES
        });
        BOOL valid = image && CGImageSourceGetStatusAtIndex(source, 0) == kCGImageStatusComplete &&
            CGImageGetWidth(image) == width && CGImageGetHeight(image) == height;
        CFRelease(source);
        if (!valid) {
            CGImageRelease(image);
            return NULL;
        }
        CVPixelBufferRef buffer = NULL;
        CVReturn status = CVPixelBufferCreate(NULL, width, height, kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange,
            (CFDictionaryRef)@{ (id)kCVPixelBufferIOSurfacePropertiesKey: @{} }, &buffer);
        if (status) {
            CGImageRelease(image);
            return NULL;
        }
        static CIContext *context;
        static dispatch_once_t once;
        dispatch_once(&once, ^{
            context = [[CIContext alloc] initWithOptions:@{kCIContextCacheIntermediates: @NO}];
        });
        [context render:[CIImage imageWithCGImage:image] toCVPixelBuffer:buffer];
        CGImageRelease(image);
        VideoDecoder *d = video_decoder_create();
        if (!d) {
            CVBufferRelease(buffer);
            return NULL;
        }
        d->image = buffer;
        return d;
    }
}

static OSStatus configureDecoder(VideoDecoder *d, bool hevc,
                                 const uint8_t **parameters, size_t *sizes) {
    CMVideoFormatDescriptionRef format = NULL;
    OSStatus status = hevc ?
        CMVideoFormatDescriptionCreateFromHEVCParameterSets(NULL, 3, parameters, sizes, 4, NULL, &format) :
        CMVideoFormatDescriptionCreateFromH264ParameterSets(NULL, 2, parameters, sizes, 4, &format);
    if (status) return status;
    CMVideoDimensions dims = CMVideoFormatDescriptionGetDimensions(format);
    if (dims.width <= 0 || dims.height <= 0 || (int64_t)dims.width * dims.height > (16 << 20)) {
        CFRelease(format);
        return paramErr;
    }
    if (d->session && CMFormatDescriptionEqual(d->format,format)) {
        CFRelease(format);
        return noErr;
    }
    resetDecoder(d);
    d->format = format;
    VTDecompressionOutputCallbackRecord output = { received, d };
    NSDictionary *attributes = @{
        (id)kCVPixelBufferIOSurfacePropertiesKey: @{},
        (id)kCVPixelBufferPixelFormatTypeKey: @(kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange)
    };
    NSDictionary *spec = @{ (id)kVTVideoDecoderSpecification_EnableHardwareAcceleratedVideoDecoder: @YES };
    status = VTDecompressionSessionCreate(NULL, format, (CFDictionaryRef)spec, (CFDictionaryRef)attributes,
                                          &output, &d->session);
    if (!status) {
        VTSessionSetProperty(d->session, kVTDecompressionPropertyKey_RealTime, kCFBooleanTrue);
        d->hardware = -1;
        CFTypeRef actual = NULL;
        VTSessionCopyProperty(d->session, kVTDecompressionPropertyKey_UsingHardwareAcceleratedVideoDecoder,
                              NULL, &actual);
        if (actual) {
            if (CFGetTypeID(actual) == CFBooleanGetTypeID()) d->hardware = CFBooleanGetValue(actual);
            CFRelease(actual);
        }
    }
    return status;
}

int video_hardware_decoder(VideoDecoder *d) {
    return d && d->session ? d->hardware : -1;
}

// The Go buffer is borrowed only during this synchronous decode. No
// asynchronous decode or temporal reordering is requested from VideoToolbox.
int video_decode(VideoDecoder *d, const uint8_t *p, size_t size, int hevc, int *width, int *height) {
    @autoreleasepool {
        const uint8_t *parameters[3] = {0};
        size_t lengths[3] = {0};
        for (size_t offset = 0; offset < size;) {
            if (size - offset < 4) return paramErr;
            uint32_t len = OSReadBigInt32(p,offset);
            offset += 4;
            if (len < (hevc ? 2 : 1) || len > size - offset) return paramErr;
            int index = hevc ? ((p[offset] >> 1) & 63) - 32 : (p[offset] & 31) - 7;
            if (index >= 0 && index < (hevc ? 3 : 2)) {
                parameters[index] = p + offset;
                lengths[index] = len;
            }
            offset += len;
        }
        if (parameters[0] && parameters[1] && (!hevc || parameters[2])) {
            OSStatus status = configureDecoder(d,hevc,parameters,lengths);
            if (status) return status;
        }
        if (!d->session) return kVTVideoDecoderBadDataErr;
        // A block with owned storage also permits internal decoder retention.
        CMBlockBufferRef block = NULL;
        OSStatus status = CMBlockBufferCreateWithMemoryBlock(NULL, NULL, size, NULL, NULL,
                                                            0, size, 0, &block);
        if (status) return status;
        status = CMBlockBufferReplaceDataBytes(p,block,0,size);
        CMSampleBufferRef sample = NULL;
        if (!status) status = CMSampleBufferCreateReady(NULL, block, d->format, 1, 0, NULL, 1, &size, &sample);
        CFRelease(block);
        if (status) return status;
        d->status = kVTVideoDecoderBadDataErr;
        VTDecodeInfoFlags flags = 0;
        status = VTDecompressionSessionDecodeFrame(d->session, sample, 0, NULL, &flags);
        CFRelease(sample);
        if (status || d->status) return status ?: d->status;
        if (flags & kVTDecodeInfo_FrameDropped) return kVTVideoDecoderBadDataErr;
        *width = (int)CVPixelBufferGetWidth(d->image);
        *height = (int)CVPixelBufferGetHeight(d->image);
        return 0;
    }
}

void *video_image_copy(VideoDecoder *d) {
    return CVBufferRetain(d->image);
}

void video_image_release(void *image) {
    CVBufferRelease(image);
}

void video_decoder_destroy(VideoDecoder *d) {
    resetDecoder(d);
    CVBufferRelease(d->image);
    free(d);
}

// Use the hardware-backed YUV image directly, and downsample only for display.
void *video_jpeg(void *buffer, int maxDimension, const uint8_t **bytes, size_t *length) {
    @autoreleasepool {
        if (!buffer || maxDimension <= 0) return NULL;
        static CIContext *context;
        static CGColorSpaceRef space;
        static dispatch_once_t once;
        dispatch_once(&once, ^{
            context = [[CIContext alloc] initWithOptions:@{kCIContextCacheIntermediates: @NO}];
            space = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
        });
        CIImage *image = [CIImage imageWithCVPixelBuffer:(CVPixelBufferRef)buffer];
        CGFloat scale = MIN(1.0, maxDimension / MAX(image.extent.size.height, image.extent.size.width));
        if (scale < 1) {
            CGSize size = image.extent.size;
            CGAffineTransform fit = CGAffineTransformMakeScale(round(scale * size.width) / size.width,
                                                                round(scale * size.height) / size.height);
            image = [image imageByApplyingTransform:fit];
        }
        NSData *data = [context JPEGRepresentationOfImage:image colorSpace:space
            options:@{(id)kCGImageDestinationLossyCompressionQuality: @0.80}];
        if (!data.length) return NULL;
        *bytes = data.bytes;
        *length = data.length;
        return (void *)CFRetain((CFTypeRef)data);
    }
}

void *video_png(void *buffer, const uint8_t **bytes, size_t *length) {
    @autoreleasepool {
        CGImageRef image = NULL;
        if (!buffer || VTCreateCGImageFromCVPixelBuffer(buffer, NULL, &image)) return NULL;
        CFMutableDataRef data = CFDataCreateMutable(NULL, 0);
        if (!data) {
            CGImageRelease(image);
            return NULL;
        }
        CGImageDestinationRef dest = CGImageDestinationCreateWithData(data, CFSTR("public.png"), 1, NULL);
        if (dest) CGImageDestinationAddImage(dest, image, NULL);
        bool ok = dest && CGImageDestinationFinalize(dest);
        if (dest) CFRelease(dest);
        CGImageRelease(image);
        if (!ok) {
            CFRelease(data);
            return NULL;
        }
        *bytes = CFDataGetBytePtr(data);
        *length = CFDataGetLength(data);
        return data;
    }
}

void video_data_release(void *data) {
    CFRelease(data);
}
