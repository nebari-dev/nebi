package core_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

const issuer = "https://idp.example.com/realms/nebi"

func claims(sub, username string, groups ...string) core.Claims {
	return core.Claims{Issuer: issuer, Subject: sub, PreferredUsername: username, Groups: groups}
}

func signIn(t *testing.T, svc *core.Service, c core.Claims) core.Caller {
	t.Helper()
	caller, err := svc.SignIn(context.Background(), c)
	if err != nil {
		t.Fatalf("SignIn(%+v): %v", c, err)
	}
	return caller
}

// groupsOf returns the names of the user's groups, from the rows.
func groupsOf(t *testing.T, db *gorm.DB, userID uuid.UUID) []string {
	t.Helper()
	var names []string
	if err := db.Table("group_members").
		Joins(`JOIN "groups" ON "groups".id = group_members.group_id`).
		Where("group_members.user_id = ?", userID).
		Order(`"groups".name`).
		Pluck(`"groups".name`, &names).Error; err != nil {
		t.Fatal(err)
	}
	return names
}

// TestSignInFirstSight checks the first sight of a token: one user and one
// identity, the username lowercased, the verified email, the avatar, the
// groups with a leading "/" dropped, and an entry for each row written.
func TestSignInFirstSight(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		clock := coretest.NewClock(time.Date(2030, 1, 2, 3, 4, 5, 6789, time.FixedZone("x", 3600)))
		svc, db := d.Service(t, core.Options{Now: clock.Now})
		c := core.Claims{
			Issuer: issuer, Subject: "s-1", PreferredUsername: " Ada ",
			Email: "Ada@Example.com", EmailVerified: true, Picture: "https://img/ada.png",
			Groups: []string{"/data", "data", "ml", "", "/"},
		}
		caller := signIn(t, svc, c)
		u := caller.User
		if u.Username != "ada" || u.Email != "ada@example.com" || u.AvatarURL != "https://img/ada.png" || caller.Admin {
			t.Fatalf("caller %+v", caller)
		}
		if count(t, db, &core.User{}) != 1 || count(t, db, &core.Identity{}, "issuer = ? AND subject = ? AND user_id = ?", issuer, "s-1", u.ID) != 1 {
			t.Fatal("want one user and its identity")
		}
		if got := groupsOf(t, db, u.ID); !slices.Equal(got, []string{"data", "ml"}) {
			t.Errorf("groups %v", got)
		}

		es := entries(t, db)
		want := []string{"group.create data", "group.create ml", "group.member_add data", "group.member_add ml", "user.create ada"}
		if got := actions(es); !slices.Equal(got, want) {
			t.Fatalf("entries %v, want %v", got, want)
		}
		at := clock.Now().UTC().Truncate(time.Microsecond)
		for _, e := range es {
			if e.ActorID != u.ID || !e.At.Equal(at) || e.At.Location() != time.UTC {
				t.Errorf("%s: actor %s at %s, want %s at %s", e.Action, e.ActorID, e.At, u.ID, at)
			}
		}
		created := detailsOf(t, es[4])
		if es[4].TargetKind != core.TargetUser || es[4].TargetID != u.ID.String() ||
			created["username"] != "ada" || created["email"] != "ada@example.com" || created["avatar_url"] != "https://img/ada.png" ||
			created["issuer"] != issuer || created["subject"] != "s-1" {
			t.Errorf("user.create %+v details %v", es[4], created)
		}
		if add := detailsOf(t, es[2]); es[2].TargetKind != core.TargetGroup || add["user_id"] != u.ID.String() || add["username"] != "ada" {
			t.Errorf("group.member_add %+v details %v", es[2], add)
		}
	})
}

