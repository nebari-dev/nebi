package api

import (
	"context"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// GetAuthConfig says how a client authenticates: with a dummy token it
// makes itself, or with a token from the identity provider it names.
func (h *handlers) GetAuthConfig(context.Context, apigen.GetAuthConfigRequestObject) (apigen.GetAuthConfigResponseObject, error) {
	if h.auth.Type == AuthDummy {
		return apigen.GetAuthConfig200JSONResponse{Type: apigen.AuthTypeDummy}, nil
	}
	return apigen.GetAuthConfig200JSONResponse{
		Type:      apigen.AuthTypeOIDC,
		IssuerURL: h.auth.IssuerURL,
		ClientID:  h.auth.ClientID,
		Scopes:    h.auth.Scopes,
	}, nil
}

// GetCurrentUser returns the caller, the only response that holds an
// email.
func (h *handlers) GetCurrentUser(ctx context.Context, _ apigen.GetCurrentUserRequestObject) (apigen.GetCurrentUserResponseObject, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	u := caller.User
	return apigen.GetCurrentUser200JSONResponse{
		ID:        u.ID.String(),
		Username:  u.Username,
		Email:     u.Email,
		AvatarURL: u.AvatarURL,
		Admin:     caller.Admin,
	}, nil
}
