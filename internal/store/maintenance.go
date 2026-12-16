package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/gfdelarue/kiln-vm/internal/models"
)

func (db *DB) AcquireMaintenanceLease(ctx context.Context, lease *models.MaintenanceLease, now time.Time) (bool, error) {
	result, err := db.ExecContext(ctx, `
        INSERT INTO maintenance_lease (slot,id,token_hash,owner_token_id,purpose,created_at,expires_at)
        VALUES (1,?,?,?,?,?,?)
        ON CONFLICT(slot) DO UPDATE SET
          id=excluded.id,token_hash=excluded.token_hash,owner_token_id=excluded.owner_token_id,
          purpose=excluded.purpose,created_at=excluded.created_at,expires_at=excluded.expires_at
        WHERE maintenance_lease.expires_at <= ?`,
		lease.ID, lease.TokenHash, lease.OwnerTokenID, lease.Purpose, lease.CreatedAt.UnixNano(), lease.ExpiresAt.UnixNano(), now.UnixNano())
	if err != nil {
		return false, fmt.Errorf("acquire maintenance lease: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("check lease acquisition: %w", err)
	}
	return n == 1, nil
}

func (db *DB) ActiveMaintenanceLease(ctx context.Context, now time.Time) (*models.MaintenanceLease, error) {
	var lease models.MaintenanceLease
	var created, expires int64
	err := db.QueryRowContext(ctx, `SELECT id,token_hash,owner_token_id,purpose,created_at,expires_at FROM maintenance_lease
        WHERE slot=1 AND expires_at>?`, now.UnixNano()).Scan(&lease.ID, &lease.TokenHash, &lease.OwnerTokenID, &lease.Purpose, &created, &expires)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read maintenance lease: %w", err)
	}
	lease.CreatedAt = time.Unix(0, created).UTC()
	lease.ExpiresAt = time.Unix(0, expires).UTC()
	return &lease, nil
}

func (db *DB) ReleaseMaintenanceLease(ctx context.Context, hash string) (bool, error) {
	result, err := db.ExecContext(ctx, `DELETE FROM maintenance_lease WHERE slot=1 AND token_hash=?`, hash)
	if err != nil {
		return false, fmt.Errorf("release maintenance lease: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("check lease release: %w", err)
	}
	return n == 1, nil
}
