#define ACCELERATE_NEW_LAPACK
#import <Foundation/Foundation.h>
#import <CoreML/CoreML.h>
#import <Accelerate/Accelerate.h>
#import "video.h"

// Only the private Control worker calls this file, serially. Both models,
// their inputs and the bounded work buffers live for that worker's lifetime.
enum {
    longSide = 1280, shortSide = 640, maxPixels = longSide * shortSide,
    lineWidth = 320, lineHeight = 48, steps = 40, features = 120, classes = 18710
};

typedef struct {
    MLModel *model;
    MLMultiArray *input;
    MLDictionaryFeatureProvider *provider;
    int width, height;
} Network;

static Network portrait, landscape, reader;
static NSArray<NSString *> *alphabet;
static uint8_t scaled[maxPixels], foreground[maxPixels];
static int component[maxPixels];
static float weights[features * classes], biases[classes];
static float activations[steps * features], logits[steps * classes];
static BOOL neuralEngine;
int control_live_neural_engine(void) { return neuralEngine; }

// Stages are fixed labels. Worker errors never include image contents,
// file paths or the framework's unrestricted diagnostic messages.
static const char *stage = "initialize";
const char *control_model_stage(void) { return stage; }

static BOOL bindInput(Network *net, MLModel *model, int width, int height) {
    if (!model) return NO;
    net->model = [model retain];
    net->width = width;
    net->height = height;
    net->input = [[MLMultiArray alloc] initWithShape:@[@1, @3, @(height), @(width)]
                                          dataType:MLMultiArrayDataTypeFloat16 error:NULL];
    if (!net->input) return NO;
    net->provider = [[MLDictionaryFeatureProvider alloc]
        initWithDictionary:@{@"x": net->input} error:NULL];
    return net->provider != nil;
}

static BOOL loadNetworks(void) {
    MLModelConfiguration *config = [[[MLModelConfiguration alloc] init] autorelease];
    config.computeUnits = MLComputeUnitsCPUOnly;
    for (id<MLComputeDeviceProtocol> device in MLModel.availableComputeDevices) {
        if ([device isKindOfClass:MLNeuralEngineComputeDevice.class]) {
            neuralEngine = YES;
            config.computeUnits = MLComputeUnitsCPUAndNeuralEngine;
            break;
        }
    }
    // The full portrait image and the wide entering band use one detector.
    stage = "load_detector";
    NSURL *det = [NSURL fileURLWithPath:@"det.mlmodelc" isDirectory:YES];
    MLModel *model = [MLModel modelWithContentsOfURL:det configuration:config error:NULL];
    if (!bindInput(&portrait, model, shortSide, longSide) ||
        !bindInput(&landscape, model, longSide, shortSide)) return NO;
    stage = "load_reader";
    NSURL *rec = [NSURL fileURLWithPath:@"rec.mlmodelc" isDirectory:YES];
    model = [MLModel modelWithContentsOfURL:rec configuration:config error:NULL];
    return bindInput(&reader, model, lineWidth, lineHeight);
}

static BOOL loadAlphabet(void) {
    stage = "load_alphabet";
    NSData *data = [NSData dataWithContentsOfFile:@"characters.txt"];
    if (!data.length || data.length > (1 << 20)) return NO;
    const uint8_t *start = data.bytes, *end = start + data.length;
    // Split on literal LF bytes. Normalizing Unicode or splitting graphemes
    // changes indices around stand-alone combining marks in this alphabet.
    NSMutableArray *list = [NSMutableArray arrayWithObject:@""]; // CTC blank
    while (start < end) {
        const uint8_t *lf = memchr(start, '\n', (size_t)(end - start));
        if (!lf || lf == start) return NO;
        NSString *token = [[[NSString alloc] initWithBytes:start length:lf-start
                                                encoding:NSUTF8StringEncoding] autorelease];
        if (!token) return NO;
        [list addObject:token];
        start = lf + 1;
    }
    [list addObject:@" "];
    if (list.count != classes) return NO;
    alphabet = [list copy];
    return YES;
}

// Format 2 stores one little-endian FP16 row per character followed by
// the biases. Transpose once so the per-line matrix multiply reads rows.
static BOOL loadHead(void) {
    stage = "load_head";
    NSData *data = [NSData dataWithContentsOfFile:@"head.bin" options:NSDataReadingMappedIfSafe error:NULL];
    if (data.length != sizeof(__fp16) * classes * (features + 1)) return NO;
    const __fp16 *packed = data.bytes;
    for (int i = 0; i < classes; ++i) {
        for (int j = 0; j < features; ++j) {
            weights[j * classes + i] = packed[i * features + j];
        }
        biases[i] = packed[classes * features + i];
    }
    return YES;
}

