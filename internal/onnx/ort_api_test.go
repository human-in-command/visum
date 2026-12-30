package onnx

import (
	"math"
	"testing"
)

func TestValidateFloatOutput(t *testing.T) {
	const (
		float16Type int32 = 10
		uint8Type   int32 = 2
	)
	huge := math.MaxInt / 8
	cases := []struct {
		name          string
		elemType      int32
		dims          []int64
		batch, seqLen int
		wantTotal     int
	}{
		{"valid", onnxTensorTypeFloat, []int64{2, 3, 384}, 2, 3, 2304},
		{"largest hidden dim", onnxTensorTypeFloat, []int64{1, 1, maxHiddenDim}, 1, 1, maxHiddenDim},
		{"float16", float16Type, []int64{2, 3, 384}, 2, 3, 0},
		{"uint8", uint8Type, []int64{2, 3, 384}, 2, 3, 0},
		{"rank 2", onnxTensorTypeFloat, []int64{2, 3}, 2, 3, 0},
		{"batch mismatch", onnxTensorTypeFloat, []int64{1, 3, 384}, 2, 3, 0},
		{"sequence mismatch", onnxTensorTypeFloat, []int64{2, 4, 384}, 2, 3, 0},
		{"zero batch", onnxTensorTypeFloat, []int64{0, 3, 384}, 0, 3, 0},
		{"zero sequence", onnxTensorTypeFloat, []int64{2, 0, 384}, 2, 0, 0},
		{"zero hidden dim", onnxTensorTypeFloat, []int64{2, 3, 0}, 2, 3, 0},
		{"negative hidden dim", onnxTensorTypeFloat, []int64{2, 3, -1}, 2, 3, 0},
		{"oversized hidden dim", onnxTensorTypeFloat, []int64{2, 3, maxHiddenDim + 1}, 2, 3, 0},
		{"batch overflow", onnxTensorTypeFloat, []int64{int64(huge), 3, 384}, huge, 3, 0},
		{"sequence overflow", onnxTensorTypeFloat, []int64{2, int64(huge), 384}, 2, huge, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			hidden, total, err := validateFloatOutput(c.elemType, c.dims, c.batch, c.seqLen)
			if c.wantTotal == 0 {
				if err == nil || hidden != 0 || total != 0 {
					t.Fatalf("expected refusal, got hidden=%d total=%d err=%v", hidden, total, err)
				}
				return
			}
			if err != nil || total != c.wantTotal || int64(hidden) != c.dims[2] {
				t.Fatalf("got hidden=%d total=%d err=%v, want total=%d", hidden, total, err, c.wantTotal)
			}
		})
	}
}
