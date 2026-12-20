// Pure unit tests of the search installer planner, pinned checksum catalog, and smoke-test evaluator.
package core

import (
	"errors"
	"testing"
)

func TestPlanSearchInstallFreshAlreadyAndForce(t *testing.T) {
	fresh, err := PlanSearchInstall(SearchInstallPlanInput{
		Model:      DefaultSearchModel,
		GOOS:       "linux",
		GOARCH:     "amd64",
		RuntimeDir: "/opt/visum/onnxruntime",
		ModelDir:   "/opt/visum/models/multilingual-e5-small",
	})
	if err != nil {
		t.Fatalf("fresh plan: %v", err)
	}
	if !fresh.NeedRuntime || !fresh.NeedModel || fresh.AlreadyInstalled {
		t.Fatalf("fresh flags: %+v", fresh)
	}
	if len(fresh.Steps) != 3 {
		t.Errorf("fresh steps: got %v", fresh.Steps)
	}
	if fresh.Runtime.LibraryName != "libonnxruntime.so" || len(fresh.Runtime.SHA256) != 64 {
		t.Errorf("runtime asset: %+v", fresh.Runtime)
	}
	if len(fresh.ModelArtifacts) != 2 {
		t.Errorf("model artifacts: %+v", fresh.ModelArtifacts)
	}

	installed, err := PlanSearchInstall(SearchInstallPlanInput{
		Model:          DefaultSearchModel,
		GOOS:           "darwin",
		GOARCH:         "arm64",
		RuntimeDir:     "/opt/visum/onnxruntime",
		ModelDir:       "/opt/visum/models/multilingual-e5-small",
		RuntimePresent: true,
		ModelPresent:   true,
	})
	if err != nil {
		t.Fatalf("installed plan: %v", err)
	}
	if installed.NeedRuntime || installed.NeedModel || !installed.AlreadyInstalled {
		t.Fatalf("installed flags: %+v", installed)
	}
	if len(installed.Steps) != 1 {
		t.Errorf("installed steps: got %v", installed.Steps)
	}
	if installed.Runtime.LibraryName != "libonnxruntime.dylib" {
		t.Errorf("darwin lib: got %q", installed.Runtime.LibraryName)
	}

	forced, err := PlanSearchInstall(SearchInstallPlanInput{
		Model:          "paraphrase-multilingual-MiniLM-L12-v2",
		GOOS:           "windows",
		GOARCH:         "amd64",
		RuntimeDir:     "C:\\visum\\onnxruntime",
		ModelDir:       "C:\\visum\\models\\minilm",
		RuntimePresent: true,
		ModelPresent:   true,
		Force:          true,
	})
	if err != nil {
		t.Fatalf("forced plan: %v", err)
	}
	if !forced.NeedRuntime || !forced.NeedModel || len(forced.Steps) != 3 {
		t.Fatalf("forced plan: %+v", forced)
	}
	if forced.Runtime.LibraryName != "onnxruntime.dll" {
		t.Errorf("windows lib: got %q", forced.Runtime.LibraryName)
	}
}

func TestPlanSearchInstallErrors(t *testing.T) {
	if _, err := PlanSearchInstall(SearchInstallPlanInput{
		Model: "unknown-model", GOOS: "linux", GOARCH: "amd64",
	}); !errors.Is(err, ErrUnknownSearchModel) {
		t.Errorf("unknown model: err %v", err)
	}
	if _, err := PlanSearchInstall(SearchInstallPlanInput{
		Model: DefaultSearchModel, GOOS: "plan9", GOARCH: "amd64",
	}); !errors.Is(err, ErrUnsupportedRuntimePlatform) {
		t.Errorf("unsupported platform: err %v", err)
	}
}

func TestEvaluateSmokeTest(t *testing.T) {
	ok := EvaluateSmokeTest([][]float32{
		NormalizeVector([]float32{1, 0, 0}),
		NormalizeVector([]float32{0.9, 0.1, 0}),
		NormalizeVector([]float32{0, 0, 1}),
	})
	if !ok.OK || ok.Dim != 3 || ok.FrEn <= ok.FrUnrelated {
		t.Errorf("smoke test pass: %+v", ok)
	}
	bad := EvaluateSmokeTest([][]float32{
		NormalizeVector([]float32{1, 0}),
		NormalizeVector([]float32{0, 1}),
		NormalizeVector([]float32{1, 0}),
	})
	if bad.OK {
		t.Errorf("smoke test fail: %+v", bad)
	}
	if empty := EvaluateSmokeTest(nil); empty.OK || empty.Dim != 0 {
		t.Errorf("smoke test empty: %+v", empty)
	}
}
