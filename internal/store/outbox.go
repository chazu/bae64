package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// OutboxRow is a single pending or shipped row.
type OutboxRow struct {
	ID        int64
	AppID     string
	Kind      string
	Payload   []byte
	CreatedAt time.Time
	ShippedAt *time.Time
}

// Enqueue inserts a new outbox row. Caller passes a transaction so the
// app's data write and the outbox enqueue are atomic. For ad-hoc writes
// not tied to other tables, use EnqueueDirect.
func (s *Store) Enqueue(ctx context.Context, tx *sql.Tx, kind string, payload []byte) (int64, error) {
	res, err := tx.ExecContext(ctx,
		`INSERT INTO outbox (app_id, kind, payload, created_at) VALUES (?, ?, ?, ?)`,
		s.appID, kind, payload, time.Now().UTC().UnixNano())
	if err != nil {
		return 0, fmt.Errorf("insert outbox: %w", err)
	}
	return res.LastInsertId()
}

func (s *Store) EnqueueDirect(ctx context.Context, kind string, payload []byte) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	id, err := s.Enqueue(ctx, tx, kind, payload)
	if err != nil {
		_ = tx.Rollback()
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

// NextBatch returns up to limit unshipped rows, oldest first. Read-only;
// the caller marks shipped after a successful upload.
func (s *Store) NextBatch(ctx context.Context, limit int) ([]OutboxRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, app_id, kind, payload, created_at, shipped_at
		 FROM outbox WHERE shipped_at IS NULL ORDER BY id ASC LIMIT ?`,
		limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []OutboxRow
	for rows.Next() {
		var r OutboxRow
		var createdNs int64
		var shippedNs sql.NullInt64
		if err := rows.Scan(&r.ID, &r.AppID, &r.Kind, &r.Payload, &createdNs, &shippedNs); err != nil {
			return nil, err
		}
		r.CreatedAt = time.Unix(0, createdNs).UTC()
		if shippedNs.Valid {
			t := time.Unix(0, shippedNs.Int64).UTC()
			r.ShippedAt = &t
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MarkShipped sets shipped_at on the given rows. Idempotent.
func (s *Store) MarkShipped(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UTC().UnixNano()
	stmt, err := tx.PrepareContext(ctx,
		`UPDATE outbox SET shipped_at = ? WHERE id = ? AND shipped_at IS NULL`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, id := range ids {
		if _, err := stmt.ExecContext(ctx, now, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CountUnshipped is a debug helper.
func (s *Store) CountUnshipped(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM outbox WHERE shipped_at IS NULL`).Scan(&n)
	return n, err
}
