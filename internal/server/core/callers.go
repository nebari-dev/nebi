package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// AnonymousUsername is the username of the built-in user every request
// runs as on a server with authentication disabled (assumption 37 of
// https://github.com/nebari-dev/nebi/issues/737). It is reserved: a token
// whose username is anonymous gets a suffix, as a taken username does.
const AnonymousUsername = "anonymous"

// Claims are the claims of a verified access token that core reads. The
// HTTP layer verifies the token and fills them in; core never sees the
// token. The name claim is not read.
//
// SignIn bounds each claim before it writes anything, the same on both
// drivers, with the Max*Bytes limits below. A value that is too long, has
// a NUL byte or is not valid UTF-8 is handled as each limit says: Postgres
// refuses the last two, and an index row of a few KB, so without the
// limits a long username, group name or identity would fail every
// sign-in on Postgres and work on SQLite.
type Claims struct {
	Issuer            string   // iss
	Subject           string   // sub
	PreferredUsername string   // preferred_username
	Email             string   // email
	EmailVerified     bool     // email_verified
	Picture           string   // picture
	Groups            []string // groups
}

// The limits on claims, in bytes. Each is well under Postgres's limit on
// an index row (about 2700 bytes); a username can grow by a suffix of up
// to 17 bytes.
const (
	// MaxIssuerBytes and MaxSubjectBytes bound the issuer and the subject.
	// An identity is never cut, so SignIn refuses a longer one with
	// ErrInvalidClaims. OpenID Connect caps sub at 255 ASCII characters.
	MaxIssuerBytes  = 1024
	MaxSubjectBytes = 255
	// MaxUsernameBytes bounds preferred_username, after it is lowercased.
	// A longer one is cut to it at a character boundary: a username is a
	// name to show, not an identity, and a cut one that is taken gets a
	// suffix like any other. One with a NUL byte or that is not valid
	// UTF-8 is dropped, and the subject is the username.
	MaxUsernameBytes = 255
	// MaxEmailBytes bounds the email, as RFC 5321 does. A longer one is
	// dropped, and the user has no email: a cut address would be someone
	// else's.
	MaxEmailBytes = 254
	// MaxAvatarURLBytes bounds the picture. A longer one is dropped: a cut
	// URL points nowhere.
	MaxAvatarURLBytes = 2048
	// MaxGroupNameBytes bounds each group name, after a leading "/" is
	// dropped. A longer one is left out of the user's groups and the
	// other groups apply, so one bad group name does not lock out its
	// members. It is never cut, which could make it another group's name.
	MaxGroupNameBytes = 1024
)

// Caller is who a request runs as.
type Caller struct {
	User User
	// Admin is worked out on each request, from the user's group rows and
	// Options.AdminGroups, or from Options.AuthDisabled. It is not stored.
	Admin bool
}

// UserRef is a user as a response names one: an ID and a username, never
// an email.
type UserRef struct {
	ID       uuid.UUID
	Username string
}

// Ref is u as a UserRef.
func (u User) Ref() UserRef { return UserRef{ID: u.ID, Username: u.Username} }

