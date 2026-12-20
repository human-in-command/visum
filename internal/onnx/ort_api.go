// Minimal CGO-free ONNX Runtime C API binding (`OrtApi` v1, slots 0..100, ABI-frozen across all
// ONNX Runtime releases) built on `github.com/ebitengine/purego`. Loads `libonnxruntime` on demand,
// runs CPU inference with bounded intra/inter-op threads and quiet logging, copies output float32
// hidden states into Go slices, and releases every native handle cleanly on Close.
package onnx

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"unsafe"

	"github.com/ebitengine/purego"
)

// ABI-frozen OrtApi v1 vtable slot indices (verified against microsoft/onnxruntime onnxruntime_c_api.h
// and static_assert(offsetof(OrtApi, ReleaseCustomOpDomain) / sizeof(void*) == 101)).
const (
	ortAPIVersion1 = 1
	maxOrtThreads  = 1024

	slotGetErrorMessage                = 2
	slotCreateEnv                      = 3
	slotCreateSession                  = 7
	slotRun                            = 9
	slotCreateSessionOptions           = 10
	slotSetSessionLogSeverityLevel     = 22
	slotSetIntraOpNumThreads           = 24
	slotSetInterOpNumThreads           = 25
	slotSessionGetInputCount           = 30
	slotSessionGetOutputCount          = 31
	slotSessionGetOutputTypeInfo       = 34
	slotSessionGetInputName            = 36
	slotSessionGetOutputName           = 37
	slotCreateTensorWithDataAsOrtValue = 49
	slotGetTensorMutableData           = 51
	slotCastTypeInfoToTensorInfo       = 55
	slotGetDimensionsCount             = 61
	slotGetDimensions                  = 62
	slotGetTensorTypeAndShape          = 65
	slotCreateCPUMemoryInfo            = 69
	slotAllocatorFree                  = 76
	slotGetAllocatorWithDefaultOptions = 78
	slotReleaseEnv                     = 92
	slotReleaseStatus                  = 93
	slotReleaseMemoryInfo              = 94
	slotReleaseSession                 = 95
	slotReleaseValue                   = 96
	slotReleaseTypeInfo                = 98
	slotReleaseTensorTypeAndShapeInfo  = 99
	slotReleaseSessionOptions          = 100
	ortVtableSize                      = 102
)

// ONNX Runtime C API enum constants.
const (
	ortLoggingLevelError = 3
	ortArenaAllocator    = 1
	ortMemTypeDefault    = 0
	onnxTensorTypeInt64  = 7
)

// ortFuncs holds registered purego wrappers for the subset of OrtApi v1 functions we call.
type ortFuncs struct {
	getErrorMessage                func(status uintptr) string
	createEnv                      func(logLevel int32, logID string, out *uintptr) uintptr
	createSession                  func(env uintptr, modelPath unsafe.Pointer, opts uintptr, out *uintptr) uintptr
	run                            func(session, runOpts uintptr, inNames, inVals unsafe.Pointer, inCount uintptr, outNames unsafe.Pointer, outCount uintptr, outVals unsafe.Pointer) uintptr
	createSessionOptions           func(out *uintptr) uintptr
	setSessionLogSeverityLevel     func(opts uintptr, level int32) uintptr
	setIntraOpNumThreads           func(opts uintptr, threads int32) uintptr
	setInterOpNumThreads           func(opts uintptr, threads int32) uintptr
	sessionGetInputCount           func(session uintptr, out *uintptr) uintptr
	sessionGetOutputCount          func(session uintptr, out *uintptr) uintptr
	sessionGetOutputTypeInfo       func(session, index uintptr, out *uintptr) uintptr
	sessionGetInputName            func(session, index, alloc uintptr, out *unsafe.Pointer) uintptr
	sessionGetOutputName           func(session, index, alloc uintptr, out *unsafe.Pointer) uintptr
	createTensorWithDataAsOrtValue func(memInfo uintptr, data unsafe.Pointer, dataLen uintptr, shape unsafe.Pointer, shapeLen uintptr, elemType int32, out *uintptr) uintptr
	getTensorMutableData           func(val uintptr, out *unsafe.Pointer) uintptr
	castTypeInfoToTensorInfo       func(typeInfo uintptr, out *uintptr) uintptr
	getDimensionsCount             func(info uintptr, out *uintptr) uintptr
	getDimensions                  func(info uintptr, dims unsafe.Pointer, count uintptr) uintptr
	getTensorTypeAndShape          func(val uintptr, out *uintptr) uintptr
	createCPUMemoryInfo            func(allocType, memType int32, out *uintptr) uintptr
	allocatorFree                  func(alloc uintptr, ptr unsafe.Pointer) uintptr
	getAllocatorWithDefaultOptions func(out *uintptr) uintptr
	releaseEnv                     func(env uintptr)
	releaseStatus                  func(status uintptr)
	releaseMemoryInfo              func(info uintptr)
	releaseSession                 func(session uintptr)
	releaseValue                   func(val uintptr)
	releaseTypeInfo                func(info uintptr)
	releaseTensorTypeAndShapeInfo  func(info uintptr)
	releaseSessionOptions          func(opts uintptr)
}

