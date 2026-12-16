// Drive the real synchronous callback with the outcomes that a healthy
// HEVC fixture cannot reliably elicit from a hardware decoder.
#import "../video_decoder.m"
#include <assert.h>

int main(void) {
    @autoreleasepool {
        VideoDecoder *d = video_decoder_create();
        CVPixelBufferRef image = NULL;
        CMTime t = kCMTimeInvalid;
        assert(CVPixelBufferCreate(NULL, 8, 8, kCVPixelFormatType_32BGRA, NULL, &image) == 0);
        received(d, NULL, noErr, 0, image, t, t);
        assert(!d->status && d->image == image);
        received(d, NULL, noErr, 0, NULL, t, t);
        assert(d->status != noErr);
        received(d, NULL, noErr, kVTDecodeInfo_FrameDropped, image, t, t);
        assert(d->status != noErr);
        received(d, NULL, paramErr, 0, image, t, t);
        assert(d->status == paramErr);
        received(d, NULL, noErr, 0, image, t, t);
        assert(!d->status && d->image == image);
        CVPixelBufferRelease(image);
        video_decoder_destroy(d);
    }
}
