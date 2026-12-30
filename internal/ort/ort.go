// Package ort runs ONNX models through ONNX Runtime's C API, called with cgo.
//
// It is the Linux counterpart of LiferCull's Windows wrapper and keeps the
// same API and the same rules, so the bird ID code ports with few changes.
// The compiler finds the header and the library through the environment
// (CGO_CFLAGS and CGO_LDFLAGS), so no path is written here.
//
// Rules this package keeps so the garbage collector and cgo's pointer rules
// can never be surprised:
//
//   - ONNX Runtime never keeps a pointer into Go memory: the input tensor is
//     allocated by ONNX Runtime and copied into, and the output is copied out
//     before the call returns;
//   - a Go pointer is passed to C only for the length of one call, and what it
//     points at holds no Go pointers (plain float32 and int64 arrays);
//   - name strings and every other object ONNX Runtime hands back live in C
//     memory and are released in Close.
package ort

/*
#cgo LDFLAGS: -lonnxruntime
#include <stdlib.h>
#include <string.h>
#include <onnxruntime_c_api.h>

static const OrtApi* lc_api;
static OrtEnv* lc_env;
static OrtAllocator* lc_alloc;

// lc_quiet turns ONNX Runtime's telemetry off for this process. Microsoft's
// official builds send usage events to Microsoft and keep a device id and a
// cache under ~/.cache/Microsoft, on Linux too (docs/Privacy.md of ONNX
// Runtime). DisableTelemetryEvents alone is not enough: the id and a first
// event can exist before it can be called. This variable, set before the
// library makes its environment, stops the uploader, the events and the id
// from ever being created. LiferCam sends nothing anywhere.
static void lc_quiet(void) { setenv("ORT_DISABLE_TELEMETRY", "1", 1); }
static int lc_is_quiet(void) {
	const char* v = getenv("ORT_DISABLE_TELEMETRY");
	return v != NULL && strcmp(v, "1") == 0;
}

// lc_init makes the process-wide environment. It returns NULL on success or
// a status the caller must release.
static OrtStatus* lc_init(const char* id) {
	lc_quiet();
	lc_api = OrtGetApiBase()->GetApi(ORT_API_VERSION);
	if (lc_api == NULL) {
		return NULL;
	}
	OrtStatus* st = lc_api->CreateEnv(ORT_LOGGING_LEVEL_WARNING, id, &lc_env);
	if (st != NULL) {
		return st;
	}
	// A refusal is not fatal; the caller never looks at it.
	OrtStatus* t = lc_api->DisableTelemetryEvents(lc_env);
	if (t != NULL) {
		lc_api->ReleaseStatus(t);
	}
	return lc_api->GetAllocatorWithDefaultOptions(&lc_alloc);
}

static int lc_have_api(void) { return lc_api != NULL; }
static const char* lc_version(void) { return OrtGetApiBase()->GetVersionString(); }
static const char* lc_msg(OrtStatus* st) { return lc_api->GetErrorMessage(st); }
static void lc_release_status(OrtStatus* st) { lc_api->ReleaseStatus(st); }

static OrtStatus* lc_session_options(int threads, int nospin, int noarena, OrtSessionOptions** out) {
	OrtSessionOptions* o = NULL;
	OrtStatus* st = lc_api->CreateSessionOptions(&o);
	if (st != NULL) return st;
	if ((st = lc_api->SetIntraOpNumThreads(o, threads)) != NULL) goto fail;
	if ((st = lc_api->SetInterOpNumThreads(o, 1)) != NULL) goto fail;
	if ((st = lc_api->SetSessionExecutionMode(o, ORT_SEQUENTIAL)) != NULL) goto fail;
	if ((st = lc_api->SetSessionGraphOptimizationLevel(o, ORT_ENABLE_ALL)) != NULL) goto fail;
	if (nospin) {
		if ((st = lc_api->AddSessionConfigEntry(o, "session.intra_op.allow_spinning", "0")) != NULL) goto fail;
		if ((st = lc_api->AddSessionConfigEntry(o, "session.inter_op.allow_spinning", "0")) != NULL) goto fail;
	}
	if (noarena) {
		if ((st = lc_api->DisableCpuMemArena(o)) != NULL) goto fail;
	}
	*out = o;
	return NULL;
fail:
	lc_api->ReleaseSessionOptions(o);
	return st;
}

// lc_has_cuda says whether this build of the library has the CUDA provider at
// all. The processor-only library does not, and asking it for one would only
// make it write an error of its own.
static int lc_has_cuda(void) {
	char** names = NULL;
	int n = 0, found = 0;
	OrtStatus* st = lc_api->GetAvailableProviders(&names, &n);
	if (st != NULL) {
		lc_api->ReleaseStatus(st);
		return 0;
	}
	for (int i = 0; i < n; i++) {
		if (strcmp(names[i], "CUDAExecutionProvider") == 0) found = 1;
	}
	st = lc_api->ReleaseAvailableProviders(names, n);
	if (st != NULL) lc_api->ReleaseStatus(st);
	return found;
}

// lc_add_cuda asks for the first NVIDIA card. The library loads the provider,
// and with it CUDA and cuDNN, at this moment. kSameAsRequested keeps the
// provider from taking card memory in doubling steps. use_tf32 is off so that a
// card of the RTX kind does not round float32 sums to TF32: the finder then
// gives the processor's boxes and scores (docs/load.md). ONNX Runtime's warnings
// about the few steps it leaves to the processor are not written.
static OrtStatus* lc_add_cuda(OrtSessionOptions* o) {
	OrtCUDAProviderOptionsV2* c = NULL;
	OrtStatus* st = lc_api->CreateCUDAProviderOptions(&c);
	if (st != NULL) return st;
	const char* keys[] = {"device_id", "arena_extend_strategy", "use_tf32"};
	const char* values[] = {"0", "kSameAsRequested", "0"};
	if ((st = lc_api->UpdateCUDAProviderOptions(c, keys, values, 3)) != NULL) goto done;
	if ((st = lc_api->SessionOptionsAppendExecutionProvider_CUDA_V2(o, c)) != NULL) goto done;
	st = lc_api->SetSessionLogSeverityLevel(o, ORT_LOGGING_LEVEL_ERROR);
done:
	lc_api->ReleaseCUDAProviderOptions(c);
	return st;
}

static OrtStatus* lc_create_session(const char* path, int threads, int nospin, int noarena, int cuda, OrtSession** out) {
	OrtSessionOptions* o = NULL;
	OrtStatus* st = lc_session_options(threads, nospin, noarena, &o);
	if (st != NULL) return st;
	if (cuda && (st = lc_add_cuda(o)) != NULL) {
		lc_api->ReleaseSessionOptions(o);
		return st;
	}
	st = lc_api->CreateSession(lc_env, path, o, out);
	lc_api->ReleaseSessionOptions(o);
	return st;
}

static OrtStatus* lc_count(OrtSession* s, int inputs, size_t* n) {
	return inputs ? lc_api->SessionGetInputCount(s, n) : lc_api->SessionGetOutputCount(s, n);
}

static OrtStatus* lc_name(OrtSession* s, int inputs, size_t i, char** out) {
	return inputs ? lc_api->SessionGetInputName(s, i, lc_alloc, out) : lc_api->SessionGetOutputName(s, i, lc_alloc, out);
}

static void lc_free_name(char* p) {
	OrtStatus* st = lc_api->AllocatorFree(lc_alloc, p);
	if (st != NULL) lc_api->ReleaseStatus(st);
}

static void lc_close(OrtSession* s) { lc_api->ReleaseSession(s); }

static OrtStatus* lc_new_run_options(OrtRunOptions** ro) { return lc_api->CreateRunOptions(ro); }
static void lc_free_run_options(OrtRunOptions* ro) { lc_api->ReleaseRunOptions(ro); }
static OrtStatus* lc_terminate(OrtRunOptions* ro) { return lc_api->RunOptionsSetTerminate(ro); }

// lc_run copies input (count floats) into a tensor ONNX Runtime allocates,
// runs the model and returns the one output asked for as an OrtValue the caller reads
// with lc_read and frees with lc_free_value.
static OrtStatus* lc_run(OrtSession* s, OrtRunOptions* ro, const char* in_name, const char* out_name,
		const int64_t* shape, size_t rank, const float* input, size_t count, OrtValue** out) {
	OrtValue* in = NULL;
	OrtStatus* st = lc_api->CreateTensorAsOrtValue(lc_alloc, shape, rank, ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT, &in);
	if (st != NULL) return st;
	void* data = NULL;
	st = lc_api->GetTensorMutableData(in, &data);
	if (st != NULL) {
		lc_api->ReleaseValue(in);
		return st;
	}
	memcpy(data, input, count * sizeof(float));
	const char* in_names[1] = {in_name};
	const char* out_names[1] = {out_name};
	const OrtValue* ins[1] = {in};
	OrtValue* outs[1] = {NULL};
	st = lc_api->Run(s, ro, in_names, ins, 1, out_names, 1, outs);
	lc_api->ReleaseValue(in);
	if (st != NULL) {
		if (outs[0] != NULL) lc_api->ReleaseValue(outs[0]);
		return st;
	}
	*out = outs[0];
	return NULL;
}

static void lc_free_value(OrtValue* v) { lc_api->ReleaseValue(v); }

// lc_output_shape reads the shape the model declares for output i: the rank
// and up to 8 dims, where a dim the model leaves open is negative.
static OrtStatus* lc_output_shape(OrtSession* s, size_t i, size_t* rank, int64_t* dims) {
	OrtTypeInfo* ti = NULL;
	OrtStatus* st = lc_api->SessionGetOutputTypeInfo(s, i, &ti);
	if (st != NULL) return st;
	const OrtTensorTypeAndShapeInfo* info = NULL; // owned by ti
	*rank = 0;
	if ((st = lc_api->CastTypeInfoToTensorInfo(ti, &info)) != NULL) goto done;
	if (info == NULL) goto done; // not a tensor
	if ((st = lc_api->GetDimensionsCount(info, rank)) != NULL) goto done;
	if (*rank > 0 && *rank <= 8) st = lc_api->GetDimensions(info, dims, *rank);
done:
	lc_api->ReleaseTypeInfo(ti);
	return st;
}

// lc_read describes an output tensor: element type, rank, up to 8 dims, the
// element count and the address of its data (valid until lc_free_value).
static OrtStatus* lc_read(OrtValue* v, int* elem, size_t* rank, int64_t* dims, size_t* count, float** data) {
	OrtTensorTypeAndShapeInfo* info = NULL;
	OrtStatus* st = lc_api->GetTensorTypeAndShape(v, &info);
	if (st != NULL) return st;
	ONNXTensorElementDataType et;
	if ((st = lc_api->GetTensorElementType(info, &et)) != NULL) goto done;
	*elem = (int)et;
	if ((st = lc_api->GetDimensionsCount(info, rank)) != NULL) goto done;
	if (*rank > 0 && *rank <= 8) {
		if ((st = lc_api->GetDimensions(info, dims, *rank)) != NULL) goto done;
	}
	if ((st = lc_api->GetTensorShapeElementCount(info, count)) != NULL) goto done;
	st = lc_api->GetTensorMutableData(v, (void**)data);
done:
	lc_api->ReleaseTensorTypeAndShapeInfo(info);
	return st;
}
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unsafe"
)

// WantVersion is the ONNX Runtime release this build is pinned to.
const WantVersion = "1.30.0"

const elemFloat = 1 // ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT

var (
	loadOnce sync.Once
	loadErr  error
)

// statusErr turns an OrtStatus* into an error and releases it. A nil status
// is no error.
func statusErr(op string, st *C.OrtStatus) error {
	if st == nil {
		return nil
	}
	err := fmt.Errorf("onnxruntime %s: %s", op, C.GoString(C.lc_msg(st)))
	C.lc_release_status(st)
	return err
}

// Telemetry is switched off before anything else can touch the library.
func init() { C.lc_quiet() }

// quiet reports whether the library sees the switch (Go's own copy of the
// environment does not show what C set).
func quiet() bool { return C.lc_is_quiet() != 0 }

// load checks the library's version against the header this build compiled
// against and makes the process-wide environment. It runs once.
func load() error {
	loadOnce.Do(func() {
		if v := Version(); v != WantVersion {
			loadErr = fmt.Errorf("onnxruntime library is version %q, this build expects %s", v, WantVersion)
			return
		}
		id := C.CString("lifercam")
		defer C.free(unsafe.Pointer(id))
		if err := statusErr("CreateEnv", C.lc_init(id)); err != nil {
			loadErr = err
			return
		}
		if C.lc_have_api() == 0 {
			loadErr = fmt.Errorf("onnxruntime library does not offer API version %d", C.ORT_API_VERSION)
		}
	})
	return loadErr
}

// Version returns the version string of the ONNX Runtime library in use.
func Version() string { return C.GoString(C.lc_version()) }

// Options tunes a Session beyond its thread count.
type Options struct {
	// Threads is the intra-op thread count one Run may use.
	Threads int
	// NoSpin makes idle ONNX Runtime worker threads sleep instead of
	// busy-waiting for the next job. Spinning burns a core for a while after
	// every Run, which a box sharing its CPU with the camera readers cannot
	// afford.
	NoSpin bool
	// NoArena turns off ONNX Runtime's CPU memory arena, so memory goes back
	// to the system after a Run instead of staying pooled for the next one.
	NoArena bool
	// CUDA asks for the model to run on the first NVIDIA graphics card. It
	// needs the GPU build of ONNX Runtime and NVIDIA's CUDA and cuDNN
	// libraries. Where the card cannot be used the session runs on the
	// processor instead, and Session.Note says why.
	CUDA bool
}

// Where a Session runs.
const (
	OnProcessor = "processor"
	OnCard      = "graphics card"
)

// ErrRun marks the error of a run that ONNX Runtime itself failed, as opposed
// to a call it was never given (a closed session, a wrong shape) or one whose
// context ended. On the card it is how a fault of the card shows.
var ErrRun = errors.New("onnxruntime: the run failed")

type runError struct{ error }

func (e runError) Is(target error) bool { return target == ErrRun }
func (e runError) Unwrap() error        { return e.error }

// Session is one loaded model. Run may be called from any goroutine, one
// call at a time per Session.
type Session struct {
	mu       sync.Mutex
	h        *C.OrtSession
	inNames  []*C.char // C strings owned by ONNX Runtime's allocator
	outNames []*C.char
	Inputs   []string
	Outputs  []string

	// Provider is where the model runs: OnProcessor or OnCard.
	Provider string
	// Note says in plain words why a session that was asked to run on the
	// card runs on the processor; "" otherwise.
	Note string
}

// NewSession loads the model at path. Execution is always sequential with one
// inter-op thread: the models here are plain chains, and a second pool would
// only add idle threads.
func NewSession(path string, o Options) (*Session, error) {
	if err := load(); err != nil {
		return nil, err
	}
	threads := max(o.Threads, 1)
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	var h *C.OrtSession
	create := func(cuda bool) error {
		return statusErr("CreateSession", C.lc_create_session(cpath, C.int(threads), cbool(o.NoSpin), cbool(o.NoArena), cbool(cuda), &h))
	}
	provider, note := OnProcessor, ""
	if o.CUDA {
		if C.lc_has_cuda() == 0 {
			note = cardNote("this ONNX Runtime library is the processor-only one")
		} else if err := create(true); err != nil {
			note = cardNote(err.Error())
		} else {
			provider = OnCard
		}
	}
	if provider == OnProcessor {
		if err := create(false); err != nil {
			return nil, fmt.Errorf("onnxruntime: loading %s: %w", path, err)
		}
	}
	var err error
	s := &Session{h: h, Provider: provider, Note: note}
	if s.inNames, s.Inputs, err = s.names(true); err != nil {
		s.Close()
		return nil, err
	}
	if s.outNames, s.Outputs, err = s.names(false); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// cardNote is the one line that says why the card is not used. Of ONNX
// Runtime's long errors only the fault itself is kept, not the source file and
// function it was found in, nor the computer's name.
func cardNote(why string) string {
	if i := strings.LastIndex(why, "FAIL : "); i >= 0 {
		why = why[i+len("FAIL : "):]
	}
	why, _, _ = strings.Cut(why, " ; GPU=")
	return "the graphics card cannot be used, so the processor is: " + strings.Join(strings.Fields(why), " ")
}

// OpenWarm is NewSession followed, for a session on the card, by one run on a
// tensor of zeros of the given shape for the output called name ("" for the
// first). Some faults of a card or its libraries show only when a model first
// runs; such a session is loaded again on the processor, so that it does not
// fail at every picture later.
func OpenWarm(path string, o Options, shape []int64, name string) (*Session, error) {
	s, err := NewSession(path, o)
	if err != nil || s.Provider != OnCard {
		return s, err
	}
	n := int64(1)
	for _, d := range shape {
		n *= d
	}
	_, _, err = s.run(context.Background(), make([]float32, max(n, 0)), shape, name, nil)
	if err == nil {
		return s, nil
	}
	s.Close()
	o.CUDA = false
	if s, err2 := NewSession(path, o); err2 != nil {
		return nil, err2
	} else {
		s.Note = cardNote(err.Error())
		return s, nil
	}
}

func cbool(b bool) C.int {
	if b {
		return 1
	}
	return 0
}

// names reads the input or output names of the model. The C strings stay
// allocated until Close.
func (s *Session) names(inputs bool) ([]*C.char, []string, error) {
	var n C.size_t
	if err := statusErr("count names", C.lc_count(s.h, cbool(inputs), &n)); err != nil {
		return nil, nil, err
	}
	var ptrs []*C.char
	var strs []string
	for i := C.size_t(0); i < n; i++ {
		var p *C.char
		if err := statusErr("get name", C.lc_name(s.h, cbool(inputs), i, &p)); err != nil {
			return ptrs, strs, err
		}
		ptrs = append(ptrs, p)
		strs = append(strs, C.GoString(p))
	}
	return ptrs, strs, nil
}

// Close frees the model. It is safe to call twice.
func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range append(s.inNames, s.outNames...) {
		C.lc_free_name(p)
	}
	s.inNames, s.outNames = nil, nil
	if s.h != nil {
		C.lc_close(s.h)
		s.h = nil
	}
}

// CheckNames reports an error unless the model's first input and first
// output are named in and out. A model file swapped for a different export
// would otherwise run with the wrong tensors and give nonsense, not an error.
func (s *Session) CheckNames(in, out string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.Inputs) == 0 || len(s.Outputs) == 0 {
		return fmt.Errorf("onnxruntime: model has %d inputs and %d outputs, want %q and %q", len(s.Inputs), len(s.Outputs), in, out)
	}
	if s.Inputs[0] != in || s.Outputs[0] != out {
		return fmt.Errorf("onnxruntime: model has input %q and output %q, want %q and %q", s.Inputs[0], s.Outputs[0], in, out)
	}
	return nil
}

// Run feeds one float32 tensor to a model with one input and returns its
// first output as float32 values with their shape. out is reused when it is
// large enough.
//
// ctx cancels the run: a watcher goroutine calls RunOptionsSetTerminate on
// options made for this call alone, so a terminate can never leak into the
// next call. ONNX Runtime checks the flag between operators, so one long
// operator can delay it a little. A call that fails because ctx ended returns
// ctx.Err(), not ONNX Runtime's text; a Run that finished before the
// terminate arrived still returns its result.
func (s *Session) Run(ctx context.Context, input []float32, shape []int64, out []float32) ([]float32, []int64, error) {
	return s.run(ctx, input, shape, "", out)
}

// RunNamed is Run for a model with more than one output: it computes and
// returns only the output called name.
func (s *Session) RunNamed(ctx context.Context, input []float32, shape []int64, name string, out []float32) ([]float32, []int64, error) {
	if name == "" {
		return nil, nil, errors.New("onnxruntime: the output name is empty")
	}
	return s.run(ctx, input, shape, name, out)
}

// OutputShape returns the shape the model declares for the output called
// name. A dimension the model leaves open (the batch, say) is negative.
func (s *Session) OutputShape(name string) ([]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.h == nil {
		return nil, errors.New("onnxruntime: session is closed")
	}
	i := slices.Index(s.Outputs, name)
	if i < 0 {
		return nil, fmt.Errorf("onnxruntime: the model has no output %q", name)
	}
	var rank C.size_t
	var dims [8]C.int64_t
	if err := statusErr("read output shape", C.lc_output_shape(s.h, C.size_t(i), &rank, &dims[0])); err != nil {
		return nil, err
	}
	if rank == 0 || rank > 8 {
		return nil, fmt.Errorf("onnxruntime: output %q has %d dimensions", name, uint64(rank))
	}
	shape := make([]int64, rank)
	for j := range shape {
		shape[j] = int64(dims[j])
	}
	return shape, nil
}

// run is Run and RunNamed; an empty name means the model's first output.
func (s *Session) run(ctx context.Context, input []float32, shape []int64, name string, out []float32) ([]float32, []int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.h == nil {
		return nil, nil, errors.New("onnxruntime: session is closed")
	}
	if len(s.inNames) != 1 || len(s.outNames) < 1 {
		return nil, nil, fmt.Errorf("onnxruntime: Run wants a model with 1 input, this one has %d", len(s.inNames))
	}
	which := 0
	if name != "" {
		if which = slices.Index(s.Outputs, name); which < 0 {
			return nil, nil, fmt.Errorf("onnxruntime: the model has no output %q", name)
		}
	}
	if len(shape) == 0 {
		return nil, nil, errors.New("onnxruntime: the input shape is empty")
	}
	want := int64(1)
	for _, d := range shape {
		want *= d
	}
	if want != int64(len(input)) || len(input) == 0 {
		return nil, nil, fmt.Errorf("onnxruntime: %d values do not fill shape %v", len(input), shape)
	}

	var ro *C.OrtRunOptions
	if err := statusErr("CreateRunOptions", C.lc_new_run_options(&ro)); err != nil {
		return nil, nil, err
	}
	stop := make(chan struct{})
	watcherDone := make(chan struct{})
	go func() {
		defer close(watcherDone)
		select {
		case <-ctx.Done():
			// A refusal only means the run finishes normally.
			_ = statusErr("RunOptionsSetTerminate", C.lc_terminate(ro))
		case <-stop:
		}
	}()

	var val *C.OrtValue
	err := statusErr("Run", C.lc_run(s.h, ro, s.inNames[0], s.outNames[which],
		(*C.int64_t)(unsafe.Pointer(&shape[0])), C.size_t(len(shape)),
		(*C.float)(unsafe.Pointer(&input[0])), C.size_t(len(input)), &val))

	// The options are released only after the Run call returned and the
	// watcher exited, so the watcher never touches a freed object.
	close(stop)
	<-watcherDone
	C.lc_free_run_options(ro)

	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, nil, cerr
		}
		return nil, nil, runError{err}
	}
	defer C.lc_free_value(val)
	return readTensor(val, out, s.Outputs[which])
}

// readTensor copies a float tensor's values and shape out of an OrtValue.
// buf is reused when it is large enough.
func readTensor(v *C.OrtValue, buf []float32, name string) ([]float32, []int64, error) {
	var elem C.int
	var rank, count C.size_t
	var dims [8]C.int64_t
	var data *C.float
	if err := statusErr("read output", C.lc_read(v, &elem, &rank, &dims[0], &count, &data)); err != nil {
		return nil, nil, err
	}
	// The values are read as float32, so any other element type is refused
	// before a byte is copied.
	if int(elem) != elemFloat {
		return nil, nil, fmt.Errorf("onnxruntime: output %q has element type %d, only float32 (%d) can be read", name, int(elem), elemFloat)
	}
	if rank == 0 || rank > 8 {
		return nil, nil, fmt.Errorf("onnxruntime: output has %d dimensions", uint64(rank))
	}
	if count == 0 || count > 1<<28 {
		return nil, nil, fmt.Errorf("onnxruntime: output has %d values", uint64(count))
	}
	shape := make([]int64, rank)
	for i := range shape {
		shape[i] = int64(dims[i])
	}
	if cap(buf) < int(count) {
		buf = make([]float32, count)
	}
	buf = buf[:count]
	copy(buf, unsafe.Slice((*float32)(unsafe.Pointer(data)), int(count)))
	return buf, shape, nil
}