func bindOrtFuncs(vtable *[ortVtableSize]uintptr) ortFuncs {
	var f ortFuncs
	purego.RegisterFunc(&f.getErrorMessage, vtable[slotGetErrorMessage])
	purego.RegisterFunc(&f.createEnv, vtable[slotCreateEnv])
	purego.RegisterFunc(&f.createSession, vtable[slotCreateSession])
	purego.RegisterFunc(&f.run, vtable[slotRun])
	purego.RegisterFunc(&f.createSessionOptions, vtable[slotCreateSessionOptions])
	purego.RegisterFunc(&f.setSessionLogSeverityLevel, vtable[slotSetSessionLogSeverityLevel])
	purego.RegisterFunc(&f.setIntraOpNumThreads, vtable[slotSetIntraOpNumThreads])
	purego.RegisterFunc(&f.setInterOpNumThreads, vtable[slotSetInterOpNumThreads])
	purego.RegisterFunc(&f.sessionGetInputCount, vtable[slotSessionGetInputCount])
	purego.RegisterFunc(&f.sessionGetOutputCount, vtable[slotSessionGetOutputCount])
	purego.RegisterFunc(&f.sessionGetOutputTypeInfo, vtable[slotSessionGetOutputTypeInfo])
	purego.RegisterFunc(&f.sessionGetInputName, vtable[slotSessionGetInputName])
	purego.RegisterFunc(&f.sessionGetOutputName, vtable[slotSessionGetOutputName])
	purego.RegisterFunc(&f.createTensorWithDataAsOrtValue, vtable[slotCreateTensorWithDataAsOrtValue])
	purego.RegisterFunc(&f.getTensorMutableData, vtable[slotGetTensorMutableData])
	purego.RegisterFunc(&f.castTypeInfoToTensorInfo, vtable[slotCastTypeInfoToTensorInfo])
	purego.RegisterFunc(&f.getDimensionsCount, vtable[slotGetDimensionsCount])
	purego.RegisterFunc(&f.getDimensions, vtable[slotGetDimensions])
	purego.RegisterFunc(&f.getTensorTypeAndShape, vtable[slotGetTensorTypeAndShape])
	purego.RegisterFunc(&f.createCPUMemoryInfo, vtable[slotCreateCPUMemoryInfo])
	purego.RegisterFunc(&f.allocatorFree, vtable[slotAllocatorFree])
	purego.RegisterFunc(&f.getAllocatorWithDefaultOptions, vtable[slotGetAllocatorWithDefaultOptions])
	purego.RegisterFunc(&f.releaseEnv, vtable[slotReleaseEnv])
	purego.RegisterFunc(&f.releaseStatus, vtable[slotReleaseStatus])
	purego.RegisterFunc(&f.releaseMemoryInfo, vtable[slotReleaseMemoryInfo])
	purego.RegisterFunc(&f.releaseSession, vtable[slotReleaseSession])
	purego.RegisterFunc(&f.releaseValue, vtable[slotReleaseValue])
	purego.RegisterFunc(&f.releaseTypeInfo, vtable[slotReleaseTypeInfo])
	purego.RegisterFunc(&f.releaseTensorTypeAndShapeInfo, vtable[slotReleaseTensorTypeAndShapeInfo])
	purego.RegisterFunc(&f.releaseSessionOptions, vtable[slotReleaseSessionOptions])
	return f
}

func (f *ortFuncs) checkStatus(status uintptr, op string) error {
	if status == 0 {
		return nil
	}
	msg := f.getErrorMessage(status)
	f.releaseStatus(status)
	return fmt.Errorf("onnxruntime %s: %s", op, msg)
}

// Session is an open ONNX Runtime inference session backed by a dynamically loaded libonnxruntime.
type Session struct {
	lib           uintptr
	fn            ortFuncs
	version       string
	env           uintptr
	opts          uintptr
	session       uintptr
	memInfo       uintptr
	hasTokenTypes bool
	outputName    string
	dim           int
	closed        bool
}

