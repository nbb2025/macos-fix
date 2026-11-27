#include <stdint.h>

typedef struct {
    char name[256];
    char uid[512];
    uint32_t transport;
    double rate;
    uint32_t running;
    int mute;
} MFOutput;

typedef struct {
    int32_t pid;
    uint32_t input;
    uint32_t output;
    char bundle[256];
} MFClient;

typedef struct {
    uint32_t uid;
    uint64_t startSeconds;
    uint64_t startMicroseconds;
    char path[4096];
} MFProcess;

int mf_default_output(MFOutput *out);
int mf_audio_client_ids(uint32_t **out, uint32_t *count);
int mf_audio_client(uint32_t objectID, MFClient *out);
int mf_process(int pid, MFProcess *out);
int mf_quit_application(int pid, const char *bundleID, const char *bundlePath);
