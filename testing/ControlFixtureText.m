// Test-only native trace for the fixed screen, blank band, screen fixture.
// No image files, debugger attachment or device access.
#import <Foundation/Foundation.h>
#include <arpa/inet.h>
#include <execinfo.h>
#include <signal.h>
#include <unistd.h>
#include "video.h"

static void trace(int sig) {
    const char *stage = control_model_stage();
    write(STDERR_FILENO, stage, strlen(stage));
    write(STDERR_FILENO, "\n", 1);
    void *frames[32];
    int count = backtrace(frames, 32);
    backtrace_symbols_fd(frames, count, STDERR_FILENO);
    _exit(128 + sig);
}

int main(void) {
    signal(SIGABRT, trace);
    signal(SIGTRAP, trace);
    signal(SIGBUS, trace);
    signal(SIGSEGV, trace);
    signal(SIGILL, trace);
    static uint8_t plane[ControlTestWidth * ControlTestHeight];
    for (int i = 0; i < 3; i++) {
        @autoreleasepool {
            uint32_t dims[2];
            if (fread(dims, sizeof(dims), 1, stdin) != 1) return 1;
            uint32_t height = i == 1 ? ControlTestHeight / 4 : ControlTestHeight;
            if (ntohl(dims[0]) != ControlTestWidth || ntohl(dims[1]) != height ||
                fread(plane, ControlTestWidth, height, stdin) != (size_t)height) return 1;
            if (!control_live_lines(plane, ControlTestWidth, height)) return 2;
        }
    }
    return 0;
}
