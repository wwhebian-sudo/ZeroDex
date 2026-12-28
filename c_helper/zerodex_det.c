#define _POSIX_C_SOURCE 200809L
#include <dlfcn.h>
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

#include "onnxruntime_c_api.h"

#define INPUT_SIZE 320
#define NUM_CLASSES 80
#define REG_MAX 7
#define REG_BINS (REG_MAX + 1)
#define OUTPUT_COLS (NUM_CLASSES + 4 * REG_BINS) /* 112 */
#define TOTAL_ANCHORS 2125
#define MAX_DETS 256
#define SCORE_THRESH 0.38f
#define NMS_THRESH 0.45f

typedef struct {
    float x1, y1, x2, y2;
    float score;
    int cls;
} Box;

static const float MEAN_BGR[3] = {103.53f, 116.28f, 123.675f};
static const float STD_BGR[3]  = {57.375f, 57.12f, 58.395f};
static const int STRIDES[4]    = {8, 16, 32, 64};

static long now_ms(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return ts.tv_sec * 1000L + ts.tv_nsec / 1000000L;
}

static int read_exact(FILE *f, uint8_t *buf, size_t n) {
    size_t got = 0;
    while (got < n) {
        size_t r = fread(buf + got, 1, n - got, f);
        if (r == 0) return -1;
        got += r;
    }
    return 0;
}

static int cmp_box_desc(const void *a, const void *b) {
    const Box *ba = (const Box *)a;
    const Box *bb = (const Box *)b;
    if (ba->score < bb->score) return 1;
    if (ba->score > bb->score) return -1;
    return 0;
}

static float iou(const Box *a, const Box *b) {
    float xx1 = a->x1 > b->x1 ? a->x1 : b->x1;
    float yy1 = a->y1 > b->y1 ? a->y1 : b->y1;
    float xx2 = a->x2 < b->x2 ? a->x2 : b->x2;
    float yy2 = a->y2 < b->y2 ? a->y2 : b->y2;
    float w = xx2 - xx1;
    float h = yy2 - yy1;
    if (w <= 0.0f || h <= 0.0f) return 0.0f;
    float inter = w * h;
    float aa = (a->x2 - a->x1) * (a->y2 - a->y1);
    float ab = (b->x2 - b->x1) * (b->y2 - b->y1);
    float denom = aa + ab - inter;
    return denom > 0.0f ? inter / denom : 0.0f;
}

static float dfl_decode(const float *logits, int stride) {
    float m = logits[0];
    for (int i = 1; i < REG_BINS; i++) {
        if (logits[i] > m) m = logits[i];
    }
    float exps[REG_BINS];
    float sum = 0.0f;
    for (int i = 0; i < REG_BINS; i++) {
        exps[i] = expf(logits[i] - m);
        sum += exps[i];
    }
    float dist = 0.0f;
    for (int i = 0; i < REG_BINS; i++) {
        dist += (exps[i] / sum) * (float)i;
    }
    return dist * (float)stride;
}

