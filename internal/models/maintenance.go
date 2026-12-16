package models

import "time"

type MaintenanceLease struct {
	ID           string    `json:"id"`
	TokenHash    string    `json:"-"`
	OwnerTokenID string    `json:"-"`
	Purpose      string    `json:"purpose"`
	CreatedAt    time.Time `json:"created_at"`
	ExpiresAt    time.Time `json:"expires_at"`
}

type AcquireMaintenanceLeaseRequest struct {
	Purpose    string `json:"purpose"`
	TTLSeconds int    `json:"ttl_seconds"`
}

type AcquireMaintenanceLeaseResponse struct {
	MaintenanceLease
	Token string `json:"token"`
}

type MaintenanceFenceProblem struct {
	Error     string     `json:"error"`
	Code      string     `json:"code"`
	Detail    string     `json:"detail"`
	LeaseID   string     `json:"lease_id,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}
