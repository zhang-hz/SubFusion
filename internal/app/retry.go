package app

import (
	"context"
	"strings"
	"time"
)

// sqliteBusy reports whether err is a transient SQLite writer conflict. Deferred
// transactions that read before writing can fail with SQLITE_BUSY_SNAPSHOT when
// another write commits in between; the SQLite busy handler cannot resolve that
// case, so the transaction must be restarted with a fresh snapshot.
func sqliteBusy(err error) bool {
	if err == nil {
		return false
	}
	message := err.Error()
	return strings.Contains(message, "SQLITE_BUSY") || strings.Contains(message, "database is locked")
}

// maxSQLiteBusyAttempts bounds how often one short write transaction is
// restarted on a transient writer conflict.
const maxSQLiteBusyAttempts = 5

// retrySQLiteBusy runs one short storage transaction, restarting it on
// transient SQLite writer conflicts. It never retries non-conflict errors and
// preserves the final error after the attempt budget is exhausted.
func retrySQLiteBusy(ctx context.Context, write func() error) error {
	var err error
	for attempt := 0; attempt < maxSQLiteBusyAttempts; attempt++ {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		err = write()
		if !sqliteBusy(err) {
			return err
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 2 * time.Millisecond)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}
	return err
}