// ProbeRuntimeVersion loads libPath, reads ONNX Runtime's version string, and closes the library.
func ProbeRuntimeVersion(libPath string) (string, error) {
	lib, err := openLibrary(libPath)
	if err != nil {
		return "", err
	}
	defer closeLibrary(lib)
	_, ver, err := resolveOrtAPI(lib)
	if err != nil {
		return "", err
	}
	return ver, nil
}

func resolveOrtAPI(lib uintptr) (*[ortVtableSize]uintptr, string, error) {
	sym, err := lookupSymbol(lib, "OrtGetApiBase")
	if err != nil {
		return nil, "", err
	}
	var getBase func() *[2]uintptr
	purego.RegisterFunc(&getBase, sym)
	base := getBase()
	if base == nil || base[0] == 0 {
		return nil, "", errors.New("onnxruntime: OrtGetApiBase returned null")
	}
	var getAPI func(version uint32) *[ortVtableSize]uintptr
	purego.RegisterFunc(&getAPI, base[0])
	api := getAPI(ortAPIVersion1)
	if api == nil {
		return nil, "", errors.New("onnxruntime: GetApi(1) returned null")
	}
	version := ""
	if base[1] != 0 {
		var getVersion func() string
		purego.RegisterFunc(&getVersion, base[1])
		version = getVersion()
	}
	return api, version, nil
}

func clampOrtThreads(threads int) int32 {
	if threads < 1 {
		return 1
	}
	if threads > maxOrtThreads {
		return maxOrtThreads
	}
	return int32(threads)
}

// NewSession dynamically loads libPath, creates a CPU inference session for modelPath with bounded
// threads (intraOp = threads, interOp = 1), and inspects its input/output metadata.
func NewSession(libPath, modelPath string, threads int) (*Session, error) {
	bounded := clampOrtThreads(threads)
	_ = os.Setenv("OMP_NUM_THREADS", strconv.Itoa(int(bounded)))
	lib, err := openLibrary(libPath)
	if err != nil {
		return nil, err
	}
	vtable, version, err := resolveOrtAPI(lib)
	if err != nil {
		closeLibrary(lib)
		return nil, err
	}
	s := &Session{lib: lib, fn: bindOrtFuncs(vtable), version: version}
	if err := s.initHandles(modelPath, bounded); err != nil {
		_ = s.Close()
		return nil, err
	}
	if err := s.inspectModel(); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Session) initHandles(modelPath string, threads int32) error {
	if err := s.fn.checkStatus(s.fn.createEnv(ortLoggingLevelError, "visum", &s.env), "CreateEnv"); err != nil {
		return err
	}
	if err := s.fn.checkStatus(s.fn.createSessionOptions(&s.opts), "CreateSessionOptions"); err != nil {
		return err
	}
	if err := s.fn.checkStatus(s.fn.setIntraOpNumThreads(s.opts, threads), "SetIntraOpNumThreads"); err != nil {
		return err
	}
	if err := s.fn.checkStatus(s.fn.setInterOpNumThreads(s.opts, 1), "SetInterOpNumThreads"); err != nil {
		return err
	}
	if err := s.fn.checkStatus(s.fn.setSessionLogSeverityLevel(s.opts, ortLoggingLevelError), "SetSessionLogSeverityLevel"); err != nil {
		return err
	}
	pathPtr, keepAlive := ortPathPtr(modelPath)
	status := s.fn.createSession(s.env, pathPtr, s.opts, &s.session)
	keepAlive()
	if err := s.fn.checkStatus(status, "CreateSession"); err != nil {
		return err
	}
	return s.fn.checkStatus(s.fn.createCPUMemoryInfo(ortArenaAllocator, ortMemTypeDefault, &s.memInfo), "CreateCpuMemoryInfo")
}

