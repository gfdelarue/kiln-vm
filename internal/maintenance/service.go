package maintenance

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/google/uuid"
	"golang.org/x/sync/semaphore"

	"github.com/gfdelarue/kiln-vm/internal/apierr"
	"github.com/gfdelarue/kiln-vm/internal/auth"
	"github.com/gfdelarue/kiln-vm/internal/models"
	"github.com/gfdelarue/kiln-vm/internal/store"
)

const LeaseHeader = "X-Kiln-Maintenance-Lease"
const exclusive = math.MaxInt64

var ErrActive = errors.New("maintenance lease active")
var ErrInvalid = errors.New("invalid maintenance lease token")

type Service struct {
	db             *store.DB
	gate           *semaphore.Weighted
	now            func() time.Time
	beforeMutation func()
}

func NewService(db *store.DB) *Service {
	return &Service{db: db, gate: semaphore.NewWeighted(exclusive), now: time.Now}
}

func NewServiceWithRecovery(db *store.DB, beforeMutation func()) *Service {
	s := NewService(db)
	s.beforeMutation = beforeMutation
	return s
}

func (s *Service) Acquire(ctx context.Context, owner string, req models.AcquireMaintenanceLeaseRequest) (*models.AcquireMaintenanceLeaseResponse, error) {
	purpose := strings.TrimSpace(req.Purpose)
	if purpose == "" || len(purpose) > 160 || strings.IndexFunc(purpose, unicode.IsControl) >= 0 {
		return nil, &apierr.ValidationError{Field: "purpose", Message: "provide 1 to 160 bytes without control characters"}
	}
	ttl := req.TTLSeconds
	if ttl == 0 {
		ttl = 120
	}
	if ttl < 15 || ttl > 300 {
		return nil, &apierr.ValidationError{Field: "ttl_seconds", Message: "must be between 15 and 300"}
	}
	plain, hash, err := auth.GenerateToken()
	if err != nil {
		return nil, fmt.Errorf("generate lease token: %w", err)
	}
	if err := s.gate.Acquire(ctx, exclusive); err != nil {
		return nil, fmt.Errorf("drain mutations: %w", err)
	}
	defer s.gate.Release(exclusive)
	now := s.now().UTC()
	lease := models.MaintenanceLease{ID: uuid.NewString(), TokenHash: hash, OwnerTokenID: owner, Purpose: purpose, CreatedAt: now, ExpiresAt: now.Add(time.Duration(ttl) * time.Second)}
	created, err := s.db.AcquireMaintenanceLease(ctx, &lease, now)
	if err != nil {
		return nil, fmt.Errorf("acquire lease: %w", err)
	}
	if !created {
		return nil, ErrActive
	}
	return &models.AcquireMaintenanceLeaseResponse{MaintenanceLease: lease, Token: plain}, nil
}

func (s *Service) Release(ctx context.Context, token string) error {
	if err := s.gate.Acquire(ctx, exclusive); err != nil {
		return fmt.Errorf("drain mutations: %w", err)
	}
	defer s.gate.Release(exclusive)
	removed, err := s.db.ReleaseMaintenanceLease(ctx, auth.HashToken(token))
	if err != nil {
		return fmt.Errorf("release lease: %w", err)
	}
	if !removed {
		return ErrInvalid
	}
	return nil
}

type mutationKey struct{}

type mutation struct {
	refs atomic.Int64
	gate *semaphore.Weighted
}

func (m *mutation) done() {
	if m.refs.Add(-1) == 0 {
		m.gate.Release(1)
	}
}

func Go(ctx context.Context, work func()) {
	m, ok := ctx.Value(mutationKey{}).(*mutation)
	if !ok {
		go work()
		return
	}
	m.refs.Add(1)
	go func() {
		defer m.done()
		work()
	}()
}

func (s *Service) Run(ctx context.Context, token string, work func(context.Context)) (*models.MaintenanceLease, error) {
	if err := s.gate.Acquire(ctx, 1); err != nil {
		return nil, fmt.Errorf("wait for maintenance: %w", err)
	}
	m := &mutation{gate: s.gate}
	m.refs.Store(1)
	defer m.done()
	active, err := s.db.ActiveMaintenanceLease(ctx, s.now())
	if err != nil {
		return nil, fmt.Errorf("check maintenance: %w", err)
	}
	if active != nil && subtle.ConstantTimeCompare([]byte(active.TokenHash), []byte(auth.HashToken(token))) != 1 {
		return active, ErrActive
	}
	if s.beforeMutation != nil {
		s.beforeMutation()
	}
	work(context.WithValue(ctx, mutationKey{}, m))
	return nil, nil
}

func (s *Service) RunWhenAvailable(ctx context.Context, work func(context.Context)) {
	for ctx.Err() == nil {
		_, err := s.Run(ctx, "", work)
		if err == nil {
			return
		}
		if !errors.Is(err, ErrActive) && ctx.Err() == nil {
			slog.Error("cannot check maintenance before background work", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}
