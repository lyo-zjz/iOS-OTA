#pragma once
#import <CoreML/CoreML.h>

// Build and load the same graph on this Mac.
static inline int control_has_neural_engine(void) {
    @autoreleasepool {
        for (id<MLComputeDeviceProtocol> device in MLModel.availableComputeDevices) {
            if ([device isKindOfClass:MLNeuralEngineComputeDevice.class]) return 1;
        }
        return 0;
    }
}