// SignIn applies the claims of a verified token and returns the caller
// they name. The identity is found by issuer and subject, never by
// username or email; on first sight the user and the identity are
// created. Then the user's username, email and avatar are set from the
// claims and the user's group rows are made equal to the groups claim,
// creating groups the server has not seen. All of it, and its audit
// entries, is one transaction. Claims that change nothing write nothing.
//
// It is safe when the same new identity arrives in parallel requests: they
// end with one user. Parallel sign-ins of one user are applied one at a
// time, so the user's row and group rows end equal to the claims of one of
// them, never a mix. It returns ErrInvalidClaims when the issuer or the
// subject is empty or only whitespace, or does not fit the limits of
// Claims.
func (s *Service) SignIn(ctx context.Context, claims Claims) (Caller, error) {
	if s.authDisabled {
		return Caller{}, errors.New("core: SignIn on a server with authentication disabled: use Anonymous")
	}
	c := normalizeClaims(claims)
	if !validIdentityPart(c.Issuer, MaxIssuerBytes) || !validIdentityPart(c.Subject, MaxSubjectBytes) {
		return Caller{}, fmt.Errorf("%w: the issuer and the subject must be valid UTF-8 with no NUL byte, not blank, and at most %d and %d bytes",
			ErrInvalidClaims, MaxIssuerBytes, MaxSubjectBytes)
	}
	var user User
	err := s.transactRetrying(ctx, func(t tx) error {
		u, err := applyUser(t, c)
		if err != nil {
			return err
		}
		if err := applyGroups(t, u, c.Groups); err != nil {
			return err
		}
		user = u
		return nil
	})
	if err != nil {
		return Caller{}, fmt.Errorf("signing in: %w", err)
	}
	// The group rows equalled c.Groups when the transaction committed: it
	// held the user's row, so no other sign-in changed them in between.
	return Caller{User: user, Admin: s.isAdmin(c.Groups)}, nil
}

// LoadCaller returns the caller with the user's ID, with Admin worked out
// from the user's group rows as they are now. The HTTP layer calls it on
// each request whose token it has already applied with SignIn. It returns
// ErrNotFound when no user has that ID.
func (s *Service) LoadCaller(ctx context.Context, userID uuid.UUID) (Caller, error) {
	db := s.db.WithContext(ctx)
	var u User
	if err := db.Take(&u, "id = ?", userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return Caller{}, fmt.Errorf("user %s: %w", userID, ErrNotFound)
		}
		return Caller{}, err
	}
	groups, err := memberGroups(db, u.ID)
	if err != nil {
		return Caller{}, err
	}
	names := make([]string, len(groups))
	for i, g := range groups {
		names[i] = g.Name
	}
	return Caller{User: u, Admin: s.isAdmin(names)}, nil
}

// Anonymous returns the caller of every request on a server with
// authentication disabled: the built-in user, anonymous, as an admin. It
// creates the user on first use. It refuses when authentication is
// enabled.
func (s *Service) Anonymous(ctx context.Context) (Caller, error) {
	if !s.authDisabled {
		return Caller{}, errors.New("core: Anonymous on a server with authentication enabled")
	}
	var u User
	err := s.db.WithContext(ctx).Take(&u, "username = ?", AnonymousUsername).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = s.transactRetrying(ctx, func(t tx) error {
			// Read into a new value: gorm adds the primary key of a value
			// that has one to the query.
			var found User
			err := t.Take(&found, "username = ?", AnonymousUsername).Error
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				u = found
				return err
			}
			u = User{ID: uuid.New(), Username: AnonymousUsername}
			created, err := insertUnlessExists(t.DB, &u)
			if err != nil {
				return err
			}
			if !created {
				return errRetry
			}
			return writeAudit(t, u.ID, ActionUserCreate, userTarget(u), Details{
				"username": u.Username,
				"built_in": true,
			})
		})
	}
	if err != nil {
		return Caller{}, fmt.Errorf("the built-in user: %w", err)
	}
	return Caller{User: u, Admin: true}, nil
}

// isAdmin says whether a user in the named groups is an admin.
func (s *Service) isAdmin(groupNames []string) bool {
	if s.authDisabled {
		return true
	}
	for _, g := range groupNames {
		if s.adminGroups[g] {
			return true
		}
	}
	return false
}

