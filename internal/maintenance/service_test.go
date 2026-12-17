package maintenance

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gfdelarue/kiln-vm/internal/apierr"
	"github.com/gfdelarue/kiln-vm/internal/models"
	"github.com/gfdelarue/kiln-vm/internal/store"
)

func testService(t *testing.T) *Service {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return NewService(db)
}

func TestAcquireHonorsCancellationDuringMutation(t *testing.T) {
	s := testService(t)
	req := models.AcquireMaintenanceLeaseRequest{Purpose: "restart"}
	_, err := s.Run(t.Context(), "", func(ctx context.Context) {
		wait, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		if _, err := s.Acquire(wait, "owner", req); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("acquire during mutation: %v", err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := s.Acquire(t.Context(), "owner", req)
	if err != nil {
		t.Fatal(err)
	}
	if lease.ExpiresAt.Sub(lease.CreatedAt) != 2*time.Minute {
		t.Fatal("incorrect default TTL")
	}
	_, err = s.Run(t.Context(), lease.Token, func(ctx context.Context) {
		wait, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		if err := s.Release(wait, lease.Token); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("release during holder mutation: %v", err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Release(t.Context(), lease.Token); err != nil {
		t.Fatal(err)
	}
}

func TestMaintenanceExpiryResumesBackgroundWork(t *testing.T) {
	s := testService(t)
	now := time.Date(2026, 1, 1, 12, 0, 0, 800000000, time.UTC)
	s.now = func() time.Time { return now }
	lease, err := s.Acquire(t.Context(), "owner", models.AcquireMaintenanceLeaseRequest{Purpose: "update", TTLSeconds: 15})
	if err != nil {
		t.Fatal(err)
	}
	now = lease.ExpiresAt.Add(-time.Nanosecond)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	s.RunWhenAvailable(ctx, func(context.Context) { t.Error("background mutation entered early") })
	now = lease.ExpiresAt
	ran := false
	s.RunWhenAvailable(t.Context(), func(context.Context) { ran = true })
	if !ran {
		t.Fatal("background work did not resume")
	}
}

func TestLeaseRejectsInvalidPurposeAndTTL(t *testing.T) {
	s := testService(t)
	for _, req := range []models.AcquireMaintenanceLeaseRequest{
		{Purpose: " "}, {Purpose: "a\nb"}, {Purpose: "x", TTLSeconds: 14}, {Purpose: "x", TTLSeconds: 301}, {Purpose: "x", TTLSeconds: 1 << 55},
	} {
		if _, err := s.Acquire(t.Context(), "owner", req); !errors.Is(err, apierr.ErrValidation) {
			t.Errorf("request %+v: %v", req, err)
		}
	}
}
