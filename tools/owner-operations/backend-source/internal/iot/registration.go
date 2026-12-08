package iot

import (
	"context"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/clock"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/database"
)

// NewRegistration enables authenticated Admin device management only. It does
// not expose image ingress or inject a fake recognition processor.
func NewRegistration(db *database.DB, clk clock.Clock) (*Service, error) {
	if db == nil || clk == nil {
		return nil, fail("IOT_UNAVAILABLE", 503)
	}
	return &Service{db: db, clk: clk, entries: map[string]*entry{}, rates: map[string]bucket{}, ips: map[string]bucket{}, slot: make(chan struct{}, 1)}, nil
}
func (s *Service) registrationDisabled(context.Context) error {
	if s.processor == nil {
		return fail("PILOT_DISABLED", 503)
	}
	return nil
}