// TestSignInIdentity checks acceptance criterion Identity: the same issuer
// and subject are one user whatever the username says, and the same
// username with another subject is another user, with a suffix.
func TestSignInIdentity(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, db := d.Service(t, core.Options{})
		ada := signIn(t, svc, claims("s-1", "ada")).User
		again := signIn(t, svc, claims("s-1", "ada")).User
		if again.ID != ada.ID {
			t.Fatal("the same issuer and subject made a second user")
		}

		other := signIn(t, svc, claims("s-2", "ada")).User
		suffix := core.IdentitySuffix(issuer, "s-2")
		if other.ID == ada.ID || other.Username != "ada-"+suffix {
			t.Fatalf("second ada: %+v, want a new user named ada-%s", other, suffix)
		}
		// Another issuer with the same subject is another identity.
		elsewhere := signIn(t, svc, core.Claims{Issuer: "https://other", Subject: "s-1", PreferredUsername: "ada"}).User
		if elsewhere.ID == ada.ID || elsewhere.ID == other.ID {
			t.Fatal("another issuer's subject matched a user")
		}
		// The same claims again keep the suffixed username.
		if got := signIn(t, svc, claims("s-2", "ada")).User; got.Username != other.Username {
			t.Errorf("a suffixed username changed on a token with the same claims: %q", got.Username)
		}

		// When the first ada renames, the suffixed one keeps its name: a
		// username changes only when the token's does.
		signIn(t, svc, claims("s-1", "ada2"))
		if got := signIn(t, svc, claims("s-2", "ada")).User; got.Username != other.Username {
			t.Errorf("suffixed username %q changed to %q when the base became free", other.Username, got.Username)
		}
		// Taking a username another user has gives a suffix too.
		renamed := signIn(t, svc, claims("s-2", "ada2")).User
		if renamed.Username != "ada2-"+suffix {
			t.Errorf("renamed to a taken username: %q", renamed.Username)
		}
		// Not matched by email: the same verified email is a new user. With
		// no username the username is the subject, never the email, so an
		// email never reaches a UserRef.
		e1 := signIn(t, svc, core.Claims{Issuer: issuer, Subject: "E-1", Email: "x@example.com", EmailVerified: true}).User
		e2 := signIn(t, svc, core.Claims{Issuer: issuer, Subject: "e-2", Email: "x@example.com", EmailVerified: true}).User
		if e1.ID == e2.ID || e1.Username != "e-1" || e2.Username != "e-2" || e1.Email != "x@example.com" || e2.Email != "x@example.com" {
			t.Errorf("two identities with one email: %+v, %+v", e1, e2)
		}
		// The username does not change when the email stops being verified.
		if u := signIn(t, svc, core.Claims{Issuer: issuer, Subject: "E-1", Email: "x@example.com"}).User; u.ID != e1.ID || u.Username != "e-1" || u.Email != "" {
			t.Errorf("the email is no longer verified: %+v", u)
		}
		// With no username and no verified email, the subject.
		if u := signIn(t, svc, core.Claims{Issuer: issuer, Subject: "SUB-9", Email: "y@example.com"}).User; u.Username != "sub-9" || u.Email != "" {
			t.Errorf("no username, unverified email: %+v", u)
		}
		// anonymous is reserved, also before the built-in user exists.
		if u := signIn(t, svc, claims("s-a", "anonymous")).User; u.Username != "anonymous-"+core.IdentitySuffix(issuer, "s-a") {
			t.Errorf("a token named anonymous got %q", u.Username)
		}
		if n := count(t, db, &core.Identity{}); n != count(t, db, &core.User{}) {
			t.Errorf("%d identities for %d users", n, count(t, db, &core.User{}))
		}
	})
}

