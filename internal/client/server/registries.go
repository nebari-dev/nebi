package server

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
)

// targetDetails returns the index of the publish target a
// *registry.TargetError names, so a form can mark the right row. An error
// that is about no one target has no details.
func targetDetails(err error) map[string]any {
	var target *registry.TargetError
	if !errors.As(err, &target) {
		return nil
	}
	return map[string]any{"target": target.Index}
}

// registryID returns the registry ID in the path. An ID that is not a UUID
// names no registry.
func registryID(r *http.Request) (uuid.UUID, error) {
	raw := r.PathValue("id")
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: registry %q", registry.ErrNotFound, raw)
	}
	return id, nil
}

// registryList godoc
//
//	@Summary		List registries
//	@Description	Returns every registry saved on this machine, ordered by name, and where their secrets are kept. A secret is never returned: has_secret tells whether one is stored. With secret_store none, a registry can be added, but not with a secret, until NEBI_SECRETS_KEY is set.
//	@Tags			registries
//	@Produce		json
//	@Security		SessionToken
//	@Success		200	{object}	api.RegistryList
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host"
//	@Failure		409	{object}	api.ErrorResponse	"secret_key_invalid: NEBI_SECRETS_KEY is too short, or is not the key the secrets were written with"
//	@Failure		500	{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Router			/registries [get]
func (s *server) registryList(w http.ResponseWriter, r *http.Request) error {
	regs, err := s.opts.Registries.ListRegistries(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.RegistryList(regs, s.opts.SecretStore.Kind()))
	return nil
}

// registryAdd godoc
//
//	@Summary		Add a registry
//	@Description	Saves a registry and stores its secret, when one is given, in the secret store. The secret is write-only: no response returns it. If the secret cannot be stored, the registry is not saved.
//	@Tags			registries
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			body	body		api.AddRegistryRequest	true	"The new registry"
//	@Success		201		{object}	api.Registry
//	@Failure		400		{object}	api.ErrorResponse	"invalid_body"
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request authenticated by the session cookie from another origin"
//	@Failure		409		{object}	api.ErrorResponse	"name_taken; secret_store_not_configured when a secret is given and there is no OS keyring and no NEBI_SECRETS_KEY; or secret_key_invalid"
//	@Failure		413		{object}	api.ErrorResponse	"body_too_large"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_registry: the name is empty, the URL has no valid host, or the namespace is not a valid repository path"
//	@Failure		500		{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Router			/registries [post]
func (s *server) registryAdd(w http.ResponseWriter, r *http.Request) error {
	var req api.AddRegistryRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	reg, err := s.opts.Registries.AddRegistry(r.Context(), registry.AddRegistryRequest{
		Name: req.Name, URL: req.URL, Namespace: req.Namespace, Username: req.Username, Secret: req.Secret,
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, apiconv.Registry(*reg))
	return nil
}

// registryGet godoc
//
//	@Summary		Get a registry
//	@Description	Returns one registry. Its secret is never returned: has_secret tells whether one is stored.
//	@Tags			registries
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path		string	true	"Registry ID"	format(uuid)
//	@Success		200	{object}	api.Registry
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host"
//	@Failure		404	{object}	api.ErrorResponse	"not_found"
//	@Failure		409	{object}	api.ErrorResponse	"secret_key_invalid"
//	@Failure		500	{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Router			/registries/{id} [get]
func (s *server) registryGet(w http.ResponseWriter, r *http.Request) error {
	id, err := registryID(r)
	if err != nil {
		return err
	}
	reg, err := s.opts.Registries.GetRegistry(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.Registry(*reg))
	return nil
}

// registryUpdate godoc
//
//	@Summary		Update a registry
//	@Description	Changes the fields that are given; a field that is missing or null is left as it is. A missing secret keeps the stored one, and an empty secret deletes it. The host cannot be changed: remove the registry and add it again. A changed namespace only changes the default for later publishes. reset_unpublish sets unpublish back to unknown, so the next unpublish asks the registry again. If the secret store cannot be read or written, nothing is changed.
//	@Tags			registries
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			id		path		string						true	"Registry ID"	format(uuid)
//	@Param			body	body		api.UpdateRegistryRequest	true	"The fields to change"
//	@Success		200		{object}	api.Registry
//	@Failure		400		{object}	api.ErrorResponse	"invalid_body"
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request authenticated by the session cookie from another origin"
//	@Failure		404		{object}	api.ErrorResponse	"not_found"
//	@Failure		409		{object}	api.ErrorResponse	"name_taken; secret_store_not_configured when a secret is given and there is no OS keyring and no NEBI_SECRETS_KEY; or secret_key_invalid"
//	@Failure		413		{object}	api.ErrorResponse	"body_too_large"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_registry: the name is empty or the namespace is not a valid repository path"
//	@Failure		500		{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Router			/registries/{id} [patch]
func (s *server) registryUpdate(w http.ResponseWriter, r *http.Request) error {
	id, err := registryID(r)
	if err != nil {
		return err
	}
	var req api.UpdateRegistryRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	reg, err := s.opts.Registries.UpdateRegistry(r.Context(), registry.UpdateRegistryRequest{
		ID: id, Name: req.Name, Namespace: req.Namespace, Username: req.Username, Secret: req.Secret,
		ResetUnpublish: req.ResetUnpublish,
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.Registry(*reg))
	return nil
}

// registryRemove godoc
//
//	@Summary		Remove a registry
//	@Description	Removes the registry and its stored secret at once. The API does not ask for confirmation. If the secret cannot be deleted, the registry is kept. What was published to the registry stays there.
//	@Tags			registries
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path	string	true	"Registry ID"	format(uuid)
//	@Success		204
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request authenticated by the session cookie from another origin"
//	@Failure		404	{object}	api.ErrorResponse	"not_found"
//	@Failure		409	{object}	api.ErrorResponse	"secret_key_invalid"
//	@Failure		500	{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Router			/registries/{id} [delete]
func (s *server) registryRemove(w http.ResponseWriter, r *http.Request) error {
	id, err := registryID(r)
	if err != nil {
		return err
	}
	if err := s.opts.Registries.RemoveRegistry(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// registryCheck godoc
//
//	@Summary		Check a registry
//	@Description	Makes an authenticated request to the registry with the stored credentials. A 204 means the registry was reached and accepted them; with no stored secret it only means the registry answers. It does not prove that the credentials may push to the namespace. A registry that refuses the credentials is a 409 registry_auth_failed, not a 401, which would mean the session token is bad.
//	@Tags			registries
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path	string	true	"Registry ID"	format(uuid)
//	@Success		204
//	@Failure		401	{object}	api.ErrorResponse	"unauthorized: the session token, never the registry's credentials"
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request authenticated by the session cookie from another origin"
//	@Failure		404	{object}	api.ErrorResponse	"not_found"
//	@Failure		409	{object}	api.ErrorResponse	"registry_auth_failed when the registry refused the credentials, or secret_key_invalid"
//	@Failure		500	{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Failure		502	{object}	api.ErrorResponse	"registry_unreachable"
//	@Router			/registries/{id}/check [post]
func (s *server) registryCheck(w http.ResponseWriter, r *http.Request) error {
	id, err := registryID(r)
	if err != nil {
		return err
	}
	if err := s.opts.Registries.CheckRegistry(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
