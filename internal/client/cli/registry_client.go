package cli

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// ListRegistries calls GET /registries.
func (c *Client) ListRegistries(ctx context.Context) (api.RegistryList, error) {
	var out api.RegistryList
	_, err := c.doJSON(ctx, http.MethodGet, "/registries", nil, &out)
	return out, err
}

// AddRegistry calls POST /registries.
func (c *Client) AddRegistry(ctx context.Context, req api.AddRegistryRequest) (api.Registry, error) {
	var out api.Registry
	_, err := c.doJSON(ctx, http.MethodPost, "/registries", req, &out)
	return out, err
}

// UpdateRegistry calls PATCH /registries/{id}.
func (c *Client) UpdateRegistry(ctx context.Context, id uuid.UUID, req api.UpdateRegistryRequest) (api.Registry, error) {
	var out api.Registry
	_, err := c.doJSON(ctx, http.MethodPatch, "/registries/"+id.String(), req, &out)
	return out, err
}

// RemoveRegistry calls DELETE /registries/{id}.
func (c *Client) RemoveRegistry(ctx context.Context, id uuid.UUID) error {
	_, err := c.doJSON(ctx, http.MethodDelete, "/registries/"+id.String(), nil, nil)
	return err
}

// CheckRegistry calls POST /registries/{id}/check.
func (c *Client) CheckRegistry(ctx context.Context, id uuid.UUID) error {
	_, err := c.doJSON(ctx, http.MethodPost, "/registries/"+id.String()+"/check", nil, nil)
	return err
}
