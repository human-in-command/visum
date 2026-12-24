package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestDevBuildRefusalMessage(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "visum.db")
	db, err := OpenDepot(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.tx(ctx, func(c *sql.Conn) error {
		_, err := c.ExecContext(ctx, "INSERT OR REPLACE INTO reglage (cle, valeur) VALUES (?, '1.0.0')", core.SeenVersionKey)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	previous := guardedProgram
	t.Cleanup(func() { guardedProgram = previous })
	guardedProgram = "0.0.0-dev"
	err = refuseInstalled(ctx, path, 1000)
	if err == nil || !strings.HasSuffix(err.Error(), "Use the installed visum") || strings.Contains(err.Error(), core.DevBuildOpenEnv) {
		t.Fatalf("refusal = %v", err)
	}
}
