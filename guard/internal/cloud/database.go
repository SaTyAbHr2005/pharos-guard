package cloud

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
)

const (
	maxConnections = 24 // an operator can write pool_max_conns into the address
	maxTries       = 3
	connectTime    = 2 * time.Second
)

// Database is PostgreSQL with the role pharos_vendor. Every query names the company,
// and the row rules of the database look at it once more.
type Database struct {
	// One pool for everything. A few connections only for the first look of a request were
	// measured: a new account writes there too, so they all waited for the disk, and the
	// slowest 5% of the answers took a second and not a tenth of it.
	pool   *pgxpool.Pool
	vendor string // the name of the connector
}

// Open gets ready. The database may still be away.
func Open(address, vendor string) (*Database, error) {
	config, err := pgxpool.ParseConfig(address)
	if err != nil {
		return nil, errors.New("the address of the database is wrong") // the text of err can hold parts of it
	}
	// Values never become a part of the text of a query, whatever the address says.
	config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeCacheStatement
	config.ConnConfig.ConnectTimeout = connectTime
	if !strings.Contains(address, "pool_max_conns") {
		config.MaxConns = maxConnections
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		return nil, errors.New("the database cannot be used")
	}
	return &Database{pool, vendor}, nil
}

// Close ends every connection.
func (d *Database) Close() { d.pool.Close() }

const setCompany = `SELECT set_config('pharos.tenant_id', $1, true)`

// inCompany runs one transaction that can only see this company.
func (d *Database) inCompany(ctx context.Context, tenant string, do func(pgx.Tx) error) error {
	return safe(pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, setCompany, tenant); err != nil {
			return err
		}
		return do(tx)
	}))
}

// safe removes the texts of the database, because they can quote values.
func safe(err error) error {
	if wrong := (*pgconn.PgError)(nil); errors.As(err, &wrong) {
		return databaseError(wrong.Code)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errSlow
	}
	if wrong := (*pgconn.ConnectError)(nil); errors.As(err, &wrong) {
		return errAway
	}
	return err
}

var (
	errAway = errors.New("the database cannot be reached")
	errSlow = errors.New("the database did not answer in time")
	errGone = errors.New("the person of a request is not there any more")
)

// databaseError is the code of an error, without its text.
type databaseError string

func (e databaseError) Error() string {
	return "the database refused a question with the code " + string(e)
}

const readSession = `SELECT labels, recent, passed, calls, orders_at IS NOT NULL FROM vendor_sessions WHERE tenant_id = $1 AND session_id = $2`

const readStops = `SELECT coalesce(session_id, ''), coalesce(user_id, ''), coalesce(agent, '') FROM stops
	WHERE tenant_id = $1 AND lifted_at IS NULL AND (kind = 'agent' OR session_id = $2 OR $2 = '') ORDER BY 1, 2, 3`

// Look is a part of store. All questions are one message to the database.
func (d *Database) Look(ctx context.Context, key key, who person) (person, state, error) {
	var found state
	// Without BEGIN, everything up to the end of a batch is one transaction. So the
	// company counts for all of it, and for nothing after it.
	batch := &pgx.Batch{}
	batch.Queue(setCompany, key.tenant)
	// This can write who somebody is. It need not wait for the disk by itself: Settle does,
	// before anybody gets the answer, and then everything before it is there as well.
	batch.Queue(`SELECT set_config('synchronous_commit', 'off', true)`)
	repeated := false
	batch.Queue(`SELECT EXISTS (SELECT FROM vendor_requests WHERE tenant_id = $1 AND vendor = $2 AND request_id = $3)`, key.tenant, d.vendor, key.request).
		QueryRow(func(row pgx.Row) error { return row.Scan(&repeated) })
	batch.Queue(readSession, key.tenant, key.session).QueryRow(func(row pgx.Row) error {
		if err := scanSession(row, &found); !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		return nil // a new one
	})
	batch.Queue(readStops, key.tenant, key.session).Query(func(rows pgx.Rows) error { return scanStops(rows, &found) })
	if who.UserID == "" {
		user, err := ids.New("usr")
		if err != nil {
			return who, found, err
		}
		device, err := ids.New("dev")
		if err != nil {
			return who, found, err
		}
		batch.Queue(`SELECT user_id, device_id, groups FROM vendor_person($1, $2, $3, $4, $5, $6, $7, $8)`,
			key.tenant, d.vendor, key.vendorUser, key.email, key.groups, user, device, key.directory).
			QueryRow(func(row pgx.Row) error { return row.Scan(&who.UserID, &who.DeviceID, &who.Groups) })
	}
	if err := d.pool.SendBatch(ctx, batch).Close(); err != nil {
		return person{}, state{}, safe(err)
	}
	if repeated {
		return person{}, state{}, ErrRepeated
	}
	who.Groups = groupsOf(who.Groups)
	return who, found, nil
}

func scanSession(row pgx.Row, found *state) error {
	var recent, passed, calls []byte
	if err := row.Scan(&found.labels, &recent, &passed, &calls, &found.orders); err != nil {
		return err
	}
	var err error
	if found.recent, err = readRecent(recent); err != nil {
		return err
	}
	if found.passed, err = readPassed(passed); err != nil {
		return err
	}
	found.calls, err = readCalls(calls)
	return err
}

func scanStops(rows pgx.Rows, found *state) error {
	var err error
	found.stops, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (stop, error) {
		var one stop
		err := row.Scan(&one.session, &one.user, &one.agent)
		return one, err
	})
	return err
}

