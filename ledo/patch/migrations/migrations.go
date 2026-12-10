// Package migrations holds the schema of the Ledo patch module's own tables.
//
// It uses its own goose client and status table (ledo_migration_status), so
// upstream Fleet never sees these migrations: `fleet prepare db` and the
// stock image's migration checks behave exactly as without the fork, and
// going back to the stock image needs no database change.
//
// File names carry the version, as in Fleet's own migrations
// (YYYYMMDDHHMMSS_Name.go); goose reads it from the caller's filename.
package migrations

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/fleetdm/fleet/v4/server/goose"
)

// StatusTable records which of these migrations have run.
const StatusTable = "ledo_migration_status"

// Client is the goose client for this package's migrations.
var Client = goose.New(StatusTable, goose.MySqlDialect{})

const lockName = "ledo_patch_migrate"

// Up applies pending migrations while holding a MySQL advisory lock, so
// several Fleet replicas starting together run them once.
func Up(ctx context.Context, db *sql.DB) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var got sql.NullInt64
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, ?)", lockName, int((2 * time.Minute).Seconds())).Scan(&got); err != nil {
		return fmt.Errorf("take migration lock: %w", err)
	}
	if !got.Valid || got.Int64 != 1 {
		return fmt.Errorf("could not take the %s lock", lockName)
	}
	defer conn.ExecContext(context.WithoutCancel(ctx), "SELECT RELEASE_LOCK(?)", lockName) //nolint:errcheck
	return Client.Up(db, "")
}
