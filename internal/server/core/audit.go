package core

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// Action is the action of an audit entry, "<kind>.<verb>". Every write of
// core writes an entry with one of these, and writeAudit refuses any other,
// so the parts that add writes do not invent spellings. The table is the
// action table of https://github.com/nebari-dev/nebi/issues/737.
type Action string

// The actions.
const (
	// ActionUserCreate: a token is seen for the first time, or the built-in
	// user is created.
	ActionUserCreate Action = "user.create"
	// ActionUserUpdate: a token changes the user's username, email or
	// avatar.
	ActionUserUpdate Action = "user.update"
	// ActionGroupCreate: a token lists a group the server has not seen.
	ActionGroupCreate Action = "group.create"
	// ActionGroupMemberAdd and ActionGroupMemberRemove: a token changes the
	// user's groups.
	ActionGroupMemberAdd    Action = "group.member_add"
	ActionGroupMemberRemove Action = "group.member_remove"

	// Written by https://github.com/nebari-dev/nebi/issues/733.

	// ActionProjectCreate: the first push of a project, which also gives
	// the pusher Owner.
	ActionProjectCreate Action = "project.create"
	// ActionVersionPush: a version is pushed.
	ActionVersionPush Action = "version.push"
	// ActionTagSet, ActionTagMove and ActionTagRemove: a tag is set on the
	// server, moved to another version or removed.
	ActionTagSet    Action = "tag.set"
	ActionTagMove   Action = "tag.move"
	ActionTagRemove Action = "tag.remove"
	// ActionPublicationSet and ActionPublicationRemove: a publication
	// record is set, moved to another version or removed.
	ActionPublicationSet    Action = "publication.set"
	ActionPublicationRemove Action = "publication.remove"

	// Written by https://github.com/nebari-dev/nebi/issues/734.

	// ActionProjectDelete: a project is deleted.
	ActionProjectDelete Action = "project.delete"

	// Written by https://github.com/nebari-dev/nebi/issues/742.

	// ActionShareGive, ActionShareChange and ActionShareRemove: a user or a
	// group is given a role on a project, has its role changed, or has its
	// share removed, Owner included. The target is the project, and the
	// details name the subject and hold the old and the new role.
	ActionShareGive   Action = "share.give"
	ActionShareChange Action = "share.change"
	ActionShareRemove Action = "share.remove"
)

// knownActions are the actions writeAudit accepts.
var knownActions = map[Action]bool{
	ActionUserCreate:        true,
	ActionUserUpdate:        true,
	ActionGroupCreate:       true,
	ActionGroupMemberAdd:    true,
	ActionGroupMemberRemove: true,
	ActionProjectCreate:     true,
	ActionVersionPush:       true,
	ActionTagSet:            true,
	ActionTagMove:           true,
	ActionTagRemove:         true,
	ActionPublicationSet:    true,
	ActionPublicationRemove: true,
	ActionProjectDelete:     true,
	ActionShareGive:         true,
	ActionShareChange:       true,
	ActionShareRemove:       true,
}

// The kinds of an audit entry's target.
const (
	TargetUser    = "user"
	TargetGroup   = "group"
	TargetProject = "project"
)

// auditTarget is what an entry is about. Name is kept in the entry because
// the target may be gone when the entry is read.
type auditTarget struct {
	Kind string
	ID   string
	Name string
}

func userTarget(u User) auditTarget {
	return auditTarget{Kind: TargetUser, ID: u.ID.String(), Name: u.Username}
}

func groupTarget(g Group) auditTarget {
	return auditTarget{Kind: TargetGroup, ID: g.ID.String(), Name: g.Name}
}

// Details are the details of an audit entry: the IDs and names involved
// and, for a change, a Change for each value that changed. Values are
// marshalled to JSON. They never hold a token or a manifest.
type Details map[string]any

// Change is the old and the new value of something an entry changed.
type Change struct {
	Old any `json:"old"`
	New any `json:"new"`
}

// forbiddenDetailWords are words no key of an entry's details may contain,
// once normalizeDetailKey has made it lowercase with no separators: an
// entry never holds a token or a manifest. It is a guard against a
// mistake, not a proof, and values are not checked.
var forbiddenDetailWords = []string{
	"token", "bearer", "authorization", "jwt", "secret", "password",
	"manifest", "pixitoml", "pixilock",
}

// detailKeySeparators removes ".", "-", "_" and " " from a detail key.
var detailKeySeparators = strings.NewReplacer(".", "", "-", "", "_", "", " ", "")

// normalizeDetailKey is k lowercased with ".", "-", "_" and " " removed, so
// "pixi.lock", "Pixi-Lock", "pixi_lock", "pixi lock" and "PixiLock" are
// all "pixilock".
func normalizeDetailKey(k string) string {
	return detailKeySeparators.Replace(strings.ToLower(k))
}

// writeAudit writes one audit entry in t, the transaction of the change it
// records, so that if it fails the change rolls back with it. It is the
// only function that writes an entry. The time is the Service's clock, in
// UTC.
func writeAudit(t tx, actor uuid.UUID, action Action, target auditTarget, details Details) error {
	if !knownActions[action] {
		return fmt.Errorf("audit: unknown action %q", action)
	}
	if target.Kind == "" || target.ID == "" {
		return fmt.Errorf("audit: %s has no target", action)
	}
	if details == nil {
		details = Details{}
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return fmt.Errorf("audit: details of %s: %w", action, err)
	}
	if key := forbiddenDetailKey(raw); key != "" {
		return fmt.Errorf("audit: details of %s have the key %q: an entry never holds a token or a manifest", action, key)
	}
	e := AuditEntry{
		ID:         uuid.New(),
		At:         t.now(),
		ActorID:    actor,
		Action:     string(action),
		TargetKind: target.Kind,
		TargetID:   target.ID,
		TargetName: target.Name,
		Details:    string(raw),
	}
	if err := t.Create(&e).Error; err != nil {
		return fmt.Errorf("audit: writing %s: %w", action, err)
	}
	return nil
}

// forbiddenDetailKey returns the first key, at any depth of the JSON
// object raw, that contains a forbidden word once normalized, or "".
func forbiddenDetailKey(raw []byte) string {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return ""
	}
	var walk func(v any) string
	walk = func(v any) string {
		switch v := v.(type) {
		case map[string]any:
			for k, inner := range v {
				nk := normalizeDetailKey(k)
				for _, w := range forbiddenDetailWords {
					if strings.Contains(nk, w) {
						return k
					}
				}
				if found := walk(inner); found != "" {
					return found
				}
			}
		case []any:
			for _, inner := range v {
				if found := walk(inner); found != "" {
					return found
				}
			}
		}
		return ""
	}
	return walk(v)
}
