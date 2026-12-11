package cli

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

// registrySDK returns the registry SDK over the service's database and
// project SDK, whose runner its jobs go to, built the first time a command
// needs it, so a project command never builds it or repairs publication
// records.
//
// A NEBI_SECRETS_KEY that cannot be used does not fail here. As in the app,
// the actions that need a secret return its error (see
// setup.OpenSecretStore), so a command fails the same way on either path.
func (s *service) registrySDK() (*registry.Service, error) {
	if s.regs != nil {
		return s.regs, nil
	}

	secretStore, _ := setup.OpenSecretStore(s.owner.Dir())

	regs, err := registry.New(registry.Options{DB: s.db, Local: s.sdk, Secrets: secretStore})
	if err != nil {
		return nil, err
	}

	s.regs = regs

	// As boot's recover does at startup. This process holds the owner lock,
	// so a publication left in publishing or unpublishing has no job. A
	// failure is not fatal: the records stay, and the next start tries
	// again.
	if err := regs.RecoverPublications(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: unable to repair the records of interrupted publishes and unpublishes: %v\n", err)
	}

	return regs, nil
}

func (s *service) ListRegistries(ctx context.Context) (api.RegistryList, error) {
	regs, err := s.registrySDK()
	if err != nil {
		return api.RegistryList{}, err
	}

	list, err := regs.ListRegistries(ctx)
	if err != nil {
		return api.RegistryList{}, err
	}

	return apiconv.RegistryList(list, regs.SecretStoreKind()), nil
}

func (s *service) RegistryID(ctx context.Context, name string) (uuid.UUID, error) {
	regs, err := s.registrySDK()
	if err != nil {
		return uuid.Nil, err
	}

	reg, err := regs.RegistryNamed(ctx, name)
	if errors.Is(err, registry.ErrNotFound) {
		return uuid.Nil, notFoundNamed(name)
	}

	if err != nil {
		return uuid.Nil, err
	}

	return reg.ID, nil
}

func (s *service) AddRegistry(ctx context.Context, req registry.AddRegistryRequest) (api.Registry, error) {
	regs, err := s.registrySDK()
	if err != nil {
		return api.Registry{}, err
	}

	reg, err := regs.AddRegistry(ctx, req)
	if err != nil {
		return api.Registry{}, err
	}

	return apiconv.Registry(*reg), nil
}

func (s *service) UpdateRegistry(ctx context.Context, req registry.UpdateRegistryRequest) (api.Registry, error) {
	regs, err := s.registrySDK()
	if err != nil {
		return api.Registry{}, err
	}

	reg, err := regs.UpdateRegistry(ctx, req)
	if err != nil {
		return api.Registry{}, err
	}

	return apiconv.Registry(*reg), nil
}

func (s *service) RemoveRegistry(ctx context.Context, id uuid.UUID) error {
	regs, err := s.registrySDK()
	if err != nil {
		return err
	}

	return regs.RemoveRegistry(ctx, id)
}

func (s *service) CheckRegistry(ctx context.Context, id uuid.UUID) error {
	regs, err := s.registrySDK()
	if err != nil {
		return err
	}

	return regs.CheckRegistry(ctx, id)
}
