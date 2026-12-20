// The end-of-pass search indexing of a collection (`indexer_fin_de_passe`): a bounded budget, never a failure of the
// collection. It shares its options with `search index` through searchONNXSettings.
package main

import (
	"context"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/onnx"
	"github.com/human-in-command/visum/internal/store"
)

// indexer is the hook a pass calls after its commit: full says whether the pass was inside the collection window.
func (c *collectCall) indexer(cfg store.PassConfig) func(ctx context.Context, full bool, remSec float64) (core.Value, error) {
	settings := searchONNXSettings(c.native.conf)
	return func(ctx context.Context, full bool, remSec float64) (core.Value, error) {
		budget := core.PassBudget(full, settings.BudgetPassS, remSec)
		if budget <= 0 {
			return objectOf(fld("saute", core.BoolValue(true))), nil //nolint:misspell // internal key, translated at the boundary
		}
		report, err := c.native.db.SearchIndex(ctx, store.SearchIndexOptions{
			Model: settings.Model, BatchSize: settings.BatchSize, PauseMS: settings.PauseMS, BudgetSeconds: &budget,
			Active: settings.Active, Now: cfg.Now(),
			EmbedderFactory: func() (core.Embedder, func() error, error) {
				emb, err := onnx.NewEmbedder(settings)
				if err != nil {
					return nil, nil, err
				}
				return emb, emb.Close, nil
			},
		})
		if err != nil {
			return core.Value{}, err
		}
		return searchIndexValue(c.native, report), nil
	}
}
