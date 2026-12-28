package seeder

import (
	"slices"
	"sync"

	"github.com/gradii/framework/contracts/database/seeder"
	"github.com/gradii/framework/support/color"
)

var _ seeder.Facade = (*SeederFacade)(nil)

type SeederFacade struct {
	mu      sync.RWMutex
	Seeders []seeder.Seeder
	Called  []string
}

func NewSeederFacade() *SeederFacade {
	return &SeederFacade{}
}

func (s *SeederFacade) Register(seeders []seeder.Seeder) {
	s.mu.Lock()
	defer s.mu.Unlock()

	existingSignatures := make(map[string]bool, len(s.Seeders)+len(seeders))
	for _, existing := range s.Seeders {
		existingSignatures[existing.Signature()] = true
	}

	for _, seeder := range seeders {
		signature := seeder.Signature()

		if existingSignatures[signature] {
			color.Errorf("Duplicate seeder signature: %s in %T\n", signature, seeder)
		} else {
			existingSignatures[signature] = true
			s.Seeders = append(s.Seeders, seeder)
		}
	}
}

// ResetCalled clears the tracked CallOnce history after a top-level seeding run finishes.
func (s *SeederFacade) ResetCalled() {
	s.mu.Lock()
	s.Called = nil
	s.mu.Unlock()
}

func (s *SeederFacade) GetSeeder(name string) seeder.Seeder {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, item := range s.Seeders {
		if item.Signature() == name {
			return item
		}
	}

	return nil
}

func (s *SeederFacade) GetSeeders() []seeder.Seeder {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return slices.Clone(s.Seeders)
}

// Call executes the specified seeder(s).
func (s *SeederFacade) Call(seeders []seeder.Seeder) error {
	for _, seeder := range seeders {
		signature := seeder.Signature()

		if err := seeder.Run(); err != nil {
			return err
		}

		s.mu.Lock()
		if !slices.Contains(s.Called, signature) {
			s.Called = append(s.Called, signature)
		}
		s.mu.Unlock()
	}
	return nil
}

// CallOnce executes the specified seeder(s) only if they haven't been executed before.
func (s *SeederFacade) CallOnce(seeders []seeder.Seeder) error {
	for _, item := range seeders {
		signature := item.Signature()

		s.mu.Lock()
		if slices.Contains(s.Called, signature) {
			s.mu.Unlock()
			continue
		}
		s.Called = append(s.Called, signature)
		s.mu.Unlock()

		if err := item.Run(); err != nil {
			s.mu.Lock()
			if idx := slices.Index(s.Called, signature); idx >= 0 {
				s.Called = slices.Delete(s.Called, idx, idx+1)
			}
			s.mu.Unlock()
			return err
		}
	}
	return nil
}
