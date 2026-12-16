package apiconv

import (
	"errors"

	"github.com/nebari-dev/nebi/internal/client/api"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// ServerSubjects returns subjects as the API's: empty, never nil, for none.
func ServerSubjects(subjects []sdkserver.Subject) []api.ServerSubject {
	out := make([]api.ServerSubject, len(subjects))
	for i, s := range subjects {
		out[i] = serverSubject(s)
	}
	return out
}

func serverSubject(s sdkserver.Subject) api.ServerSubject {
	return api.ServerSubject{Kind: string(s.Kind), ID: s.ID, Name: s.Name}
}

func serverShare(s sdkserver.Share) api.ServerShare {
	return api.ServerShare{
		Subject: serverSubject(s.Subject),
		Role:    string(s.Role),
		GivenBy: api.ServerUser{ID: s.GivenBy.ID, Username: s.GivenBy.Username},
		GivenAt: s.GivenAt,
	}
}

// ServerAccess returns a as the body of GET /projects/{id}/access.
func ServerAccess(a *sdkserver.Access) api.ServerAccess {
	out := api.ServerAccess{
		ServerProjectID: a.ServerProjectID,
		Role:            string(a.Role),
		CanManage:       a.CanManage(),
		Shares:          make([]api.ServerShare, len(a.Shares)),
	}
	for i, s := range a.Shares {
		out.Shares[i] = serverShare(s)
	}
	return out
}

// ServerAccessWrite returns w as the body of PUT and DELETE
// /projects/{id}/access/{kind}/{subject_id}: share is false for a DELETE,
// whose answer names none.
func ServerAccessWrite(w *sdkserver.AccessWrite, share bool) api.ServerAccessWrite {
	out := api.ServerAccessWrite{Changed: w.Changed}
	if share {
		out.Share = new(serverShare(w.Share))
	}
	if w.PreviousRole != "" {
		out.PreviousRole = new(string(w.PreviousRole))
	}
	if w.Access != nil {
		out.Access = new(ServerAccess(w.Access))
	}
	return out
}

// ServerUserList returns p as the body of GET /server/users.
func ServerUserList(p *sdkserver.UserPage) api.ServerUserList {
	out := api.ServerUserList{Users: make([]api.ServerUser, len(p.Users)), NextCursor: p.NextCursor}
	for i, u := range p.Users {
		out.Users[i] = api.ServerUser{ID: u.ID, Username: u.Username}
	}
	return out
}

// ServerGroupList returns p as the body of GET /server/groups.
func ServerGroupList(p *sdkserver.GroupPage) api.ServerGroupList {
	out := api.ServerGroupList{Groups: make([]api.ServerGroup, len(p.Groups)), NextCursor: p.NextCursor}
	for i, g := range p.Groups {
		out.Groups[i] = api.ServerGroup{ID: g.ID, Name: g.Name}
	}
	return out
}

// accessNotFoundDetails say what the server does not have: the user or
// the group (subject_kind, subject_id), or the project
// (server_project_id). A local project that is not there is not_found with
// no details.
func accessNotFoundDetails(err error) map[string]any {
	var ae *sdkserver.AccessError
	if !errors.As(err, &ae) {
		return nil
	}
	if ae.SubjectKind != "" {
		return map[string]any{"subject_kind": string(ae.SubjectKind), "subject_id": ae.SubjectID}
	}
	return map[string]any{"server_project_id": ae.ServerProjectID}
}

// invalidParameterDetails name the parameter that is not valid, and its
// value when this machine refused it, as the handlers' invalid_parameter
// does.
func invalidParameterDetails(err error) map[string]any {
	var ae *sdkserver.AccessError
	if !errors.As(err, &ae) || ae.Parameter == "" {
		return nil
	}
	out := map[string]any{"parameter": ae.Parameter}
	if ae.Host == "" {
		out["value"] = ae.Value
	}
	return out
}
