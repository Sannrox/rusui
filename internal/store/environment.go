package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

var ErrEnvironmentUnavailable = errors.New("environment is not ready")
var ErrEnvironmentBusy = errors.New("environment is busy")

// ListIdleGuestEnvironments lists ready container and machine
// environments idle past the sleep threshold. Process workspaces never sleep.
func ListIdleGuestEnvironments(s *Store, now time.Time, ttl, idle time.Duration) ([]Environment, error) {
	if idle <= 0 || ttl <= idle {
		return nil, nil
	}
	cutoff := now.Add(ttl - idle).UTC().Format(time.RFC3339Nano)
	rows, err := s.DB.Query(`SELECT id, name, driver, state, handle, source_hash, expires_at, slept_at, cpu_millis, memory_bytes, created_at, pinned
FROM environments WHERE name!=? AND driver IN ('container', 'machine') AND state=? AND COALESCE(pinned, 0)=0 AND expires_at IS NOT NULL AND expires_at<=? ORDER BY id`,
		LocalEnvironmentName, EnvReady, cutoff)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Environment
	for rows.Next() {
		e, err := scanEnvironment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

// lostGuestWhere selects the container and machine environments whose
// guest a lost lease holder left running: a turn on the environment is
// leased past its lease expiry and none holds a live lease. A row reserved
// for that stop (sleeping) is selected again only once its reservation is
// older than staleBefore, so one owner stops it at a time and a stop that a
// crash interrupted is taken over. Columns are qualified by table so a
// concurrent UPDATE rechecks them on the row it locks.
const lostGuestWhere = `environments.driver IN ('container', 'machine') AND environments.handle != ''
AND (environments.state = 'ready' OR (environments.state = 'sleeping' AND (environments.slept_at IS NULL OR environments.slept_at <= ?)))
AND EXISTS (SELECT 1 FROM turns t JOIN sessions s ON s.id=t.session_id
	WHERE s.environment_id=environments.id AND t.state='leased' AND t.lease_expires_at IS NOT NULL AND t.lease_expires_at<=?)
AND NOT EXISTS (SELECT 1 FROM turns t JOIN sessions s ON s.id=t.session_id
	WHERE s.environment_id=environments.id AND t.state='leased' AND (t.lease_expires_at IS NULL OR t.lease_expires_at>?))`

// ListLostGuestEnvironments lists the environments whose guest a lost lease
// holder left running (lostGuestWhere).
func ListLostGuestEnvironments(s *Store, now, staleBefore time.Time) ([]Environment, error) {
	stamp := now.UTC().Format(time.RFC3339Nano)
	rows, err := s.DB.Query(`SELECT id, name, driver, state, handle, source_hash, expires_at, slept_at, cpu_millis, memory_bytes, created_at, pinned
FROM environments WHERE `+lostGuestWhere+` ORDER BY id`, staleBefore.UTC().Format(time.RFC3339Nano), stamp, stamp)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Environment
	for rows.Next() {
		e, err := scanEnvironment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

// ReserveLostGuestSleep makes the caller the one owner of stopping
// environment id's lost guest: it marks the row sleeping as of now, which
// no other caller can reserve again before staleBefore passes now. It
// reports false when the guest is no longer lost or another owner holds it.
func ReserveLostGuestSleep(s *Store, id int64, now, staleBefore time.Time) (bool, error) {
	stamp := now.UTC().Format(time.RFC3339Nano)
	res, err := s.DB.Exec(`UPDATE environments SET state=?, slept_at=? WHERE id=? AND `+lostGuestWhere,
		EnvSleeping, stamp, id, staleBefore.UTC().Format(time.RFC3339Nano), stamp, stamp)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// GuestHeldByLostLeaseTx reports whether turnID's lapsed lease still guards
// a running or not yet stopped container or machine guest. Only the owner
// of the guest's stop expires such a lease (ListLostLeasesTx).
func GuestHeldByLostLeaseTx(tx *sql.Tx, turnID int64, now time.Time) (bool, error) {
	var n int
	err := tx.QueryRow(`SELECT COUNT(*) FROM turns t JOIN sessions s ON s.id=t.session_id JOIN environments e ON e.id=s.environment_id
WHERE t.id=? AND t.state='leased' AND t.lease_expires_at IS NOT NULL AND t.lease_expires_at<=?
AND e.driver IN ('container', 'machine') AND e.handle != '' AND e.state IN ('ready', 'sleeping')`,
		turnID, now.UTC().Format(time.RFC3339Nano)).Scan(&n)
	return n > 0, err
}

// ListLostLeasesTx lists the turns on environment envID whose lease lapsed.
func ListLostLeasesTx(tx *sql.Tx, envID int64, now time.Time) ([]*Job, error) {
	rows, err := tx.Query(`SELECT id, repo, item, item_kind, lane, pending_revision, claimed_revision, lease_generation, lease_expires_at, execution_deadline_at, retry_count, state FROM jobs
WHERE state='leased' AND lease_expires_at IS NOT NULL AND lease_expires_at<=?
AND id IN (SELECT t.id FROM turns t JOIN sessions s ON s.id=t.session_id WHERE s.environment_id=?)`,
		now.UTC().Format(time.RFC3339Nano), envID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []*Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// ExpireEnvironmentWithReceipt marks environment id expired and clears
// its handle in one transaction with an expire receipt carrying detail. It
// reports false, writing nothing, when the row no longer holds handle.
func ExpireEnvironmentWithReceipt(s *Store, id int64, handle, detail string, now time.Time) (bool, error) {
	expired := false
	err := s.Tx(func(tx *sql.Tx) error {
		expired = false // Tx may rerun this callback
		res, err := tx.Exec(`UPDATE environments SET state=?, handle='', slept_at=NULL WHERE id=? AND handle=? AND state!=?`, EnvExpired, id, handle, EnvExpired)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO environment_receipts (environment_id, session_id, kind, state, detail, created_at)
VALUES (?, (SELECT id FROM sessions WHERE environment_id=? ORDER BY id LIMIT 1), 'expire', 'succeeded', ?, ?)`,
			id, id, detail, now.UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		expired = true
		return nil
	})
	return expired, err
}

// ReserveEnvironmentSleep makes the eligibility check and sleeping state
// visible atomically, so new grants cannot race with stopping the runtime.
func ReserveEnvironmentSleep(s *Store, id int64, now time.Time) (bool, error) {
	return reserveEnvironmentSleep(s, id, now, 0, 0)
}

func ReserveIdleEnvironmentSleep(s *Store, id int64, now time.Time, ttl, idle time.Duration) (bool, error) {
	if idle <= 0 || ttl <= idle {
		return false, nil
	}
	return reserveEnvironmentSleep(s, id, now, ttl, idle)
}

func reserveEnvironmentSleep(s *Store, id int64, now time.Time, ttl, idle time.Duration) (bool, error) {
	reserved := false
	err := s.Tx(func(tx *sql.Tx) error {
		reserved = false // Tx may rerun this callback
		var state, driver, name string
		var expiresAt sql.NullString
		var pinned int
		if err := tx.QueryRow(`SELECT state, driver, name, expires_at, COALESCE(pinned, 0) FROM environments WHERE id=?`, id).Scan(&state, &driver, &name, &expiresAt, &pinned); err != nil {
			return err
		}
		if state != EnvReady || driver == "" || name == LocalEnvironmentName {
			return nil
		}
		if idle > 0 && pinned != 0 {
			return nil
		}
		if idle > 0 {
			if !expiresAt.Valid {
				return nil
			}
			lastActivityExpiry, err := time.Parse(time.RFC3339Nano, expiresAt.String)
			if err != nil {
				return err
			}
			if lastActivityExpiry.After(now.Add(ttl - idle)) {
				return nil
			}
		}
		nowText := now.UTC().Format(time.RFC3339Nano)
		var active int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM turns t JOIN sessions s ON s.id=t.session_id
WHERE s.environment_id=? AND t.state IN ('queued','leased')`, id).Scan(&active); err != nil {
			return err
		}
		if active > 0 {
			return nil
		}
		if err := tx.QueryRow(`SELECT COUNT(*) FROM terminal_leases WHERE environment_id=? AND expires_at>?`, id, nowText).Scan(&active); err != nil {
			return err
		}
		if active > 0 {
			return nil
		}
		if err := tx.QueryRow(`SELECT COUNT(*) FROM preview_grants WHERE environment_id=? AND revoked=0 AND expires_at>?`, id, nowText).Scan(&active); err != nil {
			return err
		}
		if active > 0 {
			return nil
		}
		res, err := tx.Exec(`UPDATE environments SET state=?, slept_at=? WHERE id=? AND state=?`,
			EnvSleeping, nowText, id, EnvReady)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		reserved = n == 1
		return err
	})
	return reserved, err
}

func RestoreEnvironmentReady(s *Store, id int64) error {
	_, err := s.DB.Exec(`UPDATE environments SET state=?, slept_at=NULL WHERE id=? AND state=?`, EnvReady, id, EnvSleeping)
	return err
}

func GetSessionByEnvironment(s *Store, envID int64) (*Session, error) {
	var id int64
	err := s.DB.QueryRow(`SELECT id FROM sessions WHERE environment_id=? ORDER BY id LIMIT 1`, envID).Scan(&id)
	if err != nil {
		return nil, err
	}
	return GetSession(s, id)
}

func InsertEnvironmentReceipt(s *Store, envID int64, kind, state, detail string, now time.Time) error {
	_, err := s.DB.Exec(`INSERT INTO environment_receipts (environment_id, session_id, kind, state, detail, created_at)
VALUES (?, (SELECT id FROM sessions WHERE environment_id=? ORDER BY id LIMIT 1), ?, ?, ?, ?)`,
		envID, envID, kind, state, detail, now.UTC().Format(time.RFC3339Nano))
	return err
}

// SetEnvironmentPinned records or clears the idle-sleep pin. A transition
// writes a pin or unpin receipt with state succeeded. Idempotent.
func SetEnvironmentPinned(s *Store, envID int64, pinned bool, now time.Time) (changed bool, err error) {
	want := 0
	kind := "unpin"
	if pinned {
		want = 1
		kind = "pin"
	}
	err = s.Tx(func(tx *sql.Tx) error {
		changed = false
		var current int
		if err := tx.QueryRow(`SELECT COALESCE(pinned, 0) FROM environments WHERE id=?`, envID).Scan(&current); err != nil {
			return err
		}
		if current == want {
			return nil
		}
		res, err := tx.Exec(`UPDATE environments SET pinned=? WHERE id=? AND pinned=?`, want, envID, current)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return nil
		}
		if _, err := tx.Exec(`INSERT INTO environment_receipts (environment_id, session_id, kind, state, detail, created_at)
VALUES (?, (SELECT id FROM sessions WHERE environment_id=? ORDER BY id LIMIT 1), ?, 'succeeded', '', ?)`,
			envID, envID, kind, now.UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		changed = true
		return nil
	})
	return changed, err
}

// ReplaceSessionEnvironment points the session at its replacement
// environment and records the replacement on the old one, atomically. The
// old environment keeps its id and stays expired; a new guest never runs
// under an id that already named another.
func ReplaceSessionEnvironment(s *Store, sessionID, oldID, newID int64, now time.Time) error {
	return s.Tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE sessions SET environment_id=? WHERE id=? AND environment_id=?`, newID, sessionID, oldID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return fmt.Errorf("session %d no longer names environment %d", sessionID, oldID)
		}
		_, err = tx.Exec(`INSERT INTO environment_receipts (environment_id, session_id, kind, state, detail, created_at)
VALUES (?, ?, 'replace', 'succeeded', ?, ?)`, oldID, sessionID, fmt.Sprintf("replaced by environment %d", newID), now.UTC().Format(time.RFC3339Nano))
		return err
	})
}

func ListEnvironmentReceipts(s *Store, sessionID int64) ([]EnvironmentReceipt, error) {
	rows, err := s.DB.Query(`SELECT id, environment_id, session_id, kind, state, detail, created_at
FROM environment_receipts WHERE session_id=? ORDER BY id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanEnvironmentReceipts(rows)
}

func ListEnvironmentReceiptPage(s *Store, sessionID, afterID int64, limit int) ([]EnvironmentReceipt, bool, error) {
	if afterID < 0 || limit <= 0 {
		return nil, false, errors.New("invalid environment receipt page")
	}
	rows, err := s.DB.Query(`SELECT id, environment_id, session_id, kind, state, detail, created_at
FROM environment_receipts WHERE session_id=? AND id>? ORDER BY id LIMIT ?`, sessionID, afterID, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = rows.Close() }()
	receipts, err := scanEnvironmentReceipts(rows)
	if err != nil {
		return nil, false, err
	}
	hasMore := len(receipts) > limit
	if hasMore {
		receipts = receipts[:limit]
	}
	if receipts == nil {
		receipts = []EnvironmentReceipt{}
	}
	return receipts, hasMore, nil
}

func scanEnvironmentReceipts(rows *sql.Rows) ([]EnvironmentReceipt, error) {
	var out []EnvironmentReceipt
	for rows.Next() {
		var receipt EnvironmentReceipt
		var sid sql.NullInt64
		var created string
		if err := rows.Scan(&receipt.ID, &receipt.EnvironmentID, &sid, &receipt.Kind, &receipt.State, &receipt.Detail, &created); err != nil {
			return nil, err
		}
		if sid.Valid {
			receipt.SessionID = &sid.Int64
		}
		t, err := time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return nil, err
		}
		receipt.CreatedAt = t
		out = append(out, receipt)
	}
	return out, rows.Err()
}

func TouchSessionEnvironmentTx(tx *sql.Tx, sessionID int64, now, expiresAt time.Time) error {
	var environmentID int64
	var currentExpiry sql.NullString
	err := tx.QueryRow(`SELECT id, expires_at FROM environments
WHERE id=(SELECT environment_id FROM sessions WHERE id=?) AND state!=?`, sessionID, EnvExpired).
		Scan(&environmentID, &currentExpiry)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if currentExpiry.Valid {
		current, err := time.Parse(time.RFC3339Nano, currentExpiry.String)
		if err != nil {
			return err
		}
		if !current.After(now) {
			return nil
		}
	}
	query := `UPDATE environments SET expires_at=? WHERE id=? AND state!=? AND expires_at IS NULL`
	args := []any{expiresAt.UTC().Format(time.RFC3339Nano), environmentID, EnvExpired}
	if currentExpiry.Valid {
		query = `UPDATE environments SET expires_at=? WHERE id=? AND state!=? AND expires_at=?`
		args = append(args, currentExpiry.String)
	}
	_, err = tx.Exec(query, args...)
	return err
}
