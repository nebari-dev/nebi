package auth

import (
	"errors"
	"testing"
)

func TestEnterpriseGroupClaim(t *testing.T) {
	raw := []byte(`{
        "preferred_username": "fak",
        "groups": ["unrelated"],
        "custom_groups": ["nebi-admin", "nebi-users"]
    }`)

	claims, err := decodeOIDCLoginClaims(raw, "custom_groups")
	if err != nil {
		t.Fatal(err)
	}
	if len(claims.Groups) != 2 || claims.Groups[0] != "nebi-admin" {
		t.Fatalf("unexpected groups: %v", claims.Groups)
	}

	claims, err = decodeOIDCLoginClaims(raw, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(claims.Groups) != 1 || claims.Groups[0] != "unrelated" {
		t.Fatalf("default claim behavior changed: %v", claims.Groups)
	}

	claims, err = decodeOIDCLoginClaims(raw, "missing")
	if err != nil || len(claims.Groups) != 0 {
		t.Fatal("missing claim must not fall back to another claim")
	}

	_, err = decodeOIDCLoginClaims(
		[]byte(`{"custom_groups":"nebi-admin"}`), "custom_groups")
	if err == nil {
		t.Fatal("malformed claim must be rejected")
	}
}

func TestEnterpriseOIDCAdminReconciliation(t *testing.T) {
	db := setupTestDB(t)
	provider := &stubRBACProvider{}

	basic, err := NewBasicAuthenticator(db, testJWTSecret, provider)
	if err != nil {
		t.Fatal(err)
	}

	a := &OIDCAuthenticator{
		db:          db,
		basicAuth:   basic,
		rbac:        provider,
		adminGroups: []string{"nebi-admin"},
	}

	claims := oidcLoginClaims{
		Sub:               "enterprise-fak",
		PreferredUsername: "fak",
		Email:             "fak@example.com",
		Groups:            []string{"nebi-admin", "nebi-users"},
	}

	issuer := "https://issuer.example.com"

	_, err = a.loginWithVerifiedClaims(issuer, claims.Sub, claims)
	if err != nil {
		t.Fatal(err)
	}
	if !provider.madeAdmin {
		t.Fatal("expected administrator grant")
	}

	// Simulate the provider retaining the granted role.
	provider.isAdmin = true

	claims.Groups = []string{"nebi-users"}

	_, err = a.loginWithVerifiedClaims(issuer, claims.Sub, claims)
	if err != nil {
		t.Fatal(err)
	}
	if !provider.revokedAdmin {
		t.Fatal("expected administrator revocation")
	}

	// A failed revocation must prevent session issuance.
	provider.isAdmin = true
	provider.revokeAdminErr = errors.New("revocation failed")

	response, err := a.loginWithVerifiedClaims(issuer, claims.Sub, claims)
	if err == nil || response != nil {
		t.Fatal("issued session despite failed administrator revocation")
	}
}
