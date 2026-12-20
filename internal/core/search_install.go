// Pure installer catalog and dry-run planner for native Go ONNX local semantic search (issue #486):
// pinned SHA-256 checksums for the supported quantized ONNX models, pinned official Microsoft ONNX
// Runtime shared-library releases per OS/architecture, dry-run step planning, and smoke-test
// evaluation. Pure: no network, no filesystem, no model execution.
package core

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

// ONNXRuntimeVersion is the pinned Microsoft ONNX Runtime release downloaded by `search install`.
const ONNXRuntimeVersion = "1.32.0"

// The two model files required inside each model directory.
const (
	SearchModelFile     = "model_quantized.onnx"
	SearchTokenizerFile = "tokenizer.json"
)

var (
	// ErrUnknownSearchModel refuses a model name absent from the verified checksum catalog.
	ErrUnknownSearchModel = errors.New("unknown search model")
	// ErrUnsupportedRuntimePlatform refuses an OS/architecture without a pinned ONNX Runtime build.
	ErrUnsupportedRuntimePlatform = errors.New("unsupported ONNX Runtime platform")
)

// SearchModelArtifact describes one downloadable file of a semantic search model.
type SearchModelArtifact struct {
	LocalName  string
	RemotePath string
	URL        string
	SHA256     string
}

// ONNXRuntimeRelease describes the pinned official ONNX Runtime archive for one OS/architecture.
type ONNXRuntimeRelease struct {
	Version     string
	GOOS        string
	GOARCH      string
	ArchiveName string
	URL         string
	SHA256      string
	LibraryName string
}

// SearchInstallPlanInput holds the pure facts used to plan `visum search install`.
type SearchInstallPlanInput struct {
	Model          string
	GOOS           string
	GOARCH         string
	RuntimeDir     string
	ModelDir       string
	RuntimePresent bool
	ModelPresent   bool
	Force          bool
}

// SearchInstallPlan is the dry-run or execution plan of `visum search install`.
type SearchInstallPlan struct {
	Model            string
	Repository       string
	Runtime          ONNXRuntimeRelease
	ModelArtifacts   []SearchModelArtifact
	NeedRuntime      bool
	NeedModel        bool
	AlreadyInstalled bool
	Steps            []string
}

// SearchSmokeTestResult is the outcome of the three-sentence FR/EN smoke test.
type SearchSmokeTestResult struct {
	FrEn        float64
	FrUnrelated float64
	OK          bool
	Dim         int
}

// SearchSmokeTestSentences are the three reference sentences (two FR/EN equivalents + one unrelated).
var SearchSmokeTestSentences = []string{
	"La migration du cluster Kubernetes est prévue en novembre.", //nolint:misspell // multilingual FR/EN smoke-test fixture shared with Python
	"The Kubernetes cluster migration is planned for November.",
	"Ma sœur prépare le repas de famille de dimanche.", //nolint:misspell // multilingual FR/EN smoke-test fixture shared with Python
}

// Pinned SHA-256 digests for the quantized ONNX models on HuggingFace (verified against reference).
var modelChecksums = map[string]map[string]string{
	"multilingual-e5-small": {
		SearchModelFile:     "f80102d3f2a1229f387d3c81909990d8945513e347b0eab049f7de3c6f98c193",
		SearchTokenizerFile: "0b44a9d7b51c3c62626640cda0e2c2f70fdacdc25bbbd68038369d14ebdf4c39",
	},
	"paraphrase-multilingual-MiniLM-L12-v2": {
		SearchModelFile:     "66fc00f5f29afcaff34092e1bdd20008ca3918265a82fb9695a551e510cc4ebc",
		SearchTokenizerFile: "b60b6b43406a48bf3638526314f3d232d97058bc93472ff2de930d43686fa441",
	},
}

// Pinned SHA-256 digests from official microsoft/onnxruntime v1.32.0 GitHub release assets.
var onnxRuntimeCatalog = map[string]ONNXRuntimeRelease{
	"linux/amd64": {
		Version:     ONNXRuntimeVersion,
		GOOS:        "linux",
		GOARCH:      "amd64",
		ArchiveName: "onnxruntime-linux-x64-" + ONNXRuntimeVersion + ".tgz",
		URL:         "https://github.com/microsoft/onnxruntime/releases/download/v" + ONNXRuntimeVersion + "/onnxruntime-linux-x64-" + ONNXRuntimeVersion + ".tgz",
		SHA256:      "bb169b7e374731730d2ae406fb39de7be4b315f413a9132efe896261c31bb503",
		LibraryName: "libonnxruntime.so",
	},
	"linux/arm64": {
		Version:     ONNXRuntimeVersion,
		GOOS:        "linux",
		GOARCH:      "arm64",
		ArchiveName: "onnxruntime-linux-aarch64-" + ONNXRuntimeVersion + ".tgz",
		URL:         "https://github.com/microsoft/onnxruntime/releases/download/v" + ONNXRuntimeVersion + "/onnxruntime-linux-aarch64-" + ONNXRuntimeVersion + ".tgz",
		SHA256:      "81a46251dd90da4122f4b9ceb4433f836fbc79ee1eddffca7c09033af81a1939",
		LibraryName: "libonnxruntime.so",
	},
	"darwin/arm64": {
		Version:     ONNXRuntimeVersion,
		GOOS:        "darwin",
		GOARCH:      "arm64",
		ArchiveName: "onnxruntime-osx-arm64-" + ONNXRuntimeVersion + ".tgz",
		URL:         "https://github.com/microsoft/onnxruntime/releases/download/v" + ONNXRuntimeVersion + "/onnxruntime-osx-arm64-" + ONNXRuntimeVersion + ".tgz",
		SHA256:      "8ddca23f532b9d4fbb279ba9b08dab6c0ac94fdc9aec2eb44a1db7049216c043",
		LibraryName: "libonnxruntime.dylib",
	},
	"windows/amd64": {
		Version:     ONNXRuntimeVersion,
		GOOS:        "windows",
		GOARCH:      "amd64",
		ArchiveName: "onnxruntime-win-x64-" + ONNXRuntimeVersion + ".zip",
		URL:         "https://github.com/microsoft/onnxruntime/releases/download/v" + ONNXRuntimeVersion + "/onnxruntime-win-x64-" + ONNXRuntimeVersion + ".zip",
		SHA256:      "aaa1d04fcf86bd31e84b90bc0cbde80e632bd0720dcc5d8ba05c4fe45c09d127",
		LibraryName: "onnxruntime.dll",
	},
	"windows/arm64": {
		Version:     ONNXRuntimeVersion,
		GOOS:        "windows",
		GOARCH:      "arm64",
		ArchiveName: "onnxruntime-win-arm64-" + ONNXRuntimeVersion + ".zip",
		URL:         "https://github.com/microsoft/onnxruntime/releases/download/v" + ONNXRuntimeVersion + "/onnxruntime-win-arm64-" + ONNXRuntimeVersion + ".zip",
		SHA256:      "5eacf4eb3bee0cc99e280ddef563c90c561de61b1e08809fe648922326e3ce50",
		LibraryName: "onnxruntime.dll",
	},
}