static int decode_nanodet(const float *out, Box *boxes, int max_boxes) {
    int count = 0;
    int idx = 0;
    for (int s = 0; s < 4; s++) {
        int stride = STRIDES[s];
        int feat_w = (INPUT_SIZE + stride - 1) / stride;
        int feat_h = (INPUT_SIZE + stride - 1) / stride;
        for (int fy = 0; fy < feat_h; fy++) {
            for (int fx = 0; fx < feat_w; fx++) {
                if (idx >= TOTAL_ANCHORS) break;
                const float *row = out + (size_t)idx * OUTPUT_COLS;
                int best_cls = -1;
                float best_score = SCORE_THRESH;
                for (int c = 0; c < NUM_CLASSES; c++) {
                    if (row[c] > best_score) {
                        best_score = row[c];
                        best_cls = c;
                    }
                }
                if (best_cls >= 0 && count < max_boxes) {
                    const float *reg = row + NUM_CLASSES;
                    float cx = (float)fx * (float)stride;
                    float cy = (float)fy * (float)stride;
                    float dl = dfl_decode(reg + 0 * REG_BINS, stride);
                    float dt = dfl_decode(reg + 1 * REG_BINS, stride);
                    float dr = dfl_decode(reg + 2 * REG_BINS, stride);
                    float db = dfl_decode(reg + 3 * REG_BINS, stride);
                    float x1 = cx - dl;
                    float y1 = cy - dt;
                    float x2 = cx + dr;
                    float y2 = cy + db;
                    if (x1 < 0.0f) x1 = 0.0f;
                    if (y1 < 0.0f) y1 = 0.0f;
                    if (x2 > INPUT_SIZE) x2 = INPUT_SIZE;
                    if (y2 > INPUT_SIZE) y2 = INPUT_SIZE;
                    if (x2 - x1 > 4.0f && y2 - y1 > 4.0f) {
                        boxes[count].x1 = x1;
                        boxes[count].y1 = y1;
                        boxes[count].x2 = x2;
                        boxes[count].y2 = y2;
                        boxes[count].score = best_score;
                        boxes[count].cls = best_cls;
                        count++;
                    }
                }
                idx++;
            }
        }
    }

    qsort(boxes, (size_t)count, sizeof(Box), cmp_box_desc);

    int kept = 0;
    for (int i = 0; i < count; i++) {
        int suppress = 0;
        for (int j = 0; j < kept; j++) {
            if (boxes[i].cls == boxes[j].cls && iou(&boxes[i], &boxes[j]) > NMS_THRESH) {
                suppress = 1;
                break;
            }
        }
        if (!suppress) {
            boxes[kept++] = boxes[i];
            if (kept >= 12) break;
        }
    }
    return kept;
}

typedef const OrtApiBase *(ORT_API_CALL *OrtGetApiBaseFn)(void);