// TestSignInUpdates checks that a token that changes the username, the
// email or the avatar writes one user.update with the old and the new
// value of what changed, and that a token that changes nothing writes
// nothing, not even the row's UpdatedAt.
func TestSignInUpdates(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		clock := coretest.NewClock(time.Time{})
		svc, db := d.Service(t, core.Options{Now: clock.Now})
		c := core.Claims{Issuer: issuer, Subject: "s-1", PreferredUsername: "ada", Email: "ada@example.com", Groups: []string{"data"}}
		first := signIn(t, svc, c).User
		if first.Email != "" {
			t.Fatalf("an unverified email was kept: %q", first.Email)
		}
		n := len(entries(t, db))

		clock.Advance(time.Minute)
		if got := signIn(t, svc, c).User; got != first {
			t.Errorf("the same claims changed the user: %+v, was %+v", got, first)
		}
		var row core.User
		if err := db.Take(&row, "id = ?", first.ID).Error; err != nil || !row.UpdatedAt.Equal(first.UpdatedAt) {
			t.Errorf("the same claims wrote the row: %v, %v", row.UpdatedAt, err)
		}
		if got := len(entries(t, db)); got != n {
			t.Fatalf("the same claims wrote %d entries", got-n)
		}

		clock.Advance(time.Minute)
		c.EmailVerified = true
		c.PreferredUsername = "Ada.L"
		c.Picture = "https://img/1"
		u := signIn(t, svc, c).User
		if u.Username != "ada.l" || u.Email != "ada@example.com" || u.AvatarURL != "https://img/1" || u.ID != first.ID {
			t.Fatalf("updated user %+v", u)
		}
		es := entries(t, db)[n:]
		if len(es) != 1 || es[0].Action != string(core.ActionUserUpdate) || es[0].TargetName != "ada.l" {
			t.Fatalf("entries %v", actions(es))
		}
		want := map[string]any{
			"username":   map[string]any{"old": "ada", "new": "ada.l"},
			"email":      map[string]any{"old": "", "new": "ada@example.com"},
			"avatar_url": map[string]any{"old": "", "new": "https://img/1"},
		}
		if got := detailsOf(t, es[0]); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("details %v, want %v", got, want)
		}

		// Only what changed is in the details.
		clock.Advance(time.Minute)
		c.EmailVerified = false
		signIn(t, svc, c)
		es = entries(t, db)[n+1:]
		if len(es) != 1 || fmt.Sprint(detailsOf(t, es[0])) != fmt.Sprint(map[string]any{"email": map[string]any{"old": "ada@example.com", "new": ""}}) {
			t.Errorf("unverified email: entries %v", es)
		}
	})
}

// TestSignInGroups checks acceptance criterion Groups: after a token is
// applied the user's group rows equal its groups claim, groups are never
// deleted, and the admin flag follows the rows, on each request. A change
// is applied when the claims are next applied: with the clock moved five
// minutes on, as the HTTP layer does.
func TestSignInGroups(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		clock := coretest.NewClock(time.Time{})
		svc, db := d.Service(t, core.Options{Now: clock.Now, AdminGroups: []string{"/admins", "ops"}})
		ctx := context.Background()
		u := signIn(t, svc, claims("s-1", "ada", "a", "b")).User
		n := len(entries(t, db))

		clock.Advance(5 * time.Minute)
		caller := signIn(t, svc, claims("s-1", "ada", "b", "/c", "admins"))
		if got := groupsOf(t, db, u.ID); !slices.Equal(got, []string{"admins", "b", "c"}) {
			t.Errorf("groups %v", got)
		}
		if !caller.Admin {
			t.Error("a member of an admin group is not an admin")
		}
		es := entries(t, db)[n:]
		want := []string{"group.create admins", "group.create c", "group.member_add admins", "group.member_add c", "group.member_remove a"}
		if got := actions(es); !slices.Equal(got, want) {
			t.Errorf("entries %v, want %v", got, want)
		}
		for _, e := range es {
			if !e.At.Equal(clock.Now()) {
				t.Errorf("%s at %s, want %s", e.Action, e.At, clock.Now())
			}
		}
		if count(t, db, &core.Group{}, "name = ?", "a") != 1 {
			t.Error("a group with no member left was deleted")
		}
		if lc, err := svc.LoadCaller(ctx, u.ID); err != nil || !lc.Admin || lc.User.ID != u.ID {
			t.Errorf("LoadCaller: %+v, %v", lc, err)
		}

		// The same groups in another order and form change nothing.
		n = len(entries(t, db))
		signIn(t, svc, claims("s-1", "ada", "/admins", "c", "b", "b"))
		if got := len(entries(t, db)); got != n {
			t.Errorf("the same groups wrote %d entries", got-n)
		}

		// A second user joins existing groups: no group.create.
		clock.Advance(time.Minute)
		bob := signIn(t, svc, claims("s-2", "bob", "ops", "b"))
		if !bob.Admin {
			t.Error("ops is an admin group")
		}
		if got := actions(entries(t, db)[n:]); !slices.Equal(got, []string{"group.create ops", "group.member_add b", "group.member_add ops", "user.create bob"}) {
			t.Errorf("entries %v", got)
		}

		// No groups: every row goes, and with it admin.
		clock.Advance(5 * time.Minute)
		if c := signIn(t, svc, claims("s-1", "ada")); c.Admin {
			t.Error("still an admin with no groups")
		}
		if got := groupsOf(t, db, u.ID); len(got) != 0 {
			t.Errorf("groups %v", got)
		}
		if lc, err := svc.LoadCaller(ctx, u.ID); err != nil || lc.Admin {
			t.Errorf("LoadCaller: %+v, %v", lc, err)
		}
		if _, err := svc.LoadCaller(ctx, uuid.New()); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("LoadCaller of no user: %v", err)
		}
	})
}

