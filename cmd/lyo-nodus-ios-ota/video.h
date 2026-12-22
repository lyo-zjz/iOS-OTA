#pragma once
#include <stdint.h>
#include <stddef.h>

typedef struct VideoDecoder VideoDecoder;
VideoDecoder *video_decoder_create(void);
VideoDecoder *video_picture_create(const uint8_t *, size_t, int, int);
int video_decode(VideoDecoder *, const uint8_t *, size_t, int hevc, int *width, int *height);
void video_decoder_destroy(VideoDecoder *);
int video_hardware_decoder(VideoDecoder *);
void *video_image_copy(VideoDecoder *);
void video_image_release(void *);
void *video_png(void *, const uint8_t **, size_t *);
void *video_jpeg(void *, int, const uint8_t **, size_t *);
void video_data_release(void *);
enum { ControlTestWidth = 864, ControlTestHeight = 1536 };
void *control_test_image(void);
char *control_languages(void);
const char *control_model_stage(void);
int control_live_neural_engine(void);
#ifdef __OBJC__
@class NSArray;
NSArray *control_live_lines(const uint8_t *, int, int);
#endif
int control_grid(void *, uint8_t *, int, int, double, double);
void *control_text(void *, const uint8_t *, size_t, int, const uint8_t **, size_t *);

void *video_preview_create(uintptr_t);
void video_preview_present(void *, void *);
void video_preview_run(void *);
void video_preview_finish(void *);
void video_preview_destroy(void *);
extern void videoContact(uintptr_t, double, double, int);
