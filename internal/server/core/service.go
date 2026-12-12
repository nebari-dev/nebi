package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Options configure a Service. The composition root fills them from its
// configuration: core reads no environment variable and no configuration
// file.
type Options struct {
	// DB is the server database, opened with Open and migrated with
	// Migrate. Required.
	DB *gorm.DB
	// Now is the server's clock. Nil means time.Now. Every time core writes
	// comes from it, in UTC with microseconds.
	Now func() time.Time
	// AdminGroups are the groups of the identity provider whose members
	// are admins (auth.oidc_admin_groups). A leading "/" is dropped, as it
	// is from the groups of a token.
	AdminGroups []string
	// AuthDisabled says the server has authentication disabled
	// (auth.type: none): every request runs as the built-in user, from
	// Service.Anonymous, and every caller is an admin.
	AuthDisabled bool
}

// Service holds the data and the rules of the server. Its methods are
// safe for concurrent use.
type Service struct {
	db           *gorm.DB
	now          func() time.Time
	adminGroups  map[string]bool
	authDisabled bool
}

// New returns a Service over opts.DB.
func New(opts Options) (*Service, error) {
	if opts.DB == nil {
		return nil, errors.New("core: Options.DB is required")
	}
	if opts.DB.Callback().Create().Get(timeCallback) == nil {
		return nil, errors.New("core: Options.DB was not opened with core.Open")
	}
	clock := opts.Now
	if clock == nil {
		clock = time.Now
	}
	s := &Service{
		now:          func() time.Time { return utcMicro(clock()) },
		adminGroups:  map[string]bool{},
		authDisabled: opts.AuthDisabled,
	}
	for _, g := range opts.AdminGroups {
		if g = normalizeGroupName(g); g != "" {
			s.adminGroups[g] = true
		}
	}
	// Times gorm sets itself, such as CreatedAt, come from the same clock.
	s.db = opts.DB.Session(&gorm.Session{NewDB: true, NowFunc: s.now})
	return s, nil
}

// normalizeGroupName drops a leading "/" from a group name, so Keycloak's
// two ways of writing a group ("/data" with full.path and "data" without)
// are one group.
func normalizeGroupName(name string) string {
	return strings.TrimPrefix(name, "/")
}

// AuthDisabled says whether the Service was made with
// Options.AuthDisabled. The HTTP layer checks that its own authentication
// type agrees with it.
func (s *Service) AuthDisabled() bool { return s.authDisabled }

// Ping says whether the database answers, by running a query on it. GET
// /health calls it.
func (s *Service) Ping(ctx context.Context) error {
	if err := s.db.WithContext(ctx).Exec("SELECT 1").Error; err != nil {
		return fmt.Errorf("the database does not answer: %w", err)
	}
	return nil
}
