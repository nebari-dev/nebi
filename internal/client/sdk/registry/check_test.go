package registry

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/secrets"
)

// newCheckService returns a Service whose registries are built by
// newRegistry, and its secret store.
func newCheckService(t *testing.T, newRegistry func(RegistryConfig) (Registry, error)) (*Service, *secrets.MemoryStore) {
	t.Helper()
	e := newTestEnv(t, func(o *Options) { o.NewRegistry = newRegistry })
	return e.svc, e.secrets
}

// TestCheckRegistryGoesThroughTheRegistry checks that CheckRegistry builds
// a Registry from the record and its secret, makes one call to it, Check,
// and returns what that returns.
func TestCheckRegistryGoesThroughTheRegistry(t *testing.T) {
	ctx := context.Background()
	mem := NewMemoryRegistry()
	var built []RegistryConfig
	svc, _ := newCheckService(t, func(cfg RegistryConfig) (Registry, error) {
		built = append(built, cfg)
		return mem, nil
	})

	withSecret, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "private", URL: "http://localhost:5000/team", Username: "bot", Secret: "tok"})
	if err != nil {
		t.Fatalf("AddRegistry: %v", err)
	}
	anonymous, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "public", URL: "ghcr.io"})
	if err != nil {
		t.Fatalf("AddRegistry: %v", err)
	}
	// Adding builds a Registry only to read its Capabilities, which make no
	// request.
	if len(mem.Calls()) != 0 {
		t.Fatalf("adding a registry made %d calls", len(mem.Calls()))
	}
	built = nil

	for _, id := range []uuid.UUID{withSecret.ID, anonymous.ID} {
		if err := svc.CheckRegistry(ctx, id); err != nil {
			t.Fatalf("CheckRegistry: %v", err)
		}
	}
	want := []RegistryConfig{
		{Kind: KindOCI, Host: "localhost:5000", PlainHTTP: true, Username: "bot", Secret: "tok"},
		{Kind: KindOCI, Host: "ghcr.io"},
	}
	for i := range built {
		if len(built[i].Settings) == 0 {
			built[i].Settings = nil // an empty map and no map are both no settings
		}
	}
	if !reflect.DeepEqual(built, want) {
		t.Fatalf("the registries were built from %#v, want %#v", built, want)
	}
	if calls := mem.Calls(); !reflect.DeepEqual(calls, []Call{{Method: "Check"}, {Method: "Check"}}) {
		t.Fatalf("the registry received %+v, want one Check for each CheckRegistry", calls)
	}

	// What Check returns is what CheckRegistry returns.
	errOther := errors.New("something else")
	for _, checkErr := range []error{ErrAuthFailed, ErrUnreachable, context.Canceled, errOther} {
		mem.Fail("Check", fmt.Errorf("%w: detail", checkErr))
		err := svc.CheckRegistry(ctx, withSecret.ID)
		if !errors.Is(err, checkErr) {
			t.Errorf("Check failed with %v: CheckRegistry gave %v", checkErr, err)
		}
		for _, other := range []error{ErrAuthFailed, ErrUnreachable, ErrNotFound, secrets.ErrSecretStore} {
			if other != checkErr && errors.Is(err, other) {
				t.Errorf("Check failed with %v: CheckRegistry also reports %v", checkErr, other)
			}
		}
	}
}

// The registry is not built, and nothing is asked of a store, when the
// record or its secret cannot be read, or when no Registry can be built.
func TestCheckRegistryWithoutARegistry(t *testing.T) {
	ctx := context.Background()
	mem := NewMemoryRegistry()
	built := 0
	var buildErr error
	svc, secretStore := newCheckService(t, func(RegistryConfig) (Registry, error) {
		built++
		if buildErr != nil {
			return nil, buildErr
		}
		return mem, nil
	})
	r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "ghcr.io", Username: "bot", Secret: "tok"})
	if err != nil {
		t.Fatalf("AddRegistry: %v", err)
	}
	built = 0 // AddRegistry builds one to read its Capabilities

	if err := svc.CheckRegistry(ctx, uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Errorf("CheckRegistry of an unknown registry: got %v, want ErrNotFound", err)
	}
	secretStore.FailGet(errBroken)
	if err := svc.CheckRegistry(ctx, r.ID); !errors.Is(err, secrets.ErrSecretStore) {
		t.Errorf("CheckRegistry with a failing secret store: got %v, want secrets.ErrSecretStore", err)
	}
	secretStore.FailGet(fmt.Errorf("%w: damaged (%w)", secrets.ErrSecretStore, secrets.ErrSecretUnreadable))
	if err := svc.CheckRegistry(ctx, r.ID); !errors.Is(err, secrets.ErrSecretStore) {
		t.Errorf("CheckRegistry with a secret that cannot be read: got %v, want secrets.ErrSecretStore", err)
	}
	secretStore.FailGet(nil)
	if built != 0 {
		t.Fatalf("a registry was built %d times without its record and secret", built)
	}

	buildErr = fmt.Errorf("%w: detail", ErrUnknownKind)
	if err := svc.CheckRegistry(ctx, r.ID); !errors.Is(err, ErrUnknownKind) {
		t.Errorf("CheckRegistry when no registry can be built: got %v, want ErrUnknownKind", err)
	}
	if calls := mem.Calls(); len(calls) != 0 {
		t.Fatalf("the registry received %+v", calls)
	}
}

// TestCheckRegistryAgainstARegistry uses the package's NewRegistry, which
// Options.NewRegistry defaults to, against a test OCI registry.
func TestCheckRegistryAgainstARegistry(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := newTestService(t)
	reg := newTestRegistry(t)
	reg.set(func(r *testRegistry) { r.user, r.pass = "bot", "tok" })

	add := func(name, username, secret string) uuid.UUID {
		t.Helper()
		r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: name, URL: "http://" + reg.host, Username: username, Secret: secret})
		if err != nil {
			t.Fatalf("AddRegistry: %v", err)
		}
		return r.ID
	}
	accepted := add("accepted", "bot", "tok")
	refused := add("refused", "bot", "wrong")
	anonymous := add("anonymous", "", "")

	if err := svc.CheckRegistry(ctx, accepted); err != nil {
		t.Errorf("accepted credentials: CheckRegistry: %v", err)
	}
	if err := svc.CheckRegistry(ctx, refused); !errors.Is(err, ErrAuthFailed) {
		t.Errorf("refused credentials: CheckRegistry: got %v, want ErrAuthFailed", err)
	}
	// With no stored credentials it only tells that the registry answers.
	if err := svc.CheckRegistry(ctx, anonymous); err != nil {
		t.Errorf("no credentials: CheckRegistry: %v", err)
	}

	reg.srv.Close()
	for name, id := range map[string]uuid.UUID{"accepted": accepted, "anonymous": anonymous} {
		if err := svc.CheckRegistry(ctx, id); !errors.Is(err, ErrUnreachable) {
			t.Errorf("stopped registry, %s: CheckRegistry: got %v, want ErrUnreachable", name, err)
		}
	}
}