// normalizeClaims trims the claims other than the issuer and the subject,
// lowercases the username and the email, drops an email that is not
// verified, normalizes, sorts and deduplicates the groups, and applies the
// limits of Claims other than those of the issuer and the subject, which
// SignIn checks. The issuer and the subject are kept exactly as the token
// gives them: an identity is matched on them, so two subjects that differ
// in any byte are two identities.
func normalizeClaims(c Claims) Claims {
	out := Claims{
		Issuer:            c.Issuer,
		Subject:           c.Subject,
		PreferredUsername: boundUsername(strings.TrimSpace(c.PreferredUsername)),
		EmailVerified:     c.EmailVerified,
		Picture:           fitOrDrop(strings.TrimSpace(c.Picture), MaxAvatarURLBytes),
	}
	if c.EmailVerified {
		email := strings.TrimSpace(c.Email)
		if storable(email) {
			out.Email = fitOrDrop(strings.ToLower(email), MaxEmailBytes)
		}
	}
	for _, g := range c.Groups {
		if g = normalizeGroupName(g); g != "" && fitOrDrop(g, MaxGroupNameBytes) != "" {
			out.Groups = append(out.Groups, g)
		}
	}
	slices.Sort(out.Groups)
	out.Groups = slices.Compact(out.Groups)
	return out
}

// storable says whether both drivers store s as it is: it is valid UTF-8
// and has no NUL byte, which Postgres refuses in text and SQLite keeps.
func storable(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

// validIdentityPart says whether s can be an issuer or a subject: not
// blank, storable and at most limit bytes. It is never changed to fit.
func validIdentityPart(s string, limit int) bool {
	return strings.TrimSpace(s) != "" && len(s) <= limit && storable(s)
}

// fitOrDrop is s when it is storable and at most limit bytes, else "".
func fitOrDrop(s string, limit int) string {
	if len(s) > limit || !storable(s) {
		return ""
	}
	return s
}

// boundUsername lowercases a trimmed preferred_username and cuts it to
// MaxUsernameBytes at a character boundary. One that is not storable is
// dropped.
func boundUsername(s string) string {
	if !storable(s) {
		return ""
	}
	s = strings.ToLower(s)
	if len(s) <= MaxUsernameBytes {
		return s
	}
	cut := MaxUsernameBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut])
}

// usernameBase is the username a token asks for: its preferred_username,
// else its subject, lowercased.
//
// This departs from https://github.com/nebari-dev/nebi/pull/599, which
// falls back to the verified email. Here the username is never the email:
// a UserRef holds the username and never an email, and only GET /auth/me
// returns one (https://github.com/nebari-dev/nebi/issues/737), so an email
// as the username would show it to everyone who can see the user's pushes.
// The username would also change whenever email_verified flips.
func usernameBase(c Claims) string {
	if c.PreferredUsername != "" {
		return c.PreferredUsername
	}
	// Bounded as a preferred_username is: lowercasing can make it longer.
	return boundUsername(strings.TrimSpace(c.Subject))
}

// identitySuffix is the suffix of a username that is taken: the first 12
// hex digits of the SHA-256 of the issuer and the subject. It is the same
// for an identity every time, so a suffixed username does not change while
// the token's username does not.
func identitySuffix(issuer, subject string) string {
	sum := sha256.Sum256([]byte(issuer + "\x00" + subject))
	return hex.EncodeToString(sum[:])[:12]
}

// maxUsernameCandidates bounds the search for a free username.
const maxUsernameCandidates = 100

// usernameCandidate is the i-th username an identity may get for base, in
// the order they are tried: base itself (unless it is reserved), then
// base-<suffix>, then base-<suffix>-2, -3 and so on.
func usernameCandidate(base, suffix string, i int) string {
	switch {
	case i == 0:
		return base
	case i == 1:
		return base + "-" + suffix
	default:
		return base + "-" + suffix + "-" + strconv.Itoa(i)
	}
}

// usernameFits says whether current is a username an identity with this
// base and suffix may have, so that it is kept: the base, or the base
// with the identity's suffix. A user whose username was suffixed keeps it
// when the base later becomes free.
func usernameFits(current, base, suffix string) bool {
	if current == base {
		return base != AnonymousUsername
	}
	rest, ok := strings.CutPrefix(current, base+"-"+suffix)
	if !ok {
		return false
	}
	if rest == "" {
		return true
	}
	digits, ok := strings.CutPrefix(rest, "-")
	n, err := strconv.Atoi(digits)
	return ok && err == nil && n >= 2 && digits == strconv.Itoa(n)
}