func (s *Session) inspectModel() error {
	var alloc uintptr
	if err := s.fn.checkStatus(s.fn.getAllocatorWithDefaultOptions(&alloc), "GetAllocatorWithDefaultOptions"); err != nil {
		return err
	}
	var inCount uintptr
	if err := s.fn.checkStatus(s.fn.sessionGetInputCount(s.session, &inCount), "SessionGetInputCount"); err != nil {
		return err
	}
	for i := uintptr(0); i < inCount; i++ {
		var namePtr unsafe.Pointer
		if err := s.fn.checkStatus(s.fn.sessionGetInputName(s.session, i, alloc, &namePtr), "SessionGetInputName"); err != nil {
			return err
		}
		name := cStringFromPtr(namePtr)
		_ = s.fn.allocatorFree(alloc, namePtr)
		if name == "token_type_ids" {
			s.hasTokenTypes = true
		}
	}
	var outCount uintptr
	if err := s.fn.checkStatus(s.fn.sessionGetOutputCount(s.session, &outCount), "SessionGetOutputCount"); err != nil {
		return err
	}
	if outCount == 0 {
		return errors.New("onnxruntime: model exposes no outputs")
	}
	var outNamePtr unsafe.Pointer
	if err := s.fn.checkStatus(s.fn.sessionGetOutputName(s.session, 0, alloc, &outNamePtr), "SessionGetOutputName"); err != nil {
		return err
	}
	s.outputName = cStringFromPtr(outNamePtr)
	_ = s.fn.allocatorFree(alloc, outNamePtr)
	s.dim = s.readOutputDim()
	return nil
}

func (s *Session) readOutputDim() int {
	var typeInfo uintptr
	if err := s.fn.checkStatus(s.fn.sessionGetOutputTypeInfo(s.session, 0, &typeInfo), "SessionGetOutputTypeInfo"); err != nil {
		return 0
	}
	defer s.fn.releaseTypeInfo(typeInfo)
	var tensorInfo uintptr
	if err := s.fn.checkStatus(s.fn.castTypeInfoToTensorInfo(typeInfo, &tensorInfo), "CastTypeInfoToTensorInfo"); err != nil || tensorInfo == 0 {
		return 0
	}
	var rank uintptr
	if err := s.fn.checkStatus(s.fn.getDimensionsCount(tensorInfo, &rank), "GetDimensionsCount"); err != nil || rank == 0 || rank > 8 {
		return 0
	}
	dims := make([]int64, rank)
	if err := s.fn.checkStatus(s.fn.getDimensions(tensorInfo, unsafe.Pointer(&dims[0]), rank), "GetDimensions"); err != nil {
		return 0
	}
	if last := dims[len(dims)-1]; last > 0 {
		return int(last)
	}
	return 0
}

// Dimension reports the hidden dimension announced by the model's first output (e.g. 384), or 0.
func (s *Session) Dimension() int { return s.dim }

// RuntimeVersion reports the loaded ONNX Runtime version string.
func (s *Session) RuntimeVersion() string { return s.version }

// Run executes the session on padded [batchSize, seqLen] int64 inputs and returns the flattened
// float32 output tensor [batchSize * seqLen * hiddenDim] along with hiddenDim.
func (s *Session) Run(inputIDs, attentionMask, tokenTypeIDs []int64, batchSize, seqLen int) ([]float32, int, error) {
	if s.closed {
		return nil, 0, errors.New("onnxruntime: session is closed")
	}
	shape := []int64{int64(batchSize), int64(seqLen)}
	inTensors, inNames, keepAlives, err := s.prepareInputs(inputIDs, attentionMask, tokenTypeIDs, shape)
	if err != nil {
		return nil, 0, err
	}
	defer func() {
		for _, t := range inTensors {
			if t != 0 {
				s.fn.releaseValue(t)
			}
		}
		for _, ka := range keepAlives {
			ka()
		}
	}()
	outNameBuf := append([]byte(s.outputName), 0)
	outNamePtrs := []unsafe.Pointer{unsafe.Pointer(&outNameBuf[0])}
	var outValue uintptr
	status := s.fn.run(
		s.session, 0,
		unsafe.Pointer(&inNames[0]), unsafe.Pointer(&inTensors[0]), uintptr(len(inTensors)),
		unsafe.Pointer(&outNamePtrs[0]), 1, unsafe.Pointer(&outValue),
	)
	runtime.KeepAlive(outNameBuf)
	runtime.KeepAlive(outNamePtrs)
	if err := s.fn.checkStatus(status, "Run"); err != nil {
		return nil, 0, err
	}
	defer s.fn.releaseValue(outValue)
	return s.extractFloatOutput(outValue, batchSize, seqLen)
}

