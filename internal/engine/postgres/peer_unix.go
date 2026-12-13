//go:build linux || freebsd || openbsd

package postgres

import (
	"context"
	"database/sql"
	"os/user"
	"strconv"

	"golang.org/x/sys/unix"
)

func openAsOSUser(ctx context.Context, dsn, pgUser string) *sql.DB {
	targetOSUser, err := user.Lookup(pgUser)
	if err != nil {
		return nil
	}
	uid, err := strconv.Atoi(targetOSUser.Uid)
	if err != nil || uid <= 0 {
		return nil
	}
	if err := unix.Setresuid(-1, uid, 0); err != nil {
		return nil
	}
	db2, oErr := sql.Open("pgx", dsn)
	if oErr != nil {
		_ = unix.Setresuid(-1, 0, 0)
		return nil
	}
	db2.SetMaxOpenConns(1)
	db2.SetMaxIdleConns(1)
	db2.SetConnMaxLifetime(0)
	pingErr := db2.PingContext(ctx)
	_ = unix.Setresuid(-1, 0, 0)
	if pingErr != nil {
		_ = db2.Close()
		return nil
	}
	return db2
}
