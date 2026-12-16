package store

import (
	"context"
	"testing"
	"time"

	"github.com/gfdelarue/kiln-vm/internal/models"
)

func TestMaintenanceLeaseSingletonPersistsAndExpires(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	now := time.Date(2026, 7, 21, 12, 0, 0, 0, time.UTC)
	owner := &models.Token{
		ID:        "owner-token",
		Name:      "owner",
		Hash:      "owner-hash",
		CreatedAt: now,
	}
	if err := db.CreateToken(owner); err != nil {
		t.Fatalf("create owner token: %v", err)
	}
	first := &models.MaintenanceLease{
		ID:           "lease-1",
		TokenHash:    "lease-hash-1",
		OwnerTokenID: owner.ID,
		Purpose:      "restart acceptance",
		CreatedAt:    now,
		ExpiresAt:    now.Add(time.Minute),
	}
	created, err := db.AcquireMaintenanceLease(ctx, first, now)
	if err != nil || !created {
		t.Fatalf("acquire first lease = created:%t error:%v", created, err)
	}
	created, err = db.AcquireMaintenanceLease(ctx, &models.MaintenanceLease{
		ID:           "lease-2",
		TokenHash:    "lease-hash-2",
		OwnerTokenID: owner.ID,
		Purpose:      "competing restart",
		CreatedAt:    now,
		ExpiresAt:    now.Add(time.Minute),
	}, now)
	if err != nil || created {
		t.Fatalf("acquire competing lease = created:%t error:%v, want occupied without error", created, err)
	}

	active, err := db.ActiveMaintenanceLease(ctx, now.Add(30*time.Second))
	if err != nil {
		t.Fatalf("read active lease: %v", err)
	}
	if active == nil || active.ID != first.ID || active.TokenHash != first.TokenHash {
		t.Fatalf("active lease = %+v, want first lease", active)
	}
	if err := db.DeleteToken(owner.ID); err != nil {
		t.Fatalf("delete owner token: %v", err)
	}
	active, err = db.ActiveMaintenanceLease(ctx, now.Add(30*time.Second))
	if err != nil {
		t.Fatalf("read active lease after owner revocation: %v", err)
	}
	if active == nil || active.ID != first.ID || active.TokenHash != first.TokenHash || active.OwnerTokenID != owner.ID {
		t.Fatalf("active lease after owner revocation = %+v, want unchanged first lease", active)
	}
	active, err = db.ActiveMaintenanceLease(ctx, now.Add(time.Minute))
	if err != nil || active != nil {
		t.Fatalf("expired active lease = %+v error:%v, want nil", active, err)
	}

	second := &models.MaintenanceLease{
		ID:           "lease-2",
		TokenHash:    "lease-hash-2",
		OwnerTokenID: owner.ID,
		Purpose:      "replacement restart",
		CreatedAt:    now.Add(time.Minute),
		ExpiresAt:    now.Add(2 * time.Minute),
	}
	created, err = db.AcquireMaintenanceLease(ctx, second, now.Add(time.Minute))
	if err != nil || !created {
		t.Fatalf("replace expired lease = created:%t error:%v", created, err)
	}
	if released, err := db.ReleaseMaintenanceLease(ctx, first.TokenHash); err != nil || released {
		t.Fatalf("release with stale token = released:%t error:%v", released, err)
	}
	if released, err := db.ReleaseMaintenanceLease(ctx, second.TokenHash); err != nil || !released {
		t.Fatalf("release current lease = released:%t error:%v", released, err)
	}
}
