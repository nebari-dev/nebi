package registry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"gorm.io/gorm"
)

// JobRunner is what the service needs of the job runner
// (internal/client/jobs). *jobs.Memory implements it. It must be the runner
// Local submits to, so that a busy check sees every job of a project.
type JobRunner interface {
	// Submit adds run as a job of the given type for the project.
	Submit(ctx context.Context, projectID uuid.UUID, typ jobs.Type, run jobs.Func) (*jobs.Job, error)
	// ProjectJobs returns the project's jobs the runner still keeps, oldest
	// first.
	ProjectJobs(ctx context.Context, projectID uuid.UUID) ([]jobs.Job, error)
}

// Options configures a Service. DB, Secrets, Jobs and Local are required.
type Options struct {
	DB *gorm.DB
	// Jobs runs the publish, unpublish and import jobs.
	Jobs JobRunner
	// Local is the project SDK over the same database. Publish reads a
	// version's files through it, and import creates its project through
	// it. sdk/local does not import this package.
	Local *local.Service
	// Secrets keeps registry passwords and tokens. The composition roots
	// read NEBI_SECRETS_KEY and pass OpenSecretStore's result; tests pass
	// an in-memory one.
	Secrets SecretStore
	// NewRegistry builds the Registry for a saved registry. Nil means the
	// package's NewRegistry. Tests pass one that returns the in-memory
	// registry.
	NewRegistry func(RegistryConfig) (Registry, error)
}

// Service is the registry SDK.
type Service struct {
	db          *gorm.DB
	jobs        JobRunner
	local       *local.Service
	secrets     SecretStore
	newRegistry func(RegistryConfig) (Registry, error)

	// mu serializes the operations that write registries, so the checks
	// they make and the writes those checks guard cannot interleave.
	mu sync.Mutex
}

// New returns a Service. Its tables must exist; see Migrate.
func New(opts Options) (*Service, error) {
	switch {
	case opts.DB == nil:
		return nil, errors.New("registry: Options.DB is required")
	case opts.Secrets == nil:
		return nil, errors.New("registry: Options.Secrets is required")
	case opts.Jobs == nil:
		return nil, errors.New("registry: Options.Jobs is required")
	case opts.Local == nil:
		return nil, errors.New("registry: Options.Local is required")
	}
	newRegistry := opts.NewRegistry
	if newRegistry == nil {
		newRegistry = NewRegistry
	}
	return &Service{db: opts.DB, jobs: opts.Jobs, local: opts.Local, secrets: opts.Secrets, newRegistry: newRegistry}, nil
}

// AddRegistryRequest describes a registry to add.
type AddRegistryRequest struct {
	Name string
	// URL is a host with an optional scheme and path: "ghcr.io",
	// "https://quay.io/nebari" or "http://localhost:5000".
	URL string
	// Namespace overrides the path in URL when both are given.
	Namespace string
	Username  string
	// Secret is the password or token. Empty stores none.
	Secret string
}

// UpdateRegistryRequest changes the fields that are not nil. A registry's
// host and PlainHTTP cannot be changed: remove it and add it again.
type UpdateRegistryRequest struct {
	ID        uuid.UUID
	Name      *string
	Namespace *string
	Username  *string
	// Secret: nil leaves the stored secret alone, "" deletes it.
	Secret *string
	// ResetUnpublish sets RegistryRecord.Unpublish back to unknown, for a
	// registry whose settings changed since an unpublish settled it.
	ResetUnpublish bool
}

// String masks Secret, so a request can be printed or logged. A pointer to
// a request uses it too. URL is masked when it has an '@' or a '?', the
// places a pasted URL carries a token (https://user:token@host, ?token=).
//
// Only the request itself and a pointer to it are masked, by fmt and by
// log/slog. Encoding a request as JSON is not, and that is also what
// slog's JSON handler does to a request inside a slice, a map or another
// struct.
func (r AddRegistryRequest) String() string {
	if r.Secret != "" {
		r.Secret = "***"
	}
	if strings.ContainsAny(r.URL, "@?") {
		r.URL = "***"
	}
	type plain AddRegistryRequest // no String method, so no loop
	return fmt.Sprintf("%+v", plain(r))
}

// GoString masks Secret for %#v.
func (r AddRegistryRequest) GoString() string { return r.String() }

// LogValue masks Secret for log/slog.
func (r AddRegistryRequest) LogValue() slog.Value { return slog.StringValue(r.String()) }