// freeUsername returns the first candidate for base that no user other
// than self has. Another transaction may take it before this one commits:
// the insert or update then fails on the unique index and the transaction
// is run again.
func freeUsername(db *gorm.DB, base, suffix string, self uuid.UUID) (string, error) {
	for i := range maxUsernameCandidates {
		if i == 0 && base == AnonymousUsername {
			continue
		}
		name := usernameCandidate(base, suffix, i)
		var n int64
		if err := db.Model(&User{}).Where("username = ? AND id <> ?", name, self).Count(&n).Error; err != nil {
			return "", err
		}
		if n == 0 {
			return name, nil
		}
	}
	return "", fmt.Errorf("no free username for %q after %d tries", base, maxUsernameCandidates)
}

// applyUser finds or creates the user of the claims' identity and sets its
// username, email and avatar, writing user.create or user.update.
func applyUser(t tx, c Claims) (User, error) {
	base := usernameBase(c)
	suffix := identitySuffix(c.Issuer, c.Subject)

	var id Identity
	err := t.Take(&id, "issuer = ? AND subject = ?", c.Issuer, c.Subject).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return createUser(t, c, base, suffix)
	}
	if err != nil {
		return User{}, err
	}
	// Lock the user's row until the transaction ends, so the sign-ins of
	// one user are applied one at a time: under Postgres's read committed
	// two of them would otherwise both read the same group rows and each
	// delete the group the other keeps, leaving the user in neither. Every
	// read below sees what the one before committed, so the rows end equal
	// to the claims of the sign-in that commits last. SQLite has no row
	// locks and the driver drops the clause: BEGIN IMMEDIATE already runs
	// one write transaction at a time there. A first sign-in needs no lock:
	// no other transaction sees the user until it commits, and a parallel
	// first sign-in of the same identity waits on the identity's key and
	// then runs again as a sign-in of an existing user.
	var u User
	if err := t.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate}).Take(&u, "id = ?", id.UserID).Error; err != nil {
		return User{}, fmt.Errorf("the user of an identity: %w", err)
	}

	want := u
	if !usernameFits(u.Username, base, suffix) {
		if want.Username, err = freeUsername(t.DB, base, suffix, u.ID); err != nil {
			return User{}, err
		}
	}
	want.Email = c.Email
	want.AvatarURL = c.Picture
	details := Details{}
	if want.Username != u.Username {
		details["username"] = Change{Old: u.Username, New: want.Username}
	}
	if want.Email != u.Email {
		details["email"] = Change{Old: u.Email, New: want.Email}
	}
	if want.AvatarURL != u.AvatarURL {
		details["avatar_url"] = Change{Old: u.AvatarURL, New: want.AvatarURL}
	}
	if len(details) == 0 {
		return u, nil
	}
	want.UpdatedAt = t.now()
	// The row is changed only if it is still as it was read, so two
	// requests that apply the same change write one entry: the second
	// finds the row changed, and its next attempt changes nothing.
	res := t.Model(&User{}).
		Where("id = ? AND username = ? AND email = ? AND avatar_url = ?", u.ID, u.Username, u.Email, u.AvatarURL).
		Updates(map[string]any{
			"username":   want.Username,
			"email":      want.Email,
			"avatar_url": want.AvatarURL,
			"updated_at": want.UpdatedAt,
		})
	if res.Error != nil {
		return User{}, res.Error
	}
	if res.RowsAffected != 1 {
		return User{}, errRetry
	}
	if err := writeAudit(t, u.ID, ActionUserUpdate, userTarget(want), details); err != nil {
		return User{}, err
	}
	return want, nil
}