// Settle is a part of store. It tries again when another transaction was in the way or
// the connection broke.
func (d *Database) Settle(ctx context.Context, key key, decide func(state) (change, error)) error {
	unsure := false // the last try can have been stored, and only the answer is lost
	for try := 1; ; try++ {
		sent, err := d.settle(ctx, key, decide)
		if errors.Is(err, ErrRepeated) && unsure {
			return nil // it was this one
		}
		if err == nil || try == maxTries || ctx.Err() != nil || !mayRepeat(err) {
			return safe(err)
		}
		unsure = unsure || sent
	}
}

// mayRepeat says whether another try can help.
func mayRepeat(err error) bool {
	for _, mine := range []error{ErrRepeated, errWait, errEvent, errGone, errStored} {
		if errors.Is(err, mine) {
			return false
		}
	}
	if wrong := (*pgconn.PgError)(nil); errors.As(err, &wrong) {
		// A conflict, a deadlock, or the database is about to stop.
		return slices.Contains([]string{"40001", "40P01", "57P01"}, wrong.Code)
	}
	return true
}

func (d *Database) settle(ctx context.Context, key key, decide func(state) (change, error)) (sent bool, _ error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }() // it does nothing after a commit

	// A second request with the same ID waits here until the first one is done. The
	// order of the locks is always the same: request, session, person.
	var found state
	batch := &pgx.Batch{}
	batch.Queue(setCompany, key.tenant)
	batch.Queue(`INSERT INTO vendor_requests (tenant_id, vendor, request_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, key.tenant, d.vendor, key.request).
		Exec(func(done pgconn.CommandTag) error {
			if done.RowsAffected() == 0 {
				return ErrRepeated
			}
			return nil
		})
	batch.Queue(`INSERT INTO vendor_sessions (tenant_id, session_id, user_id, vendor, product) VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`,
		key.tenant, key.session, key.who.UserID, d.vendor, key.product)
	batch.Queue(readSession+` FOR UPDATE`, key.tenant, key.session).QueryRow(func(row pgx.Row) error { return scanSession(row, &found) })
	batch.Queue(readStops, key.tenant, key.session).Query(func(rows pgx.Rows) error { return scanStops(rows, &found) })
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return false, err
	}

	next, err := decide(found)
	if err != nil {
		return false, err
	}
	recent, err := writeRecent(next.recent)
	if err != nil {
		return false, err
	}
	passed, err := writePassed(next.passed)
	if err != nil {
		return false, err
	}
	calls, err := writeCalls(next.calls)
	if err != nil {
		return false, err
	}
	batch = &pgx.Batch{}
	batch.Queue(`UPDATE vendor_sessions SET labels = $3, recent = $4, passed = $5, user_id = $6, product = $7, calls = $8, updated_at = now()
		WHERE tenant_id = $1 AND session_id = $2`, key.tenant, key.session, list(next.labels), recent, passed, key.who.UserID, key.product, calls)
	if len(next.events) > 0 {
		// The numbers of a device have no gap, because they come back when this fails.
		batch.Queue(`WITH counter AS (
				UPDATE vendor_people SET sequence = sequence + cardinality($4::jsonb[])
				WHERE tenant_id = $1 AND vendor = $2 AND vendor_user_id = $3 AND device_id = $5 RETURNING sequence)
			INSERT INTO vendor_events (tenant_id, event)
			SELECT $1, jsonb_set(one.event, '{device_sequence}', to_jsonb(counter.sequence - cardinality($4::jsonb[]) + one.place))
			FROM counter, unnest($4::jsonb[]) WITH ORDINALITY AS one (event, place) ORDER BY one.place`,
			key.tenant, d.vendor, key.vendorUser, next.events, key.who.DeviceID).
			Exec(func(done pgconn.CommandTag) error {
				if done.RowsAffected() != int64(len(next.events)) {
					return errGone
				}
				return nil
			})
	}
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

// Remember is a part of store.
func (d *Database) Remember(ctx context.Context, tenant, request string) error {
	return d.inCompany(ctx, tenant, func(tx pgx.Tx) error {
		done, err := tx.Exec(ctx, `INSERT INTO vendor_requests (tenant_id, vendor, request_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, tenant, d.vendor, request)
		if err == nil && done.RowsAffected() == 0 {
			return ErrRepeated
		}
		return err
	})
}

// SuspectOrders is a part of store.
func (d *Database) SuspectOrders(ctx context.Context, tenant, session string) error {
	return d.inCompany(ctx, tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE vendor_sessions SET orders_at = coalesce(orders_at, now()) WHERE tenant_id = $1 AND session_id = $2`, tenant, session)
		return err
	})
}

type storedBundle struct {
	version  int64
	envelope string
}

const maxBundles = 3 // that are tried when the newest one is broken

// Bundles is a part of store.
func (d *Database) Bundles(ctx context.Context, tenant string, above int64) (found []storedBundle, err error) {
	err = d.inCompany(ctx, tenant, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT bundle_version, envelope FROM bundles WHERE tenant_id = $1 AND bundle_version > $2 ORDER BY bundle_version DESC LIMIT $3`,
			tenant, above, maxBundles)
		if err != nil {
			return err
		}
		found, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (storedBundle, error) {
			var one storedBundle
			err := row.Scan(&one.version, &one.envelope)
			return one, err
		})
		return err
	})
	return found, err
}

// Stops is a part of store.
func (d *Database) Stops(ctx context.Context, tenant string) ([]stop, error) {
	var found state
	err := d.inCompany(ctx, tenant, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, readStops, tenant, "")
		if err != nil {
			return err
		}
		return scanStops(rows, &found)
	})
	return found.stops, err
}
