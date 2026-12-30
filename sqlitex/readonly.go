package sqlitex

import (
	"context"
	"database/sql/driver"

	"github.com/backbar-dev/circuit/internal/verified"
)

// setReadOnly makes SQLite itself refuse, or accept again, every write on the
// connection. The readiness check's request (router.ReadyPage) may not change
// the database. ResetSession calls it whenever the pool hands the connection
// out again, so the next request's writes are accepted.
func (c *timingConn) setReadOnly(ctx context.Context, on bool) error {
	if c.readOnly == on {
		return nil
	}
	e, ok := c.c.(driver.ExecerContext)
	if !ok {
		return driver.ErrSkip
	}
	query := map[bool]string{true: "PRAGMA query_only=1", false: "PRAGMA query_only=0"}[on]
	if _, err := e.ExecContext(context.WithoutCancel(ctx), query, nil); err != nil {
		return err
	}
	c.readOnly = on
	return nil
}

// guard covers a connection opened for the request itself, which the pool
// hands out without calling ResetSession. It never turns writes back on.
func (c *timingConn) guard(ctx context.Context) error {
	if !verified.ReadOnly(ctx) {
		return nil
	}
	return c.setReadOnly(ctx, true)
}