func (s *Session) prepareInputs(inputIDs, attentionMask, tokenTypeIDs, shape []int64) ([]uintptr, []unsafe.Pointer, []func(), error) {
	type namedInput struct {
		name string
		data []int64
	}
	inputs := []namedInput{
		{name: "input_ids", data: inputIDs},
		{name: "attention_mask", data: attentionMask},
	}
	if s.hasTokenTypes {
		inputs = append(inputs, namedInput{name: "token_type_ids", data: tokenTypeIDs})
	}
	tensors := make([]uintptr, 0, len(inputs))
	namePtrs := make([]unsafe.Pointer, 0, len(inputs))
	keepAlives := []func(){func() { runtime.KeepAlive(shape) }}
	releaseAll := func() {
		for _, t := range tensors {
			s.fn.releaseValue(t)
		}
	}
	for _, in := range inputs {
		if len(in.data) == 0 {
			releaseAll()
			return nil, nil, nil, fmt.Errorf("onnxruntime: empty tensor %s", in.name)
		}
		var val uintptr
		byteLen := uintptr(len(in.data)) * unsafe.Sizeof(int64(0))
		status := s.fn.createTensorWithDataAsOrtValue(
			s.memInfo, unsafe.Pointer(&in.data[0]), byteLen,
			unsafe.Pointer(&shape[0]), uintptr(len(shape)), onnxTensorTypeInt64, &val,
		)
		if err := s.fn.checkStatus(status, "CreateTensorWithDataAsOrtValue"); err != nil {
			releaseAll()
			return nil, nil, nil, err
		}
		tensors = append(tensors, val)
		nameBuf := append([]byte(in.name), 0)
		namePtrs = append(namePtrs, unsafe.Pointer(&nameBuf[0]))
		dataCopy := in.data
		keepAlives = append(keepAlives, func() {
			runtime.KeepAlive(dataCopy)
			runtime.KeepAlive(nameBuf)
		})
	}
	return tensors, namePtrs, keepAlives, nil
}

func (s *Session) extractFloatOutput(outValue uintptr, batchSize, seqLen int) ([]float32, int, error) {
	var shapeInfo uintptr
	if err := s.fn.checkStatus(s.fn.getTensorTypeAndShape(outValue, &shapeInfo), "GetTensorTypeAndShape"); err != nil {
		return nil, 0, err
	}
	defer s.fn.releaseTensorTypeAndShapeInfo(shapeInfo)
	var rank uintptr
	if err := s.fn.checkStatus(s.fn.getDimensionsCount(shapeInfo, &rank), "GetDimensionsCount"); err != nil {
		return nil, 0, err
	}
	if rank != 3 {
		return nil, 0, fmt.Errorf("onnxruntime: expected 3D output tensor, got rank %d", rank)
	}
	dims := make([]int64, rank)
	if err := s.fn.checkStatus(s.fn.getDimensions(shapeInfo, unsafe.Pointer(&dims[0]), rank), "GetDimensions"); err != nil {
		return nil, 0, err
	}
	if int(dims[0]) != batchSize || int(dims[1]) != seqLen || dims[2] <= 0 {
		return nil, 0, fmt.Errorf("onnxruntime: unexpected output shape %v for (%d, %d)", dims, batchSize, seqLen)
	}
	hiddenDim := int(dims[2])
	total := batchSize * seqLen * hiddenDim
	var dataPtr unsafe.Pointer
	if err := s.fn.checkStatus(s.fn.getTensorMutableData(outValue, &dataPtr), "GetTensorMutableData"); err != nil {
		return nil, 0, err
	}
	if dataPtr == nil {
		return nil, 0, errors.New("onnxruntime: null output tensor buffer")
	}
	src := unsafe.Slice((*float32)(dataPtr), total)
	out := make([]float32, total)
	copy(out, src)
	return out, hiddenDim, nil
}

// Close releases all ONNX Runtime handles and unloads the dynamic library.
func (s *Session) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	if s.session != 0 {
		s.fn.releaseSession(s.session)
		s.session = 0
	}
	if s.memInfo != 0 {
		s.fn.releaseMemoryInfo(s.memInfo)
		s.memInfo = 0
	}
	if s.opts != 0 {
		s.fn.releaseSessionOptions(s.opts)
		s.opts = 0
	}
	if s.env != 0 {
		s.fn.releaseEnv(s.env)
		s.env = 0
	}
	if s.lib != 0 {
		closeLibrary(s.lib)
		s.lib = 0
	}
	return nil
}

// cStringFromPtr copies a NUL-terminated C string from ptr up to 4096 bytes.
func cStringFromPtr(ptr unsafe.Pointer) string {
	if ptr == nil {
		return ""
	}
	buf := unsafe.Slice((*byte)(ptr), 4096)
	for i, b := range buf {
		if b == 0 {
			return string(buf[:i])
		}
	}
	return string(buf)
}
