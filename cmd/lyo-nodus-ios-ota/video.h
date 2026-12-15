#pragma once
#include <stdint.h>
#include <stddef.h>

typedef struct VideoDecoder VideoDecoder;
VideoDecoder *video_decoder_create(void);
int video_decode(VideoDecoder *, const uint8_t *, size_t, int hevc, int *width, int *height);
void video_decoder_destroy(VideoDecoder *);
int video_hardware_decoder(VideoDecoder *);
void *video_image_copy(VideoDecoder *);
void video_image_release(void *);
void *video_png(void *, const uint8_t **, size_t *);
void *video_jpeg(void *, const uint8_t **, size_t *);
void video_data_release(void *);
void *control_test_image(void);
enum { ControlRead, ControlLive, ControlPreview };
char *control_languages(int);
int control_grid(void *, uint8_t *, int, int);
void *control_text(void *, const uint8_t *, size_t, double, double, int, const uint8_t **, size_t *);

void *video_preview_create(uintptr_t);
void video_preview_present(void *, void *);
void video_preview_run(void *);
void video_preview_finish(void *);
void video_preview_destroy(void *);
extern void videoContact(uintptr_t, double, double, int);