// TestSignInRefuses checks the claims SignIn refuses.
func TestSignInRefuses(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, db := d.Service(t, core.Options{})
		for _, c := range []core.Claims{
			{Subject: "s", PreferredUsername: "a"},
			{Issuer: issuer, PreferredUsername: "a"},
			{Issuer: " ", Subject: " "},
		} {
			if _, err := svc.SignIn(context.Background(), c); !errors.Is(err, core.ErrInvalidClaims) {
				t.Errorf("SignIn(%+v): %v, want ErrInvalidClaims", c, err)
			}
		}
		if count(t, db, &core.User{}) != 0 {
			t.Error("a refused token wrote a user")
		}
		off, _ := d.Service(t, core.Options{AuthDisabled: true})
		if _, err := off.SignIn(context.Background(), claims("s", "a")); err == nil {
			t.Error("SignIn with authentication disabled: want an error")
		}
	})
}

// TestSignInParallel checks that parallel requests with the same new
// token end with one user, one identity and one entry for each change,
// and that parallel requests of different identities asking for the same
// username end with one user each and distinct usernames.
func TestSignInParallel(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		clock := coretest.NewClock(time.Time{})
		svc, db := d.Service(t, core.Options{Now: clock.Now})
		const n = 16
		run := func(c func(i int) core.Claims) []core.Caller {
			var wg sync.WaitGroup
			out := make([]core.Caller, n)
			errs := make([]error, n)
			for i := range n {
				wg.Go(func() { out[i], errs[i] = svc.SignIn(context.Background(), c(i)) })
			}
			wg.Wait()
			for _, err := range errs {
				if err != nil {
					t.Fatalf("SignIn: %v", err)
				}
			}
			return out
		}

		same := run(func(int) core.Claims { return claims("s-1", "ada", "x", "y") })
		for _, c := range same {
			if c.User.ID != same[0].User.ID {
				t.Fatal("one token made two users")
			}
		}
		if count(t, db, &core.User{}) != 1 || count(t, db, &core.Identity{}) != 1 {
			t.Fatal("want one user and one identity")
		}
		want := []string{"group.create x", "group.create y", "group.member_add x", "group.member_add y", "user.create ada"}
		if got := actions(entries(t, db)); !slices.Equal(got, want) {
			t.Fatalf("entries %v, want %v", got, want)
		}

		// The same change in parallel: one user.update and one entry for
		// each group change.
		clock.Advance(time.Minute)
		before := len(entries(t, db))
		run(func(int) core.Claims {
			c := claims("s-1", "ada", "y", "z")
			c.Picture = "https://img/2"
			return c
		})
		want = []string{"group.create z", "group.member_add z", "group.member_remove x", "user.update ada"}
		if got := actions(entries(t, db)[before:]); !slices.Equal(got, want) {
			t.Fatalf("entries %v, want %v", got, want)
		}

		clock.Advance(time.Minute)
		names := map[string]bool{}
		// Different identities, the same username and a new group.
		for _, c := range run(func(i int) core.Claims { return claims(fmt.Sprintf("b-%d", i), "bob", "x", "w") }) {
			if names[c.User.Username] {
				t.Fatalf("two users named %q", c.User.Username)
			}
			names[c.User.Username] = true
		}
		if !names["bob"] || count(t, db, &core.User{}) != n+1 {
			t.Errorf("usernames %v", names)
		}
		if got := count(t, db, &core.AuditEntry{}, "action = ? AND target_name = ?", core.ActionGroupCreate, "w"); got != 1 {
			t.Errorf("%d group.create entries for w", got)
		}
		if got := count(t, db, &core.Group{}, "name = ?", "w"); got != 1 {
			t.Errorf("%d groups named w", got)
		}

		// Different users who are new to the server and to a new group,
		// so the parallel inserts meet at the group and not the username.
		run(func(i int) core.Claims { return claims(fmt.Sprintf("c-%d", i), fmt.Sprintf("cy%d", i), "v", "w") })
		if got := count(t, db, &core.AuditEntry{}, "action = ? AND target_name = ?", core.ActionGroupCreate, "v"); got != 1 {
			t.Errorf("%d group.create entries for v", got)
		}
		if got := count(t, db, &core.GroupMember{}, `group_id = (SELECT id FROM "groups" WHERE name = 'v')`); got != n {
			t.Errorf("%d members of v, want %d", got, n)
		}
	})
}

