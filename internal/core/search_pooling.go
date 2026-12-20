// Masked mean pooling and L2 normalization for transformer token embeddings (issue #486), matching
// `assistant/embeddings_travailleur.py`: averages hidden states over active attention-mask tokens
// (floored at 1e-9) and normalizes each vector to unit L2 length (floored at 1e-12), returning
// float32 vectors ready for cosine similarity by dot product and SQLite BLOB storage. Pure: no I/O.
package core

import (
	"errors"
	"fmt"
	"math"
)

// ErrInvalidTensorShape refuses a mismatch between tensor buffer lengths and declared dimensions.
var ErrInvalidTensorShape = errors.New("invalid tensor shape")

const (
	poolingMaskFloor = 1e-9
	poolingNormFloor = 1e-12
)

// MaskedMeanPoolAndNormalize computes masked mean pooling over [batchSize, seqLen, hiddenDim]
// hidden states weighted by [batchSize, seqLen] attentionMask (1 active, 0 padded), then L2
// normalizes each resulting vector to float32 unit length.
func MaskedMeanPoolAndNormalize(hidden []float32, attentionMask []int64, batchSize, seqLen, hiddenDim int) ([][]float32, error) {
	if batchSize <= 0 || seqLen <= 0 || hiddenDim <= 0 {
		return nil, fmt.Errorf("%w: non-positive dimensions (%d, %d, %d)", ErrInvalidTensorShape, batchSize, seqLen, hiddenDim)
	}
	wantHidden := batchSize * seqLen * hiddenDim
	wantMask := batchSize * seqLen
	if len(hidden) != wantHidden {
		return nil, fmt.Errorf("%w: hidden len %d != %d", ErrInvalidTensorShape, len(hidden), wantHidden)
	}
	if len(attentionMask) != wantMask {
		return nil, fmt.Errorf("%w: attention mask len %d != %d", ErrInvalidTensorShape, len(attentionMask), wantMask)
	}
	out := make([][]float32, batchSize)
	for b := 0; b < batchSize; b++ {
		pooled := make([]float64, hiddenDim)
		var maskSum float64
		maskBase := b * seqLen
		hiddenBase := b * seqLen * hiddenDim
		for t := 0; t < seqLen; t++ {
			if attentionMask[maskBase+t] == 0 {
				continue
			}
			maskSum++
			tokenOffset := hiddenBase + t*hiddenDim
			for d := 0; d < hiddenDim; d++ {
				pooled[d] += float64(hidden[tokenOffset+d])
			}
		}
		denom := maskSum
		if denom < poolingMaskFloor {
			denom = poolingMaskFloor
		}
		var normSq float64
		for d := 0; d < hiddenDim; d++ {
			pooled[d] /= denom
			normSq += pooled[d] * pooled[d]
		}
		norm := math.Sqrt(normSq)
		if norm < poolingNormFloor {
			norm = poolingNormFloor
		}
		vec := make([]float32, hiddenDim)
		for d := 0; d < hiddenDim; d++ {
			vec[d] = float32(pooled[d] / norm)
		}
		out[b] = vec
	}
	return out, nil
}
