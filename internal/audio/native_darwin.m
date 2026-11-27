//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import <CoreAudio/CoreAudio.h>
#include <libproc.h>
#include <sys/proc_info.h>
#include <stdlib.h>
#include <string.h>
#include "native.h"

static AudioObjectPropertyAddress property(AudioObjectPropertySelector selector, AudioObjectPropertyScope scope) {
    return (AudioObjectPropertyAddress){selector, scope, kAudioObjectPropertyElementMain};
}

static OSStatus read_value(AudioObjectID object, AudioObjectPropertySelector selector,
                           AudioObjectPropertyScope scope, void *value, UInt32 size) {
    AudioObjectPropertyAddress address = property(selector, scope);
    return AudioObjectGetPropertyData(object, &address, 0, NULL, &size, value);
}

static void read_string(AudioObjectID object, AudioObjectPropertySelector selector, char *out, size_t size) {
    CFStringRef value = NULL;
    if (read_value(object, selector, kAudioObjectPropertyScopeGlobal, &value, sizeof(value)) == noErr && value) {
        if (!CFStringGetCString(value, out, size, kCFStringEncodingUTF8)) {
            out[0] = '\0';
        }
        CFRelease(value);
    }
}

int mf_default_output(MFOutput *out) {
    AudioDeviceID device = kAudioObjectUnknown;
    UInt32 alive = 0;
    UInt32 muted = 0;
    AudioObjectPropertyScope global = kAudioObjectPropertyScopeGlobal;
    if (read_value(kAudioObjectSystemObject, kAudioHardwarePropertyDefaultOutputDevice,
                   global, &device, sizeof(device)) != noErr || device == kAudioObjectUnknown) {
        return 0;
    }
    if (read_value(device, kAudioDevicePropertyDeviceIsAlive, global, &alive, sizeof(alive)) != noErr || !alive) {
        return 0;
    }
    read_string(device, kAudioObjectPropertyName, out->name, sizeof(out->name));
    read_string(device, kAudioDevicePropertyDeviceUID, out->uid, sizeof(out->uid));
    read_value(device, kAudioDevicePropertyTransportType, global, &out->transport, sizeof(out->transport));
    read_value(device, kAudioDevicePropertyNominalSampleRate, global, &out->rate, sizeof(out->rate));
    read_value(device, kAudioDevicePropertyDeviceIsRunningSomewhere, global, &out->running, sizeof(out->running));
    out->mute = -1;
    if (read_value(device, kAudioDevicePropertyMute, kAudioObjectPropertyScopeOutput, &muted, sizeof(muted)) == noErr) {
        out->mute = muted != 0;
    }
    return 1;
}

int mf_audio_client_ids(uint32_t **out, uint32_t *count) {
    AudioObjectPropertyAddress address = property(kAudioHardwarePropertyProcessObjectList, kAudioObjectPropertyScopeGlobal);
    AudioObjectID system = kAudioObjectSystemObject;
    UInt32 size = 0;
    if (!AudioObjectHasProperty(system, &address) ||
        AudioObjectGetPropertyDataSize(system, &address, 0, NULL, &size) != noErr ||
        size > 4096 * sizeof(AudioObjectID)) {
        return 0;
    }
    if (size == 0) {
        return 1;
    }
    *out = malloc(size);
    if (*out == NULL) {
        return 0;
    }
    if (AudioObjectGetPropertyData(system, &address, 0, NULL, &size, *out) != noErr) {
        free(*out);
        *out = NULL;
        return 0;
    }
    *count = size / sizeof(AudioObjectID);
    return 1;
}

int mf_audio_client(uint32_t objectID, MFClient *out) {
    AudioObjectPropertyScope global = kAudioObjectPropertyScopeGlobal;
    if (read_value(objectID, kAudioProcessPropertyPID, global, &out->pid, sizeof(out->pid)) != noErr || out->pid <= 1) {
        return 0;
    }
    if (read_value(objectID, kAudioProcessPropertyIsRunningInput, global, &out->input, sizeof(out->input)) != noErr ||
        read_value(objectID, kAudioProcessPropertyIsRunningOutput, global, &out->output, sizeof(out->output)) != noErr) {
        return 0;
    }
    read_string(objectID, kAudioProcessPropertyBundleID, out->bundle, sizeof(out->bundle));
    return 1;
}

int mf_process(int pid, MFProcess *out) {
    struct proc_bsdinfo info = {0};
    if (pid <= 1 || proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &info, sizeof(info)) != sizeof(info) ||
        proc_pidpath(pid, out->path, sizeof(out->path)) <= 0) {
        return 0;
    }
    out->uid = info.pbi_uid;
    out->startSeconds = info.pbi_start_tvsec;
    out->startMicroseconds = info.pbi_start_tvusec;
    return 1;
}

int mf_quit_application(int pid, const char *bundleID, const char *bundlePath) {
    @autoreleasepool {
        NSRunningApplication *app = [NSRunningApplication runningApplicationWithProcessIdentifier:pid];
        if (!app || app.terminated ||
            ![app.bundleIdentifier isEqualToString:[NSString stringWithUTF8String:bundleID]] ||
            ![app.bundleURL.path isEqualToString:[NSString stringWithUTF8String:bundlePath]]) {
            return 0;
        }
        return [app terminate] ? 1 : 0;
    }
}