// TestAnonymous checks the core half of acceptance criterion No
// authentication: with authentication disabled the caller is the built-in
// user, anonymous, an admin, created once on first use; the username is
// reserved for it.
func TestAnonymous(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		ctx := context.Background()
		svc, db := d.Service(t, core.Options{AuthDisabled: true})
		var wg sync.WaitGroup
		callers := make([]core.Caller, 8)
		errs := make([]error, 8)
		for i := range callers {
			wg.Go(func() { callers[i], errs[i] = svc.Anonymous(ctx) })
		}
		wg.Wait()
		for i, c := range callers {
			if errs[i] != nil {
				t.Fatal(errs[i])
			}
			if c.User.Username != core.AnonymousUsername || !c.Admin || c.User.ID != callers[0].User.ID {
				t.Fatalf("anonymous caller %+v", c)
			}
		}
		es := entries(t, db)
		if len(es) != 1 || es[0].Action != string(core.ActionUserCreate) || es[0].ActorID != callers[0].User.ID || detailsOf(t, es[0])["built_in"] != true {
			t.Fatalf("entries %+v", es)
		}
		if again, err := svc.Anonymous(ctx); err != nil || again.User.ID != callers[0].User.ID || len(entries(t, db)) != 1 {
			t.Errorf("second use: %+v, %v", again, err)
		}
		// With authentication disabled every caller is an admin.
		other := coretest.AddUser(t, db, "bob")
		if c, err := svc.LoadCaller(ctx, other.ID); err != nil || !c.Admin {
			t.Errorf("LoadCaller with authentication disabled: %+v, %v", c, err)
		}

		// The same database on a server with authentication enabled.
		on, err := core.New(core.Options{DB: db})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := on.Anonymous(ctx); err == nil {
			t.Error("Anonymous with authentication enabled: want an error")
		}
		u := signIn(t, on, claims("s-1", "Anonymous")).User
		if u.Username != "anonymous-"+core.IdentitySuffix(issuer, "s-1") {
			t.Errorf("a token named anonymous got %q", u.Username)
		}
		if got := signIn(t, on, claims("s-1", "anonymous")).User; got.Username != u.Username {
			t.Errorf("reapplied: %q", got.Username)
		}
		if count(t, db, &core.User{}, "username = ? AND id = ?", core.AnonymousUsername, callers[0].User.ID) != 1 {
			t.Error("the built-in user lost its username")
		}
	})
}

