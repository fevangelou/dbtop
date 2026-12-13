//go:build !linux && !freebsd && !openbsd

package postgres

import (
	"context"
	"database/sql"
)

func openAsOSUser(_ context.Context, _, _ string) *sql.DB {
	return nil
}
