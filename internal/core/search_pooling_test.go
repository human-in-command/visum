// Pure unit tests of masked mean pooling and L2 normalization (384-dim unit vectors, padding mask
// exclusion, cosine similarity tolerance, and shape validation).
package core

import (
	"errors"
	"math"
	"testing"
)

func TestMaskedMeanPoolAndNormalizeMatchesReference(t *testing.T) {
	// Batch 2, SeqLen 3, HiddenDim 2.
	// Row 0: active tokens [1, 3] and [5, 1], padded token [999, -999] (must be ignored).
	//   Mean = [3, 2], norm = sqrt(13), normalized = [3/sqrt(13), 2/sqrt(13)].
	// Row 1: active tokens [0, 4], two padded tokens -> Mean = [0, 4], normalized = [0, 1].
	hidden := []float32{
		1, 3, 5, 1, 999, -999,
		0, 4, -50, 50, 123, 456,
	}
	mask := []int64{
		1, 1, 0,
		1, 0, 0,
	}
	vectors, err := MaskedMeanPoolAndNormalize(hidden, mask, 2, 3, 2)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	if len(vectors) != 2 {
		t.Fatalf("batch len: got %d", len(vectors))
	}
	want0 := []float64{3 / math.Sqrt(13), 2 / math.Sqrt(13)}
	for i := range want0 {
		if math.Abs(float64(vectors[0][i])-want0[i]) > 1e-6 {
			t.Errorf("row 0[%d]: got %f want %f", i, vectors[0][i], want0[i])
		}
	}
	if math.Abs(float64(vectors[1][0])) > 1e-6 || math.Abs(float64(vectors[1][1])-1) > 1e-6 {
		t.Errorf("row 1: got %v want [0 1]", vectors[1])
	}
	// Cosine between row 0 and row 1 is dot(row0, row1) == 2/sqrt(13).
	gotCos := DotProduct(vectors[0], vectors[1])
	wantCos := 2 / math.Sqrt(13)
	if math.Abs(gotCos-wantCos) > 1e-6 {
		t.Errorf("cosine: got %f want %f", gotCos, wantCos)
	}
}

func TestMaskedMeanPool384UnitNorm(t *testing.T) {
	const dim = 384
	hidden := make([]float32, 2*dim)
	for d := 0; d < dim; d++ {
		hidden[d] = float32(d%7) - 3.0
		hidden[dim+d] = float32((d*3)%5) - 2.0
	}
	vectors, err := MaskedMeanPoolAndNormalize(hidden, []int64{1, 1}, 1, 2, dim)
	if err != nil {
		t.Fatalf("pool 384: %v", err)
	}
	if len(vectors[0]) != dim {
		t.Fatalf("dim: got %d want %d", len(vectors[0]), dim)
	}
	norm := math.Sqrt(DotProduct(vectors[0], vectors[0]))
	if math.Abs(norm-1.0) > 1e-5 {
		t.Errorf("unit norm: got %f want 1.0", norm)
	}
}

func TestMaskedMeanPoolValidationAndZeroMask(t *testing.T) {
	// Zero mask stays finite (no NaN/Inf).
	vecs, err := MaskedMeanPoolAndNormalize([]float32{1, 2}, []int64{0}, 1, 1, 2)
	if err != nil {
		t.Fatalf("zero mask: %v", err)
	}
	for i, v := range vecs[0] {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v != 0 {
			t.Errorf("zero mask[%d]: got %f want 0", i, v)
		}
	}
	if _, err := MaskedMeanPoolAndNormalize([]float32{1}, []int64{1}, 1, 1, 2); !errors.Is(err, ErrInvalidTensorShape) {
		t.Errorf("bad hidden len: err %v", err)
	}
	if _, err := MaskedMeanPoolAndNormalize([]float32{1, 2}, []int64{1, 1}, 1, 1, 2); !errors.Is(err, ErrInvalidTensorShape) {
		t.Errorf("bad mask len: err %v", err)
	}
	if _, err := MaskedMeanPoolAndNormalize(nil, nil, 0, 1, 2); !errors.Is(err, ErrInvalidTensorShape) {
		t.Errorf("zero batch: err %v", err)
	}
}