// TestSignInConcurrentClaims checks that parallel sign-ins of one identity
// with different claims are applied one after the other: the user's row
// and group rows end equal to the claims of one of them, never a mix of
// the two and never neither, and the Caller each call returns agrees with
// the rows as that call left them. Half the rounds are of a user who has
// signed in before, half of two first sign-ins; in half of each the two
// differ in their groups only.
func TestSignInConcurrentClaims(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, db := d.Service(t, core.Options{AdminGroups: []string{"a"}})
		ctx := context.Background()
		const rounds = 40
		for i := range rounds {
			sub := fmt.Sprintf("s-%d", i)
			existing, groupsOnly := i%2 == 0, i%4 < 2
			if existing {
				signIn(t, svc, core.Claims{Issuer: issuer, Subject: sub, PreferredUsername: fmt.Sprintf("x%d", i), Groups: []string{"a", "b"}})
			}
			x := core.Claims{Issuer: issuer, Subject: sub, PreferredUsername: fmt.Sprintf("x%d", i), Groups: []string{"a"}}
			y := core.Claims{Issuer: issuer, Subject: sub, PreferredUsername: fmt.Sprintf("x%d", i), Groups: []string{"b"}}
			if !groupsOnly {
				x.Email, x.EmailVerified, x.Picture = "x@example.com", true, "https://img/x"
				y.PreferredUsername, y.Email, y.EmailVerified, y.Picture = fmt.Sprintf("y%d", i), "y@example.com", true, "https://img/y"
			}
			var (
				wg     sync.WaitGroup
				cx, cy core.Caller
				ex, ey error
			)
			wg.Go(func() { cx, ex = svc.SignIn(ctx, x) })
			wg.Go(func() { cy, ey = svc.SignIn(ctx, y) })
			wg.Wait()
			if ex != nil || ey != nil {
				t.Fatalf("round %d: SignIn: %v, %v", i, ex, ey)
			}

			var row core.User
			if err := db.Take(&row, "id = (SELECT user_id FROM identities WHERE issuer = ? AND subject = ?)", issuer, sub).Error; err != nil {
				t.Fatalf("round %d: %v", i, err)
			}
			groups := groupsOf(t, db, row.ID)
			state := func(c core.Claims) string {
				return fmt.Sprint(c.PreferredUsername, " ", c.Email, " ", c.Picture, " ", c.Groups)
			}
			got := fmt.Sprint(row.Username, " ", row.Email, " ", row.AvatarURL, " ", groups)
			var last core.Caller
			switch got {
			case state(x):
				last = cx
			case state(y):
				last = cy
			default:
				t.Fatalf("round %d (signed in before: %v, groups only: %v): the user ended as %q, which is neither %q nor %q", i, existing, groupsOnly, got, state(x), state(y))
			}
			if last.User.ID != row.ID || last.User.Username != row.Username || last.Admin != slices.Contains(groups, "a") {
				t.Errorf("round %d: the last sign-in returned %+v, the rows say %q", i, last, got)
			}
			if cx.User.ID != row.ID || cy.User.ID != row.ID || !cx.Admin || cy.Admin {
				t.Errorf("round %d: callers %+v and %+v", i, cx, cy)
			}
			if lc, err := svc.LoadCaller(ctx, row.ID); err != nil || lc.Admin != slices.Contains(groups, "a") {
				t.Errorf("round %d: LoadCaller %+v, %v", i, lc, err)
			}
		}
		if n := count(t, db, &core.User{}); n != rounds {
			t.Errorf("%d users for %d identities", n, rounds)
		}
	})
}