// Resize the original luma crop, preserving the source stride. Both models
// use planar RGB half floats with different normalization and zero padding.
static BOOL prepareInput(Network *net, const uint8_t *pixels, int stride, int w, int h,
                         int width, int height) {
    BOOL detect = net != &reader;
    stage = detect ? "detector_input" : "reader_input";
    if (width < 1 || height < 1 || width > net->width || height > net->height) return NO;
    vImage_Buffer src = { (void *)pixels, (size_t)h, (size_t)w, (size_t)stride };
    vImage_Buffer dst = { scaled, (size_t)height, (size_t)width, (size_t)width };
    if (vImageScale_Planar8(&src, &dst, NULL, kvImageNoFlags)) return NO;
    __block BOOL ready = NO;
    [net->input getMutableBytesWithHandler:^(void *data, NSInteger size, NSArray<NSNumber *> *strides) {
        if (!data || strides.count != 4) return;
        NSInteger plane = strides[1].integerValue, pitch = strides[2].integerValue, step = strides[3].integerValue;
        if (step <= 0 || pitch <= 0 || plane <= 0 ||
            2 * plane + (height-1) * pitch + (width-1) * step >= size / 2) return;
        __fp16 *out = data;
        memset(out, 0, size);
        for (int y = 0; y < height; ++y) {
            for (int x = 0; x < width; ++x) {
                NSInteger i = y * pitch + x * step;
                float z = scaled[y * width + x] / 255.f;
                if (detect) {
                    out[i] = (z - .485f) / .229f;
                    out[i + plane] = (z - .456f) / .224f;
                    out[i + plane * 2] = (z - .406f) / .225f;
                } else {
                    out[i] = out[i + plane] = out[i + plane * 2] = z * 2 - 1;
                }
            }
        }
        ready = YES;
    }];
    return ready;
}

typedef struct {
    const __fp16 *data;
    NSInteger pitch, step;
} Output;

static BOOL predict(Network *net, NSString *key, int height, int width, void (^consume)(Output)) {
    stage = net == &reader ? "reader_prediction" : "detector_prediction";
    id<MLFeatureProvider> result = [net->model predictionFromFeatures:net->provider error:NULL];
    if (!result) return NO;
    stage = net == &reader ? "reader_output" : "detector_output";
    MLMultiArray *values = [result featureValueForName:key].multiArrayValue;
    if (values.dataType != MLMultiArrayDataTypeFloat16 || values.count != width * height ||
        values.shape.count < 2 || values.shape.lastObject.intValue != width ||
        values.shape[values.shape.count - 2].intValue != height) return NO;
    __block BOOL ready = NO;
    [values getBytesWithHandler:^(const void *data, NSInteger size) {
        NSArray<NSNumber *> *strides = values.strides;
        if (!data || strides.count < 2) return;
        NSInteger step = strides.lastObject.integerValue, pitch = strides[strides.count-2].integerValue;
        if (step <= 0 || pitch <= 0 || (height-1)*pitch + (width-1)*step >= size/2) return;
        consume((Output){data, pitch, step});
        ready = YES;
    }];
    return ready;
}

// Run the large classification layer in bounded CPU scratch space. Only
// emitted symbols need the normalized probability of the winning class.
static NSString *decodeText(float *confidence) {
    stage = "classify";
    cblas_sgemm(CblasRowMajor, CblasNoTrans, CblasNoTrans, steps, classes, features,
                1, activations, features, weights, classes, 0, logits, classes);
    NSMutableString *text = [NSMutableString string];
    vDSP_Length previous = 0;
    int tokens = 0;
    float total = 0;
    for (int t = 0; t < steps; ++t) {
        float *row = logits + t * classes;
        vDSP_vadd(row, 1, biases, 1, row, 1, classes);
        float maximum;
        vDSP_Length best;
        vDSP_maxvi(row, 1, &maximum, &best, classes);
        if (!isfinite(maximum) || best >= classes) return nil;
        if (best && best != previous) {
            float offset = -maximum, sum;
            int length = classes;
            vDSP_vsadd(row, 1, &offset, row, 1, classes);
            vvexpf(row, row, &length);
            vDSP_sve(row, 1, &sum, classes);
            if (!isfinite(sum) || sum <= 0) return nil;
            total += 1.f / sum;
            [text appendString:alphabet[best]];
            ++tokens;
        }
        previous = best;
    }
    *confidence = tokens ? total / tokens : 0;
    return text;
}