// KnownInstallableSearchModels returns the sorted model names supported by `search install`.
func KnownInstallableSearchModels() []string {
	names := make([]string, 0, len(modelChecksums))
	for name := range modelChecksums {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// RuntimeLibraryName returns the platform shared-library filename for ONNX Runtime.
func RuntimeLibraryName(goos string) string {
	switch goos {
	case "darwin":
		return "libonnxruntime.dylib"
	case "windows":
		return "onnxruntime.dll"
	default:
		return "libonnxruntime.so"
	}
}

// ONNXRuntimeAsset looks up the pinned ONNX Runtime release asset for a given GOOS and GOARCH.
func ONNXRuntimeAsset(goos, goarch string) (ONNXRuntimeRelease, error) {
	key := goos + "/" + goarch
	release, ok := onnxRuntimeCatalog[key]
	if !ok {
		return ONNXRuntimeRelease{}, fmt.Errorf("%w: %s", ErrUnsupportedRuntimePlatform, key)
	}
	return release, nil
}

// SearchModelArtifacts returns the pinned downloadable artifacts for a known model name.
func SearchModelArtifacts(model string) ([]SearchModelArtifact, string, error) {
	sums, ok := modelChecksums[model]
	if !ok {
		return nil, "", fmt.Errorf("%w: %s (known: %s)", ErrUnknownSearchModel, model,
			strings.Join(KnownInstallableSearchModels(), ", "))
	}
	spec, _ := SearchModelByName(model)
	repo := spec.Repository
	artifacts := []SearchModelArtifact{
		{
			LocalName:  SearchModelFile,
			RemotePath: "onnx/" + SearchModelFile,
			URL:        fmt.Sprintf("https://huggingface.co/%s/resolve/main/onnx/%s", repo, SearchModelFile),
			SHA256:     sums[SearchModelFile],
		},
		{
			LocalName:  SearchTokenizerFile,
			RemotePath: SearchTokenizerFile,
			URL:        fmt.Sprintf("https://huggingface.co/%s/resolve/main/%s", repo, SearchTokenizerFile),
			SHA256:     sums[SearchTokenizerFile],
		},
	}
	return artifacts, repo, nil
}

// PlanSearchInstall computes the installation steps without touching the filesystem or network.
func PlanSearchInstall(input SearchInstallPlanInput) (SearchInstallPlan, error) {
	model := strings.TrimSpace(input.Model)
	if model == "" {
		model = DefaultSearchModel
	}
	artifacts, repo, err := SearchModelArtifacts(model)
	if err != nil {
		return SearchInstallPlan{}, err
	}
	release, err := ONNXRuntimeAsset(input.GOOS, input.GOARCH)
	if err != nil {
		return SearchInstallPlan{}, err
	}
	needRuntime := input.Force || !input.RuntimePresent
	needModel := input.Force || !input.ModelPresent
	steps := []string{}
	if needRuntime {
		steps = append(steps, fmt.Sprintf("download ONNX Runtime %s (%s) into %s",
			release.Version, release.ArchiveName, input.RuntimeDir))
	}
	if needModel {
		steps = append(steps, fmt.Sprintf("download %s (%s) into %s", model, repo, input.ModelDir))
	}
	steps = append(steps, "smoke test (two FR / EN sentences)")
	return SearchInstallPlan{
		Model:            model,
		Repository:       repo,
		Runtime:          release,
		ModelArtifacts:   artifacts,
		NeedRuntime:      needRuntime,
		NeedModel:        needModel,
		AlreadyInstalled: input.RuntimePresent && input.ModelPresent,
		Steps:            steps,
	}, nil
}

// EvaluateSmokeTest checks that the two FR/EN equivalent sentences rank closer than the unrelated
// sentence and that vectors have a non-zero dimension.
func EvaluateSmokeTest(vectors [][]float32) SearchSmokeTestResult {
	if len(vectors) < 3 || len(vectors[0]) == 0 {
		return SearchSmokeTestResult{}
	}
	ab := DotProduct(vectors[0], vectors[1])
	ac := DotProduct(vectors[0], vectors[2])
	return SearchSmokeTestResult{
		FrEn:        math.Round(ab*1000) / 1000,
		FrUnrelated: math.Round(ac*1000) / 1000,
		OK:          ab > ac && len(vectors[0]) > 0,
		Dim:         len(vectors[0]),
	}
}