// TestVisibleProjectsAfterLeavingGroup checks that a project shared with a
// group leaves the visible-projects list of a user whose next token no
// longer lists the group, and comes back when a later token does.
func TestVisibleProjectsAfterLeavingGroup(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, db := d.Service(t, core.Options{})
		ctx := context.Background()
		creator := coretest.AddUser(t, db, "creator")
		ada := signIn(t, svc, claims("s-1", "ada", "data", "ml")).User
		var data core.Group
		if err := db.Take(&data, "name = ?", "data").Error; err != nil {
			t.Fatal(err)
		}
		p := coretest.AddProject(t, db, "shared", creator)
		coretest.AddUserShare(t, db, p, creator, core.RoleOwner)
		coretest.AddGroupShare(t, db, p, data, core.RoleEdit)

		visible := func() []string {
			t.Helper()
			caller, err := svc.LoadCaller(ctx, ada.ID)
			if err != nil {
				t.Fatal(err)
			}
			return names(readAll(t, svc, caller, 10, nil))
		}
		if got := visible(); !slices.Equal(got, []string{"shared"}) {
			t.Fatalf("a member of data sees %v", got)
		}
		signIn(t, svc, claims("s-1", "ada", "ml"))
		if got := visible(); len(got) != 0 {
			t.Errorf("after leaving data: sees %v", got)
		}
		signIn(t, svc, claims("s-1", "ada", "/data", "ml"))
		if got := visible(); !slices.Equal(got, []string{"shared"}) {
			t.Errorf("after joining data again: sees %v", got)
		}
	})
}

// TestSignInIdentityIsExact checks that an identity is matched exactly as
// the token gives it: an issuer or a subject that differs only by
// surrounding whitespace or case is another identity, and the identity
// row keeps them unchanged.
func TestSignInIdentityIsExact(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, db := d.Service(t, core.Options{})
		seen := map[uuid.UUID]bool{}
		for _, c := range []core.Claims{
			{Issuer: issuer, Subject: "s-1"},
			{Issuer: issuer, Subject: " s-1 "},
			{Issuer: issuer, Subject: "S-1"},
			{Issuer: issuer + " ", Subject: "s-1"},
		} {
			u := signIn(t, svc, c).User
			if seen[u.ID] {
				t.Errorf("issuer %q, subject %q matched an earlier identity", c.Issuer, c.Subject)
			}
			seen[u.ID] = true
			if count(t, db, &core.Identity{}, "issuer = ? AND subject = ? AND user_id = ?", c.Issuer, c.Subject, u.ID) != 1 {
				t.Errorf("no identity with issuer %q and subject %q", c.Issuer, c.Subject)
			}
			if again := signIn(t, svc, c).User; again.ID != u.ID {
				t.Errorf("issuer %q, subject %q: a second sign-in made another user", c.Issuer, c.Subject)
			}
		}
	})
}