// String masks Secret, so a request can be printed or logged. A pointer to
// a request uses it too. It shows the fields that are set, and whether
// Secret is left alone (<nil>), deleted ("") or set ("***"). The limits are
// those of AddRegistryRequest.String.
func (r UpdateRegistryRequest) String() string {
	show := func(p *string) string {
		if p == nil {
			return "<nil>"
		}
		return strconv.Quote(*p)
	}
	secret := r.Secret
	if secret != nil && *secret != "" {
		masked := "***"
		secret = &masked
	}
	return fmt.Sprintf("{ID:%s Name:%s Namespace:%s Username:%s Secret:%s ResetUnpublish:%t}",
		r.ID, show(r.Name), show(r.Namespace), show(r.Username), show(secret), r.ResetUnpublish)
}

// GoString masks Secret for %#v.
func (r UpdateRegistryRequest) GoString() string { return r.String() }

// LogValue masks Secret for log/slog.
func (r UpdateRegistryRequest) LogValue() slog.Value { return slog.StringValue(r.String()) }

// namespacePattern is the OCI distribution spec's rule for a repository
// path: components of lowercase letters and digits, in runs separated by
// one '.', one '_', two '_' or any number of '-', joined by '/'.
var namespacePattern = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)*$`)

func validateName(name string) error {
	if name == "" {
		return fmt.Errorf("%w: the name is empty", ErrInvalidRegistry)
	}
	return nil
}

func validateNamespace(namespace string) error {
	if namespace != "" && !namespacePattern.MatchString(namespace) {
		// The namespace is not quoted: one taken from a URL path can carry
		// a token, as in ghcr.io/org?token=...
		return fmt.Errorf("%w: the namespace is not a valid repository path: use lowercase letters and digits, separated by '.', '_', '__' or '-', with '/' between components", ErrInvalidRegistry)
	}
	return nil
}

// splitURL splits a registry URL into its host, the path after the host and
// whether it uses plain HTTP. The rules are those of the old stack's
// oci.ParseRegistryURLFull, copied here because this package does not use
// internal/oci: only an explicit http:// means plain HTTP, an https://
// prefix or no scheme means HTTPS, one trailing '/' is dropped, and what
// follows the first '/' is the path.
func splitURL(rawURL string) (host, path string, plainHTTP bool) {
	rest, plainHTTP := strings.CutPrefix(rawURL, "http://")
	if !plainHTTP {
		rest = strings.TrimPrefix(rest, "https://")
	}
	host, path, _ = strings.Cut(strings.TrimSuffix(rest, "/"), "/")
	return host, path, plainHTTP
}

// parseURL splits a registry URL into its host, namespace and whether it
// uses plain HTTP, and checks the host.
func parseURL(rawURL string) (host, namespace string, plainHTTP bool, err error) {
	host, namespace, plainHTTP = splitURL(rawURL)
	if host == "" {
		return "", "", false, fmt.Errorf("%w: the URL has no host", ErrInvalidRegistry)
	}
	// The host is not quoted: a URL such as https://user:token@host would
	// put the token in the message.
	if !validHost(host) {
		return "", "", false, fmt.Errorf("%w: the URL's host is not a valid registry host", ErrInvalidRegistry)
	}
	return host, namespace, plainHTTP, nil
}

// checkNameFree returns ErrNameTaken when a registry other than excludeID
// has the name.
func checkNameFree(db *gorm.DB, name string, excludeID uuid.UUID) error {
	var count int64
	if err := db.Model(&RegistryRecord{}).Where("name = ? AND id <> ?", name, excludeID).Count(&count).Error; err != nil {
		return fmt.Errorf("checking registry name: %w", err)
	}
	if count > 0 {
		return fmt.Errorf("%w: %q", ErrNameTaken, name)
	}
	return nil
}

// writeError wraps an error from writing a registry row. A unique-index
// violation on the name, from a write that raced with another process using
// the same database after checkNameFree, becomes ErrNameTaken.
func writeError(action, name string, err error) error {
	if strings.Contains(err.Error(), "UNIQUE constraint failed: client_registries.name") {
		return fmt.Errorf("%w: %q", ErrNameTaken, name)
	}
	return fmt.Errorf("%s: %w", action, err)
}

// secretStoreError wraps an error from the secret store. It names the
// registry, never the secret. ErrNoSecretStore and ErrSecretKey are not
// failures of a store to read or write, so they are not also made
// ErrSecretStore.
func secretStoreError(action string, registryID uuid.UUID, err error) error {
	if errors.Is(err, ErrNoSecretStore) || errors.Is(err, ErrSecretKey) {
		return fmt.Errorf("%s the secret of registry %s: %w", action, registryID, err)
	}
	return fmt.Errorf("%w: %s the secret of registry %s: %w", ErrSecretStore, action, registryID, err)
}

// putSecret stores secret for the registry, or deletes the stored one when
// secret is empty.
func (s *Service) putSecret(registryID uuid.UUID, secret string) error {
	if secret == "" {
		if err := s.secrets.Delete(registryID); err != nil {
			return secretStoreError("deleting", registryID, err)
		}
		return nil
	}
	if err := s.secrets.Set(registryID, secret); err != nil {
		return secretStoreError("storing", registryID, err)
	}
	return nil
}

// restoreSecret puts back the registry's previous secret ("" for none)
// after the row write that followed a secret change failed with err. A
// failure to put it back is joined to err, so the caller sees
// ErrSecretStore too.
func (s *Service) restoreSecret(err error, registryID uuid.UUID, prev string) error {
	if restoreErr := s.putSecret(registryID, prev); restoreErr != nil {
		return errors.Join(err, restoreErr)
	}
	return err
}

// AddRegistry adds a registry and stores its secret. If the secret cannot
// be stored, the registry is not kept and the store's error is returned:
// ErrSecretStore, ErrNoSecretStore or ErrSecretKey.
func (s *Service) AddRegistry(ctx context.Context, req AddRegistryRequest) (*RegistrySummary, error) {
	name := strings.TrimSpace(req.Name)
	if err := validateName(name); err != nil {
		return nil, err
	}
	host, namespace, plainHTTP, err := parseURL(req.URL)
	if err != nil {
		return nil, err
	}
	if req.Namespace != "" {
		namespace = req.Namespace
	}
	if err := validateNamespace(namespace); err != nil {
		return nil, err
	}
	reg := RegistryRecord{
		ID:        uuid.New(),
		Name:      name,
		Kind:      KindOCI,
		Host:      host,
		PlainHTTP: plainHTTP,
		Namespace: namespace,
		Username:  req.Username,
	}
	// Whether the registry deletes is known without asking it only for the
	// hosts in the implementation's table; any other starts unknown, and
	// the first unpublish settles it.
	impl, err := s.newRegistry(registryConfig(&reg, req.Secret))
	if err != nil {
		return nil, err
	}
	reg.Unpublish = knownSupport(impl.Capabilities().Delete)

	s.mu.Lock()
	defer s.mu.Unlock()
	db := s.db.WithContext(ctx)
	if err := checkNameFree(db, name, reg.ID); err != nil {
		return nil, err
	}
	// The secret store is called outside any database transaction, so the
	// client database is not locked while it waits, for example for the
	// user to unlock the keyring. The secret is stored first and deleted
	// again if the row cannot be written.
	if req.Secret != "" {
		if err := s.putSecret(reg.ID, req.Secret); err != nil {
			return nil, err
		}
	}
	if err := db.Create(&reg).Error; err != nil {
		err = writeError("adding registry", name, err)
		if req.Secret != "" {
			err = s.restoreSecret(err, reg.ID, "")
		}
		return nil, err
	}
	return &RegistrySummary{RegistryRecord: reg, HasSecret: req.Secret != ""}, nil
}

// ListRegistries returns every registry, ordered by name. A registry whose
// stored secret cannot be read is listed with HasSecret false.
func (s *Service) ListRegistries(ctx context.Context) ([]RegistrySummary, error) {
	var regs []RegistryRecord
	if err := s.db.WithContext(ctx).Order("name").Order("id").Find(&regs).Error; err != nil {
		return nil, fmt.Errorf("listing registries: %w", err)
	}
	out := make([]RegistrySummary, 0, len(regs))
	for _, reg := range regs {
		summary, err := s.summarize(reg)
		if err != nil {
			return nil, err
		}
		out = append(out, *summary)
	}
	return out, nil
}

// RegistryNamed returns the registry called name. Unlike ListRegistries and
// GetRegistry it does not read the secret store, so naming a registry
// neither opens the store nor fails when NEBI_SECRETS_KEY can't be used. A
// name no registry has is ErrNotFound.
func (s *Service) RegistryNamed(ctx context.Context, name string) (*RegistryRecord, error) {
	var reg RegistryRecord
	if err := s.db.WithContext(ctx).First(&reg, "name = ?", name).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, name)
		}
		return nil, fmt.Errorf("reading registry: %w", err)
	}
	return &reg, nil
}

// GetRegistry returns the registry with the given ID. As in
// ListRegistries, a stored secret that cannot be read shows as none.
func (s *Service) GetRegistry(ctx context.Context, id uuid.UUID) (*RegistrySummary, error) {
	reg, err := getRegistry(s.db.WithContext(ctx), id)
	if err != nil {
		return nil, err
	}
	return s.summarize(*reg)
}

// UpdateRegistry changes a registry's name, namespace, username or
// secret, and can set its Unpublish value back to unknown. A changed namespace only changes the default for later
// publishes. If the secret store cannot be read or written, nothing is
// changed and the store's error is returned, as in AddRegistry.
//
// One case is let through: when the stored secret of this registry cannot
// be read because its entry in the store is damaged, an update that sets a
// new secret writes over it. Any other update of that registry still
// fails, and so does every update when NEBI_SECRETS_KEY is the wrong key.
func (s *Service) UpdateRegistry(ctx context.Context, req UpdateRegistryRequest) (*RegistrySummary, error) {
	var name string
	if req.Name != nil {
		name = strings.TrimSpace(*req.Name)
		if err := validateName(name); err != nil {
			return nil, err
		}
	}
	if req.Namespace != nil {
		if err := validateNamespace(*req.Namespace); err != nil {
			return nil, err
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	db := s.db.WithContext(ctx)
	reg, err := getRegistry(db, req.ID)
	if err != nil {
		return nil, err
	}
	if req.Name != nil {
		if err := checkNameFree(db, name, reg.ID); err != nil {
			return nil, err
		}
		reg.Name = name
	}
	if req.Namespace != nil {
		reg.Namespace = *req.Namespace
	}
	if req.Username != nil {
		reg.Username = *req.Username
	}
	if req.ResetUnpublish {
		reg.Unpublish = Unknown
	}
	// As in AddRegistry, the secret is written before the row, and put
	// back if the row cannot be written.
	prevSecret, err := s.secret(reg.ID)
	if err != nil {
		// A stored secret that cannot be read may be written over with a
		// new one, and only that. It cannot be put back, so if the row
		// cannot be written the registry is left with no secret.
		settingNew := req.Secret != nil && *req.Secret != ""
		if !entryUnreadable(err) || !settingNew {
			return nil, err
		}
		prevSecret, err = "", nil
	}
	hasSecret := prevSecret != ""
	if req.Secret != nil {
		if err := s.putSecret(reg.ID, *req.Secret); err != nil {
			return nil, err
		}
		hasSecret = *req.Secret != ""
	}
	reg.UpdatedAt = db.NowFunc()
	updates := map[string]any{
		"name":       reg.Name,
		"namespace":  reg.Namespace,
		"username":   reg.Username,
		"updated_at": reg.UpdatedAt,
	}
	// Unpublish is written only when it is reset: an unpublish job sets it
	// without the service's lock, and a value read above may be stale.
	if req.ResetUnpublish {
		updates["unpublish"] = Unknown
	}
	res := db.Model(&RegistryRecord{}).Where("id = ?", reg.ID).Updates(updates)
	restoreTo := prevSecret
	switch {
	case res.Error != nil:
		err = writeError("updating registry", reg.Name, res.Error)
	case res.RowsAffected == 0:
		// Another process removed the registry, and with it its secret,
		// after it was read.
		err = fmt.Errorf("%w: %s", ErrNotFound, reg.ID)
		restoreTo = ""
	}
	if err != nil {
		if req.Secret != nil {
			err = s.restoreSecret(err, reg.ID, restoreTo)
		}
		return nil, err
	}
	return &RegistrySummary{RegistryRecord: *reg, HasSecret: hasSecret}, nil
}

// RemoveRegistry deletes a registry and its secret. If the secret cannot
// be deleted, the registry is kept and the store's error is returned, as in
// AddRegistry. Its publications are kept with RegistryID nil: what was
// published stays in the registry, and the rows still say where.
//
// A registry whose stored secret cannot be read, because its entry in the
// store is damaged, is removed all the same, with that entry. With the
// wrong NEBI_SECRETS_KEY nothing is removed.
//
// The secret is deleted from the store in use. One saved while
// NEBI_SECRETS_KEY was set differently is in the other store and stays
// there; see OpenSecretStore.
func (s *Service) RemoveRegistry(ctx context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	db := s.db.WithContext(ctx)
	if _, err := getRegistry(db, id); err != nil {
		return err
	}
	// As in AddRegistry, the secret is deleted before the row, and put
	// back if the row cannot be deleted. A stored secret that cannot be
	// read is deleted all the same, and cannot be put back.
	prevSecret, err := s.secret(id)
	if err != nil && !entryUnreadable(err) {
		return err
	}
	if err := s.putSecret(id, ""); err != nil {
		return err
	}
	// The registry's publications are kept, with no registry, so the
	// Published badge still shows where each version went. Their reference
	// is copied on the row, so they read the same without the registry.
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&Publication{}).Where("registry_id = ?", id).Update("registry_id", nil).Error; err != nil {
			return fmt.Errorf("detaching the registry's publications: %w", err)
		}
		return tx.Delete(&RegistryRecord{}, "id = ?", id).Error
	})
	if err != nil {
		err = fmt.Errorf("removing registry: %w", err)
		if prevSecret != "" {
			err = s.restoreSecret(err, id, prevSecret)
		}
		return err
	}
	return nil
}

// CheckRegistry tells whether the registry is reachable and accepts the
// stored credentials. It builds a Registry from the record and its secret
// and calls Check, the only call it makes to the store. For OCI that is an
// authenticated request to the /v2/ endpoint.
//
// It returns what Check returns: nil, ErrAuthFailed when the registry
// refused the credentials, or ErrUnreachable when it could not be reached
// or did not answer as a registry. With no stored credentials a nil result
// only tells that the registry answers. A nil result does not prove that
// the credentials may push to the namespace.
//
// The secret itself is needed, so a stored secret that cannot be read is
// an error here, as is a wrong NEBI_SECRETS_KEY.
func (s *Service) CheckRegistry(ctx context.Context, id uuid.UUID) error {
	_, reg, err := s.openRegistry(ctx, id)
	if err != nil {
		return err
	}
	return reg.Check(ctx)
}

// knownSupport returns s when it is one of the three Support values, and
// Unknown otherwise, so a value no caller expects is never stored.
func knownSupport(s Support) Support {
	switch s {
	case Supported, Unsupported:
		return s
	default:
		return Unknown
	}
}

// openRegistry returns a saved registry and a Registry built from it and
// its secret.
func (s *Service) openRegistry(ctx context.Context, id uuid.UUID) (*RegistryRecord, Registry, error) {
	rec, err := getRegistry(s.db.WithContext(ctx), id)
	if err != nil {
		return nil, nil, err
	}
	secret, err := s.secret(id)
	if err != nil {
		return nil, nil, err
	}
	reg, err := s.newRegistry(registryConfig(rec, secret))
	if err != nil {
		return nil, nil, err
	}
	return rec, reg, nil
}

// registryConfig is what a Registry needs to connect to a saved registry.
func registryConfig(rec *RegistryRecord, secret string) RegistryConfig {
	return RegistryConfig{
		Kind:      rec.Kind,
		Host:      rec.Host,
		PlainHTTP: rec.PlainHTTP,
		Username:  rec.Username,
		Secret:    secret,
		Settings:  rec.Settings,
	}
}

func getRegistry(db *gorm.DB, id uuid.UUID) (*RegistryRecord, error) {
	var reg RegistryRecord
	if err := db.First(&reg, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		return nil, fmt.Errorf("reading registry: %w", err)
	}
	return &reg, nil
}

// secret returns the registry's stored secret, or "" when none is stored.
func (s *Service) secret(id uuid.UUID) (string, error) {
	secret, err := s.secrets.Get(id)
	if errors.Is(err, ErrNoSecret) {
		return "", nil
	}
	if err != nil {
		return "", secretStoreError("reading", id, err)
	}
	return secret, nil
}

// entryUnreadable reports whether err, from secret, means that the store
// works but the one secret it holds for the registry cannot be read. A
// wrong key is never that, so nothing can be removed or written over with
// a key the store was not written with.
func entryUnreadable(err error) bool {
	return errors.Is(err, errSecretUnreadable) && !errors.Is(err, ErrSecretKey)
}

// summarize does not need the secret itself, only whether there is one. A
// stored secret that cannot be read is shown as none, so that one damaged
// entry does not fail every listing; the registry can then be given a new
// secret or removed.
func (s *Service) summarize(reg RegistryRecord) (*RegistrySummary, error) {
	secret, err := s.secret(reg.ID)
	if err != nil && !entryUnreadable(err) {
		return nil, err
	}
	return &RegistrySummary{RegistryRecord: reg, HasSecret: err == nil && secret != ""}, nil
}
