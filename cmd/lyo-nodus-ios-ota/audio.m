#import "audio.h"
#import <AudioToolbox/AudioToolbox.h>
#import <os/lock.h>
#include <stdatomic.h>

// One iOS 27 system-output access unit is 10 ms at 48 kHz, stereo.
enum { Frames = 480, Channels = 2, Capacity = 8, BufferCount = 3 };
typedef int16_t Samples[Frames * Channels];

struct SystemOutput {
    AudioConverterRef codec;
    AudioQueueRef queue;
    os_unfair_lock lock;
    Samples ring[Capacity];
    unsigned head, count;
    uint64_t played;
    atomic_bool closing, failed;
};

typedef struct {
    const uint8_t *bytes;
    AudioStreamPacketDescription description;
} Packet;

static OSStatus supply(AudioConverterRef codec, UInt32 *packets, AudioBufferList *data,
                       AudioStreamPacketDescription **descriptions, void *opaque) {
    Packet *p = opaque;
    if (!p->bytes || !*packets) {
        *packets = 0;
        return noErr;
    }
    *packets = 1;
    data->mNumberBuffers = 1;
    data->mBuffers[0] = (AudioBuffer){Channels, p->description.mDataByteSize, (void *)p->bytes};
    if (descriptions) *descriptions = &p->description;
    p->bytes = NULL;
    return noErr;
}

// No decoding or allocation on the playback callback. Empty time slots
// contain silence. A full queue replaces the oldest slot to bound latency.
static void fillBuffer(void *opaque, AudioQueueRef queue, AudioQueueBufferRef buffer) {
    SystemOutput *out = opaque;
    if (atomic_load(&out->closing)) return;
    if (buffer->mUserData) out->played++;
    os_unfair_lock_lock(&out->lock);
    if (out->count) {
        memcpy(buffer->mAudioData, out->ring[out->head], sizeof(Samples));
        out->head = (out->head + 1) % Capacity;
        out->count--;
        buffer->mUserData = out;
    } else {
        memset(buffer->mAudioData, 0, sizeof(Samples));
        buffer->mUserData = NULL;
    }
    os_unfair_lock_unlock(&out->lock);
    buffer->mAudioDataByteSize = sizeof(Samples);
    if (AudioQueueEnqueueBuffer(queue, buffer, 0, NULL)) atomic_store(&out->failed, true);
}

uint64_t audio_output_close(SystemOutput *out) {
    if (!out) return 0;
    atomic_store(&out->closing, true);
    if (out->queue) {
        AudioQueueStop(out->queue, true);
        AudioQueueDispose(out->queue, true);
    }
    if (out->codec) AudioConverterDispose(out->codec);
    uint64_t played = out->played;
    free(out);
    return played;
}

SystemOutput *audio_output_create(void) {
    AudioStreamBasicDescription source = {
        .mSampleRate=48000, .mFormatID=kAudioFormatMPEG4AAC_ELD,
        .mFramesPerPacket=Frames, .mChannelsPerFrame=Channels
    };
    AudioStreamBasicDescription pcm = {
        .mSampleRate=48000, .mFormatID=kAudioFormatLinearPCM,
        .mFormatFlags=kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsPacked,
        .mBytesPerPacket=4, .mFramesPerPacket=1, .mBytesPerFrame=4,
        .mChannelsPerFrame=Channels, .mBitsPerChannel=16
    };
    const uint8_t config[] = {0xf8, 0xe6, 0x40, 0x00};
    SystemOutput *out = calloc(1, sizeof(*out));
    if (!out) return NULL;
    out->lock = OS_UNFAIR_LOCK_INIT;
    if (AudioConverterNew(&source, &pcm, &out->codec) ||
        AudioConverterSetProperty(out->codec, kAudioConverterDecompressionMagicCookie,
                                  sizeof(config), config) ||
        AudioQueueNewOutput(&pcm, fillBuffer, out, NULL, NULL, 0, &out->queue)) goto failed;
    for (int i = 0; i < BufferCount; i++) {
        AudioQueueBufferRef buffer;
        if (AudioQueueAllocateBuffer(out->queue, sizeof(Samples), &buffer)) goto failed;
        buffer->mUserData = NULL;
        fillBuffer(out, out->queue, buffer);
    }
    if (atomic_load(&out->failed) || AudioQueueStart(out->queue, NULL)) goto failed;
    return out;
failed:
    audio_output_close(out);
    return NULL;
}

int audio_output_play(SystemOutput *out, const uint8_t *data, uint32_t size) {
    if (!out || !size || atomic_load(&out->failed)) return -1;
    Packet p = {data, {.mDataByteSize=size}};
    Samples samples = {0};
    AudioBufferList list = {1, {{Channels, sizeof(samples), samples}}};
    UInt32 frames = Frames;
    if (AudioConverterFillComplexBuffer(out->codec, supply, &p, &frames, &list, NULL)) return -2;
    if (!frames) return 0;
    if (frames != Frames || list.mBuffers[0].mDataByteSize != sizeof(samples)) return -2;
    os_unfair_lock_lock(&out->lock);
    if (out->count == Capacity) {
        out->head = (out->head + 1) % Capacity;
        out->count--;
    }
    memcpy(out->ring[(out->head + out->count) % Capacity], samples, sizeof(samples));
    out->count++;
    os_unfair_lock_unlock(&out->lock);
    return 1;
}