// createUser creates the user and the identity of the claims and writes
// user.create. When a parallel request created either first, it returns
// errRetry, and the next attempt finds the identity.
func createUser(t tx, c Claims, base, suffix string) (User, error) {
	username, err := freeUsername(t.DB, base, suffix, uuid.Nil)
	if err != nil {
		return User{}, err
	}
	u := User{ID: uuid.New(), Username: username, Email: c.Email, AvatarURL: c.Picture}
	created, err := insertUnlessExists(t.DB, &u)
	if err != nil {
		return User{}, err
	}
	if !created {
		return User{}, errRetry
	}
	created, err = insertUnlessExists(t.DB, &Identity{Issuer: c.Issuer, Subject: c.Subject, UserID: u.ID})
	if err != nil {
		return User{}, err
	}
	if !created {
		return User{}, errRetry
	}
	if err := writeAudit(t, u.ID, ActionUserCreate, userTarget(u), Details{
		"username":   u.Username,
		"email":      u.Email,
		"avatar_url": u.AvatarURL,
		"issuer":     c.Issuer,
		"subject":    c.Subject,
	}); err != nil {
		return User{}, err
	}
	return u, nil
}

// memberGroups returns the groups the user is a member of, by name.
func memberGroups(db *gorm.DB, userID uuid.UUID) ([]Group, error) {
	var groups []Group
	err := db.Model(&Group{}).
		Joins(`JOIN group_members ON group_members.group_id = "groups".id`).
		Where("group_members.user_id = ?", userID).
		Order(`"groups".name`).
		Find(&groups).Error
	return groups, err
}

// applyGroups makes the user's group rows equal to names, which are
// normalized and sorted, creating the groups the server has not seen.
// Groups are never deleted. It writes group.create, group.member_add and
// group.member_remove for what it changes, and nothing when nothing
// changes. Rows are written in name order, so parallel requests do not
// deadlock. The caller holds the user's row (applyUser), so no other
// transaction changes the user's group rows between the read and the
// writes.
func applyGroups(t tx, u User, names []string) error {
	current, err := memberGroups(t.DB, u.ID)
	if err != nil {
		return err
	}
	member := map[string]bool{}
	for _, g := range current {
		member[g.Name] = true
		if !slices.Contains(names, g.Name) {
			res := t.Where("group_id = ? AND user_id = ?", g.ID, u.ID).Delete(&GroupMember{})
			if res.Error != nil {
				return res.Error
			}
			// A parallel request may have removed it first.
			if res.RowsAffected == 0 {
				continue
			}
			if err := writeAudit(t, u.ID, ActionGroupMemberRemove, groupTarget(g), Details{
				"user_id":  u.ID,
				"username": u.Username,
			}); err != nil {
				return err
			}
		}
	}
	for _, name := range names {
		if member[name] {
			continue
		}
		g, err := ensureGroup(t, u, name)
		if err != nil {
			return err
		}
		added, err := insertUnlessExists(t.DB, &GroupMember{GroupID: g.ID, UserID: u.ID})
		if err != nil {
			return err
		}
		if !added {
			continue
		}
		if err := writeAudit(t, u.ID, ActionGroupMemberAdd, groupTarget(g), Details{
			"user_id":  u.ID,
			"username": u.Username,
		}); err != nil {
			return err
		}
	}
	return nil
}

// ensureGroup returns the group with the name, creating it and writing
// group.create when the server has not seen it.
func ensureGroup(t tx, u User, name string) (Group, error) {
	var g Group
	err := t.Take(&g, "name = ?", name).Error
	if err == nil {
		return g, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return Group{}, err
	}
	g = Group{ID: uuid.New(), Name: name}
	created, err := insertUnlessExists(t.DB, &g)
	if err != nil {
		return Group{}, err
	}
	if !created {
		// A parallel request created it, and has committed: the insert
		// waited for it. Read into a new value, as gorm would add g's ID
		// to the query.
		var found Group
		if err := t.Take(&found, "name = ?", name).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return Group{}, errRetry
			}
			return Group{}, err
		}
		return found, nil
	}
	if err := writeAudit(t, u.ID, ActionGroupCreate, groupTarget(g), Details{"name": g.Name}); err != nil {
		return Group{}, err
	}
	return g, nil
}