// TestSignInBoundsClaims checks the limits on claims, the same on both
// drivers: an issuer or a subject over its limit refuses the sign-in, a
// username over its limit is cut, an email or an avatar URL over its limit
// is dropped, and a group name over its limit is left out while the other
// groups apply. On Postgres a value long enough for its index would
// otherwise fail every sign-in of the user, or of every member of the
// group.
func TestSignInBoundsClaims(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, db := d.Service(t, core.Options{})
		ctx := context.Background()
		// Random, so Postgres cannot compress it under its index limit, as
		// it would a repeated letter.
		b := make([]byte, 10<<10)
		_, _ = rand.Read(b)
		huge := hex.EncodeToString(b)

		for _, c := range []core.Claims{
			{Issuer: issuer, Subject: huge},
			{Issuer: issuer, Subject: strings.Repeat("s", core.MaxSubjectBytes+1)},
			{Issuer: issuer, Subject: "s\x00"},
			{Issuer: issuer, Subject: "s\xff"},
			{Issuer: "https://" + huge, Subject: "s-1"},
			{Issuer: strings.Repeat("i", core.MaxIssuerBytes+1), Subject: "s-1"},
		} {
			if _, err := svc.SignIn(ctx, c); !errors.Is(err, core.ErrInvalidClaims) {
				t.Errorf("issuer of %d bytes, subject of %d bytes: %v, want ErrInvalidClaims", len(c.Issuer), len(c.Subject), err)
			}
		}
		if n := count(t, db, &core.User{}); n != 0 {
			t.Fatalf("refused tokens wrote %d users", n)
		}
		atLimit := core.Claims{Issuer: strings.Repeat("i", core.MaxIssuerBytes), Subject: strings.Repeat("s", core.MaxSubjectBytes)}
		if u := signIn(t, svc, atLimit).User; u.Username != atLimit.Subject {
			t.Errorf("issuer and subject at the limit: %+v", u)
		}

		// A long username is cut, at a character boundary, the same way on
		// every sign-in, and a second identity with it gets a suffix.
		long := claims("s-long", huge)
		u := signIn(t, svc, long).User
		if u.Username != huge[:core.MaxUsernameBytes] {
			t.Errorf("a long username became %d bytes", len(u.Username))
		}
		n := len(entries(t, db))
		if again := signIn(t, svc, long).User; again.Username != u.Username || len(entries(t, db)) != n {
			t.Errorf("signing in again changed the username to %d bytes", len(again.Username))
		}
		if other := signIn(t, svc, claims("s-long-2", huge)).User; other.Username != u.Username+"-"+core.IdentitySuffix(issuer, "s-long-2") {
			t.Errorf("a second long username: %q", other.Username)
		}
		wide := signIn(t, svc, claims("s-wide", strings.Repeat("é", core.MaxUsernameBytes))).User
		if !utf8.ValidString(wide.Username) || len(wide.Username) > core.MaxUsernameBytes || len(wide.Username) < core.MaxUsernameBytes-1 {
			t.Errorf("a long username of two-byte characters became %q", wide.Username)
		}
		if u := signIn(t, svc, claims("s-nul", "a\x00b")).User; u.Username != "s-nul" {
			t.Errorf("a username with a NUL became %q", u.Username)
		}

		// An email or an avatar URL over the limit is dropped, not cut.
		e := signIn(t, svc, core.Claims{
			Issuer: issuer, Subject: "s-mail", EmailVerified: true,
			Email:   strings.Repeat("m", core.MaxEmailBytes-len("@example.com")+1) + "@example.com",
			Picture: "https://img/" + strings.Repeat("p", core.MaxAvatarURLBytes),
		}).User
		if e.Email != "" || e.AvatarURL != "" {
			t.Errorf("long email and avatar URL kept: %d and %d bytes", len(e.Email), len(e.AvatarURL))
		}
		okMail := strings.Repeat("m", core.MaxEmailBytes-len("@example.com")) + "@example.com"
		okPicture := "https://img/" + strings.Repeat("p", core.MaxAvatarURLBytes-len("https://img/"))
		e = signIn(t, svc, core.Claims{Issuer: issuer, Subject: "s-mail", EmailVerified: true, Email: okMail, Picture: okPicture}).User
		if e.Email != okMail || e.AvatarURL != okPicture {
			t.Errorf("email and avatar URL at the limit dropped: %+v", e)
		}

		// A group name over the limit is left out, never cut into another
		// group's name, and does not lock out its members.
		longGroup := "data" + strings.Repeat("x", core.MaxGroupNameBytes)
		okGroup := strings.Repeat("g", core.MaxGroupNameBytes)
		for _, sub := range []string{"s-g1", "s-g2"} {
			u := signIn(t, svc, claims(sub, sub, "ml", longGroup, huge, "bad\x00name", okGroup))
			if got := groupsOf(t, db, u.User.ID); !slices.Equal(got, []string{okGroup, "ml"}) {
				t.Errorf("%s: groups %d long, want ml and the group at the limit", sub, len(got))
			}
		}
		if n := count(t, db, &core.Group{}, "name LIKE ?", "data%"); n != 0 {
			t.Errorf("%d groups made from a long group name", n)
		}
	})
}
