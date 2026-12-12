package local

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"gorm.io/gorm"
)

// ChangeTag sets, moves and removes a tag only from where the caller read
// it, and runs Then in the transaction of the change: an error from Then
// undoes it.
func TestChangeTag(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	p, v1 := h.newProject("tags", false)
	v2 := pulledOn(&v1.ID, "second", "bob", time.Date(2026, 12, 3, 9, 30, 0, 0, time.UTC))
	if _, err := h.svc.RecordPulledVersion(ctx, p.ID, v2, nil); err != nil {
		t.Fatal(err)
	}
	tags := func() map[string]string { return h.versions.tagsOf(t, p.ID) }
	var ran []string
	// then records where tx has the tag when Then runs: after the change.
	then := func(tx *gorm.DB) error {
		var tags []ProjectTag
		if err := tx.Where("project_id = ? AND name = ?", p.ID, "stable").Find(&tags).Error; err != nil {
			return err
		}
		at := ""
		if len(tags) > 0 {
			at = tags[0].VersionID
		}
		ran = append(ran, at)
		return nil
	}

	// Set, move, set again where it is, and remove.
	steps := []struct {
		from, to string
		want     map[string]string
	}{
		{"", v1.ID, map[string]string{"stable": v1.ID}},
		{v1.ID, v2.ID, map[string]string{"stable": v2.ID}},
		{v2.ID, v2.ID, map[string]string{"stable": v2.ID}},
		{v2.ID, "", map[string]string{}},
	}
	for i, st := range steps {
		if err := h.svc.ChangeTag(ctx, ChangeTagRequest{ProjectID: p.ID, Name: "stable", From: st.from, To: st.to, Then: then}); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		if got := tags(); !reflect.DeepEqual(got, st.want) {
			t.Fatalf("step %d: tags %v, want %v", i, got, st.want)
		}
	}
	if !reflect.DeepEqual(ran, []string{v1.ID, v2.ID, v2.ID, ""}) {
		t.Fatalf("Then ran for %v", ran)
	}

	// A tag that is not where the caller read it stays, and Then does not
	// run.
	if err := h.svc.ChangeTag(ctx, ChangeTagRequest{ProjectID: p.ID, Name: "stable", From: "", To: v1.ID}); err != nil {
		t.Fatal(err)
	}
	ran = nil
	for _, req := range []ChangeTagRequest{
		{ProjectID: p.ID, Name: "stable", From: v2.ID, To: ""},
		{ProjectID: p.ID, Name: "stable", From: "", To: v2.ID},
		{ProjectID: p.ID, Name: "nightly", From: v1.ID, To: v2.ID},
	} {
		req.Then = then
		if err := h.svc.ChangeTag(ctx, req); !errors.Is(err, ErrTagChanged) {
			t.Fatalf("ChangeTag(%+v) = %v, want ErrTagChanged", req, err)
		}
	}
	if len(ran) != 0 || !reflect.DeepEqual(tags(), map[string]string{"stable": v1.ID}) {
		t.Fatalf("refused changes ran Then %v or changed the tags %v", ran, tags())
	}

	// An error from Then undoes the change.
	boom := errors.New("boom")
	err := h.svc.ChangeTag(ctx, ChangeTagRequest{ProjectID: p.ID, Name: "stable", From: v1.ID, To: v2.ID, Then: func(*gorm.DB) error { return boom }})
	if !errors.Is(err, boom) || !reflect.DeepEqual(tags(), map[string]string{"stable": v1.ID}) {
		t.Fatalf("ChangeTag with a failing Then = %v, tags %v", err, tags())
	}

	// Refusals: names, an unknown version, an unknown project.
	for _, c := range []struct {
		req  ChangeTagRequest
		want error
	}{
		{ChangeTagRequest{ProjectID: p.ID, Name: "latest", From: "", To: v1.ID}, ErrInvalidTag},
		{ChangeTagRequest{ProjectID: p.ID, Name: "Latest", From: v1.ID, To: ""}, ErrInvalidTag},
		{ChangeTagRequest{ProjectID: p.ID, Name: "bad tag", From: "", To: v1.ID}, ErrInvalidTag},
		{ChangeTagRequest{ProjectID: p.ID, Name: "other", From: "", To: "0123456789abcdef"}, ErrNotFound},
		{ChangeTagRequest{ProjectID: p.ID, Name: "stable", From: v1.ID, To: "0123456789abcdef"}, ErrNotFound},
	} {
		if err := h.svc.ChangeTag(ctx, c.req); !errors.Is(err, c.want) {
			t.Fatalf("ChangeTag(%+v) = %v, want %v", c.req, err, c.want)
		}
	}
	other := *p
	other.ID[0] ^= 0xff
	if err := h.svc.ChangeTag(ctx, ChangeTagRequest{ProjectID: other.ID, Name: "stable", To: v1.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ChangeTag of an unknown project = %v", err)
	}
	if !reflect.DeepEqual(tags(), map[string]string{"stable": v1.ID}) {
		t.Fatalf("refused changes changed the tags: %v", tags())
	}
}
