#pragma once
#include <stdint.h>

typedef struct SystemOutput SystemOutput;
SystemOutput *audio_output_create(void);
int audio_output_play(SystemOutput *, const uint8_t *, uint32_t);
uint64_t audio_output_close(SystemOutput *);