int main(int argc, char **argv) {
    if (argc < 2) {
        fprintf(stdout, "ERR missing model path\n");
        fflush(stdout);
        return 1;
    }
    const char *model_path = argv[1];

    const char *lib_candidates[] = {
        "/usr/share/ZeroDex/libonnxruntime.so.1.17.3",
        "./libonnxruntime.so.1.17.3",
        "/usr/share/ZeroDex/libonnxruntime.so.1.21.0",
        "/usr/lib/aarch64-linux-gnu/libonnxruntime.so.1.21.0",
        "libonnxruntime.so",
        NULL
    };
    void *handle = NULL;
    for (int i = 0; lib_candidates[i]; i++) {
        handle = dlopen(lib_candidates[i], RTLD_NOW);
        if (handle) break;
    }
    if (!handle) {
        fprintf(stdout, "ERR dlopen libonnxruntime failed: %s\n", dlerror());
        fflush(stdout);
        return 1;
    }

    OrtGetApiBaseFn get_api_base = (OrtGetApiBaseFn)dlsym(handle, "OrtGetApiBase");
    if (!get_api_base) {
        fprintf(stdout, "ERR OrtGetApiBase not found\n");
        fflush(stdout);
        return 1;
    }
    const OrtApi *ort = get_api_base()->GetApi(17);
    if (!ort) ort = get_api_base()->GetApi(ORT_API_VERSION);
    if (!ort) {
        fprintf(stdout, "ERR OrtApi version mismatch\n");
        fflush(stdout);
        return 1;
    }

    OrtEnv *env = NULL;
    OrtStatus *st = ort->CreateEnv(ORT_LOGGING_LEVEL_ERROR, "zerodex", &env);
    if (st) {
        fprintf(stdout, "ERR CreateEnv: %s\n", ort->GetErrorMessage(st));
        fflush(stdout);
        return 1;
    }

    OrtSessionOptions *opts = NULL;
    st = ort->CreateSessionOptions(&opts);
    if (st) {
        fprintf(stdout, "ERR CreateSessionOptions\n");
        fflush(stdout);
        return 1;
    }
    (void)ort->SetIntraOpNumThreads(opts, 4);
    (void)ort->SetSessionGraphOptimizationLevel(opts, ORT_ENABLE_BASIC);

    OrtSession *session = NULL;
    st = ort->CreateSession(env, model_path, opts, &session);
    if (st) {
        fprintf(stdout, "ERR CreateSession: %s\n", ort->GetErrorMessage(st));
        fflush(stdout);
        return 1;
    }

    OrtMemoryInfo *mem = NULL;
    st = ort->CreateCpuMemoryInfo(OrtArenaAllocator, OrtMemTypeDefault, &mem);
    if (st) {
        fprintf(stdout, "ERR CreateCpuMemoryInfo\n");
        fflush(stdout);
        return 1;
    }

    const char *input_names[]  = {"data"};
    const char *output_names[] = {"output"};
    int64_t input_shape[4]     = {1, 3, INPUT_SIZE, INPUT_SIZE};

    const size_t raw_size = (size_t)INPUT_SIZE * INPUT_SIZE * 3;
    uint8_t *raw = (uint8_t *)malloc(raw_size);
    float *tensor = (float *)malloc(raw_size * sizeof(float));
    Box *boxes = (Box *)malloc(MAX_DETS * sizeof(Box));
    if (!raw || !tensor || !boxes) {
        fprintf(stdout, "ERR out of memory\n");
        fflush(stdout);
        return 1;
    }

    fprintf(stdout, "READY\n");
    fflush(stdout);

    while (read_exact(stdin, raw, raw_size) == 0) {
        long t0 = now_ms();
        const int plane = INPUT_SIZE * INPUT_SIZE;
        for (int i = 0; i < plane; i++) {
            tensor[0 * plane + i] = ((float)raw[i * 3 + 0] - MEAN_BGR[0]) / STD_BGR[0];
            tensor[1 * plane + i] = ((float)raw[i * 3 + 1] - MEAN_BGR[1]) / STD_BGR[1];
            tensor[2 * plane + i] = ((float)raw[i * 3 + 2] - MEAN_BGR[2]) / STD_BGR[2];
        }

        OrtValue *in_val = NULL;
        st = ort->CreateTensorWithDataAsOrtValue(
            mem, tensor, raw_size * sizeof(float),
            input_shape, 4, ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT, &in_val);
        if (st) {
            fprintf(stdout, "{\"ms\":0,\"boxes\":[],\"error\":\"create_tensor\"}\n");
            fflush(stdout);
            continue;
        }

        OrtValue *out_val = NULL;
        st = ort->Run(session, NULL, input_names, (const OrtValue *const *)&in_val, 1,
                      output_names, 1, &out_val);
        if (st) {
            const char *msg = ort->GetErrorMessage(st);
            fprintf(stdout, "{\"ms\":0,\"boxes\":[],\"error\":\"%.60s\"}\n", msg ? msg : "run_failed");
            fflush(stdout);
            ort->ReleaseValue(in_val);
            continue;
        }

        float *out_data = NULL;
        st = ort->GetTensorMutableData(out_val, (void **)&out_data);
        int kept = 0;
        if (!st && out_data) {
            kept = decode_nanodet(out_data, boxes, MAX_DETS);
        }
        long ms = now_ms() - t0;

        fprintf(stdout, "{\"ms\":%ld,\"boxes\":[", ms);
        for (int i = 0; i < kept; i++) {
            if (i > 0) fputc(',', stdout);
            fprintf(stdout, "{\"cls\":%d,\"score\":%.3f,\"x1\":%.1f,\"y1\":%.1f,\"x2\":%.1f,\"y2\":%.1f}",
                    boxes[i].cls, boxes[i].score,
                    boxes[i].x1, boxes[i].y1, boxes[i].x2, boxes[i].y2);
        }
        fprintf(stdout, "]}\n");
        fflush(stdout);

        ort->ReleaseValue(out_val);
        ort->ReleaseValue(in_val);
    }

    free(boxes);
    free(tensor);
    free(raw);
    ort->ReleaseMemoryInfo(mem);
    ort->ReleaseSession(session);
    ort->ReleaseSessionOptions(opts);
    ort->ReleaseEnv(env);
    dlclose(handle);
    return 0;
}