static NSString *readLine(const uint8_t *pixels, int stride, int w, int h, float *confidence) {
    int width = MIN(lineWidth, (w * lineHeight + h - 1) / h);
    if (!prepareInput(&reader, pixels, stride, w, h, width, lineHeight)) return nil;
    BOOL ok = predict(&reader, @"features", steps, features, ^(Output out) {
        for (int t = 0; t < steps; ++t) {
            for (int i = 0; i < features; ++i) {
                activations[t * features + i] = out.data[t * out.pitch + i * out.step];
            }
        }
    });
    return ok ? decodeText(confidence) : nil;
}

// The phone supplies upright portrait UI. Grow each eight-connected region
// on the detection map and restore a rectangular crop on the original band.
// The empty outer border makes all eight neighbor offsets safe.
static CGRect lineBounds(Output map, int index, int scaledWidth, int scaledHeight,
                         int width, int height) {
    int side = scaledWidth;
    const int delta[] = { -1, 1, -side, side, -side+1, side-1, -side-1, side+1 };
    int count = 1, left = scaledWidth, top = scaledHeight, right = 0, bottom = 0;
    float sum = 0;
    component[0] = index;
    foreground[index] = 0;
    for (int k = 0; k < count; ++k) {
        int p = component[k], x = p % side, y = p / side;
        sum += map.data[y * map.pitch + x * map.step];
        left = MIN(left, x);
        right = MAX(right, x + 1);
        top = MIN(top, y);
        bottom = MAX(bottom, y + 1);
        for (int j = 0; j < 8; ++j) {
            int q = p + delta[j];
            if (foreground[q]) {
                foreground[q] = 0;
                component[count++] = q;
            }
        }
    }
    int w = right - left, h = bottom - top;
    if (w < 3 || h < 3 || count < 10 || sum / count < .45f) return CGRectZero;
    double pad = 1.4 * w * h / (2 * (w + h));
    left = MAX(0, (int)floor((left - pad) * width / scaledWidth));
    top = MAX(0, (int)floor((top - pad) * height / scaledHeight));
    right = MIN(width, (int)ceil((right + pad) * width / scaledWidth));
    bottom = MIN(height, (int)ceil((bottom + pad) * height / scaledHeight));
    return CGRectMake(left, top, right - left, bottom - top);
}

NSArray *control_live_lines(const uint8_t *pixels, int width, int height) {
    static dispatch_once_t once;
    static BOOL ready;
    dispatch_once(&once, ^{
        ready = loadAlphabet() && loadHead() && loadNetworks();
    });
    if (!ready || !pixels || width < 1 || height < 1) return nil;
    Network *detector = width > height ? &landscape : &portrait;
    double scale = MIN((double)detector->width / width, (double)detector->height / height);
    int w = MAX(32, (int)round(width * scale / 32) * 32);
    int h = MAX(32, (int)round(height * scale / 32) * 32);
    if (!prepareInput(detector, pixels, width, width, height, w, h)) return nil;
    CGRect boxes[512];
    CGRect *regions = boxes;
    __block int count = 0;
    BOOL ok = predict(detector, @"prob", detector->height, detector->width, ^(Output map) {
        memset(foreground, 0, w * h);
        for (int y = 1; y < h - 1; ++y) {
            for (int x = 1; x < w - 1; ++x) {
                foreground[y * w + x] = map.data[y * map.pitch + x * map.step] > .2f;
            }
        }
        for (int i = w; i < (h - 1) * w && count < 512; ++i) {
            if (!foreground[i]) continue;
            CGRect box = lineBounds(map, i, w, h, width, height);
            if (!CGRectIsEmpty(box)) regions[count++] = box;
        }
    });
    if (!ok) return nil;
    NSMutableArray *lines = [NSMutableArray array];
    for (int i = 0; i < count; ++i) {
        CGRect box = boxes[i];
        @autoreleasepool {
            float score = 0;
            NSString *s = readLine(pixels + (int)box.origin.y * width + (int)box.origin.x,
                                   width, (int)box.size.width, (int)box.size.height, &score);
            if (!s) return nil;
            if (s.length && score >= .45f) {
                [lines addObject:@{@"text": s, @"confidence": @(score),
                    @"bounds": @[@(box.origin.x/width), @(box.origin.y/height),
                                 @(box.size.width/width), @(box.size.height/height)]}];
            }
        }
    }
    return lines;
}
