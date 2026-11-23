// Package services provides business logic for the setup wizard.
package services

import (
	"context"
	"fmt"
	"time"

	"simplelibrary/database"
	"simplelibrary/models"
)

// SetupService handles the logic for onboarding new users through the setup wizard.
type SetupService struct {
	store database.Store
}

// NewSetupService creates a new setup service.
func NewSetupService(store database.Store) *SetupService {
	return &SetupService{store: store}
}

// GetConfig retrieves the current library configuration.
func (s *SetupService) GetConfig(ctx context.Context) (*models.LibraryConfig, error) {
	return s.store.GetLibraryConfig(ctx)
}

// UpdateBasicInfo updates the library name and timezone. Empty values are
// ignored — a partial payload must not blank the existing ones.
func (s *SetupService) UpdateBasicInfo(ctx context.Context, name, timezone string) error {
	cfg, err := s.store.GetLibraryConfig(ctx)
	if err != nil {
		// If config doesn't exist, create a new one
		cfg = &models.LibraryConfig{}
	}

	if name != "" {
		cfg.LibraryName = name
	}
	if timezone != "" {
		cfg.Timezone = timezone
	}
	cfg.UpdatedAt = time.Now()

	return s.store.SaveLibraryConfig(ctx, cfg)
}

// MarkSetupComplete flags the instance as fully configured.
func (s *SetupService) MarkSetupComplete(ctx context.Context) error {
	cfg, err := s.store.GetLibraryConfig(ctx)
	if err != nil {
		return fmt.Errorf("failed to retrieve config: %w", err)
	}

	cfg.SetupComplete = true
	cfg.UpdatedAt = time.Now()

	return s.store.SaveLibraryConfig(ctx, cfg)
}

// ReRunSetup allows an administrator to reset the setup complete flag.
func (s *SetupService) ReRunSetup(ctx context.Context) error {
	cfg, err := s.store.GetLibraryConfig(ctx)
	if err != nil {
		return fmt.Errorf("failed to retrieve config: %w", err)
	}

	cfg.SetupComplete = false
	cfg.UpdatedAt = time.Now()

	return s.store.SaveLibraryConfig(ctx, cfg)
}
