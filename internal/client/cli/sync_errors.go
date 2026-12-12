package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// errorCode returns the client API's code and details of err: those of an
// *APIError on the routed path, and those the client API's error table
// gives an SDK error in this process. The details are decoded from JSON
// on both paths, so they hold the same types. It returns "" for an error
// with no code.
func errorCode(err error) (string, map[string]any) {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Code, apiErr.Details
	}

	_, body, ok := apiconv.ErrorBody(err)
	if !ok {
		return "", nil
	}

	raw, jerr := json.Marshal(body.Details)
	if jerr != nil {
		return body.Code, nil
	}

	var details map[string]any
	_ = json.Unmarshal(raw, &details)

	return body.Code, details
}

// decodeDetails decodes the details of an error into v, one of the API's
// details types.
func decodeDetails(details map[string]any, v any) {
	raw, err := json.Marshal(details)
	if err != nil {
		return
	}

	_ = json.Unmarshal(raw, v)
}

// jobFailure is the error of a job of a sync that did not complete: for a
// failed job with a code, an *APIError with its code, message and details,
// which errors.Is matches to the SDK's error on both paths; otherwise
// jobOutcomeError's.
func jobFailure(what string, j jobs.Job) error {
	if j.Status != jobs.StatusFailed || j.ErrorCode == "" {
		return jobOutcomeError(what, j)
	}

	var details map[string]any
	if len(j.ErrorDetails) > 0 {
		_ = json.Unmarshal(j.ErrorDetails, &details)
	}

	return &APIError{Code: j.ErrorCode, Message: j.Error, Details: details}
}

// syncError is an error of a sync command with the command's own message,
// written from the error's code and details, and the SDK's or the client
// API's error underneath, for errors.Is.
type syncError struct {
	msg string
	err error
}

func (e *syncError) Error() string { return e.msg }
func (e *syncError) Unwrap() error { return e.err }

// explainSync returns err with a message that says what happened in the
// user's terms and what to do, for the errors of syncing a project and
// deleting a version; it prints what the message cannot hold, such as the
// versions a refused push is missing, to stderr. name is the project's
// name. Other errors are returned as they are, with withBusyHint's hint.
// Every value that came from a server or a version's files passes through
// terminalSafe.
func explainSync(err error, name string) error {
	code, details := errorCode(err)
	project := shellWord(name)

	switch code {
	case api.CodeNotLatest:
		var d api.NotLatestDetails
		decodeDetails(details, &d)
		printMissing(os.Stderr, "The server has versions this machine does not have:", d.Missing, d.MissingCount)

		return &syncError{err: err, msg: fmt.Sprintf("the server has %s this machine does not have, and takes only versions that build on its latest; "+
			"run 'nebi rebase %s' to record the unpushed versions again on top of them, then push, "+
			"or 'nebi pull %s --discard-unpushed' to discard the unpushed versions and take the server's",
			countVersions(max(d.MissingCount, len(d.Missing))), project, project)}
	case api.CodeDiverged:
		var d api.DivergedDetails
		decodeDetails(details, &d)
		printMissing(os.Stderr, "The server has versions this machine does not have:", d.Missing, d.MissingCount)

		return &syncError{err: err, msg: fmt.Sprintf("nothing was pulled: the server has %s this machine does not have, and this machine has %s that %s not on the server; "+
			"run 'nebi rebase %s' to record the unpushed versions again on top of the server's, "+
			"or 'nebi pull %s --discard-unpushed' to discard the unpushed versions and take the server's",
			countVersions(max(d.MissingCount, len(d.Missing))), countVersions(d.Unpushed), isAre(d.Unpushed), project, project)}
	case api.CodeTagConflict:
		var d api.TagConflictDetails
		decodeDetails(details, &d)

		return tagConflictError(err, d.Tags, project)
	case api.CodeVersionInstalled:
		return &syncError{err: err, msg: fmt.Sprintf("%v; uninstall it first with 'nebi project uninstall %s', or install another version", err, project)}
	case api.CodeVersionPublished:
		var d api.VersionPublishedDetails
		decodeDetails(details, &d)

		return &syncError{err: err, msg: fmt.Sprintf("version %s is published to %s; add --forget-publications to delete it anyway, "+
			"which forgets the publications and leaves what was published in the registries, or unpublish it first with 'nebi unpublish'",
			local.ShortID(d.VersionID), publicationRefs(d.Publications))}
	case api.CodeVersionServerOnly:
		id, _ := details["version_id"].(string)

		return &syncError{err: err, msg: fmt.Sprintf("version %s is on the server only, not on this machine; run 'nebi pull %s --version %s' to bring it here first",
			local.ShortID(id), project, local.ShortID(id))}
	case api.CodeNotLinked:
		return &syncError{err: err, msg: fmt.Sprintf("project %s is not linked to a project on the connected server; 'nebi push %s' creates one", terminalSafe(name), project)}
	case api.CodeServerNameTaken:
		return &syncError{err: err, msg: fmt.Sprintf("%v; push with --name <name> to create the server project under another name", err)}
	case api.CodeServerProjectGone:
		return &syncError{err: err, msg: fmt.Sprintf("%v; the server project was deleted. The versions stay on this machine", err)}
	case api.CodeServerDenied:
		return &syncError{err: err, msg: fmt.Sprintf("%v; ask the server project's owner for access", err)}
	}

	return withBusyHint(err, name)
}

// tagConflictError names each tag that was changed here and on the server.
func tagConflictError(err error, tags []api.TagSync, project string) error {
	return &syncError{err: err, msg: fmt.Sprintf("tags were changed here and on the server: %s; "+
		"push again from a terminal to be asked about each, or run 'nebi pull %s --reset-tags', which puts every tag changed here where the server has it",
		tagStates(tags), project)}
}

// takeServerTag says how to put one tag here where the server has it,
// leaving the other tags changed here as they are.
func takeServerTag(t api.TagSync, project string) string {
	if t.ServerVersionID == "" {
		return fmt.Sprintf("'nebi project version tag %s %s --remove %s' removes it here as the server did",
			local.ShortID(t.VersionID), project, shellWord(t.Name))
	}

	return fmt.Sprintf("'nebi project version tag %s %s --add %s --move' puts it here where the server has it (pull that version first if it is not here)",
		local.ShortID(t.ServerVersionID), project, shellWord(t.Name))
}

// tagStates lists tags with where each is here and on the server.
func tagStates(tags []api.TagSync) string {
	parts := make([]string, len(tags))
	for i, t := range tags {
		parts[i] = fmt.Sprintf("%s (here %s, on the server %s)", terminalSafe(t.Name), versionOrNone(t.VersionID), versionOrNone(t.ServerVersionID))
	}

	return strings.Join(parts, ", ")
}

func versionOrNone(id string) string {
	if id == "" {
		return "none"
	}

	return local.ShortID(id)
}

// publicationRefs lists the references of publications.
func publicationRefs(pubs []api.VersionPublication) string {
	parts := make([]string, len(pubs))
	for i, p := range pubs {
		parts[i] = terminalSafe(p.Host + "/" + p.Repository + ":" + p.Tag)
	}

	return strings.Join(parts, ", ")
}

// printMissing prints the server's versions that this machine does not
// have: who pushed each, when, its description and the requested packages
// it changed. count is how many there are, which can be more than list
// holds.
func printMissing(w io.Writer, title string, list []api.MissingVersion, count int) {
	if len(list) == 0 {
		return
	}

	fmt.Fprintln(w, title)

	for _, m := range list {
		fmt.Fprintf(w, "  %s  pushed by %s on %s: %s\n", local.ShortID(m.ID), orDash(terminalSafe(m.PushedBy)),
			m.PushedAt.Local().Format(time.DateTime), orDash(terminalSafe(oneLine(m.Description))))

		var changes []string
		for _, c := range []struct {
			what string
			list []string
		}{{"added", m.Added}, {"removed", m.Removed}, {"changed", m.Changed}} {
			if len(c.list) > 0 {
				changes = append(changes, c.what+" "+safeJoin(c.list))
			}
		}

		if len(changes) > 0 {
			fmt.Fprintf(w, "           %s\n", strings.Join(changes, "; "))
		}
	}

	if count > len(list) {
		fmt.Fprintf(w, "  and %d more\n", count-len(list))
	}
}

// countVersions is "1 version" or "n versions".
func countVersions(n int) string {
	if n == 1 {
		return "1 version"
	}

	return fmt.Sprintf("%d versions", n)
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}

	return "are"
}

// prompter asks yes or no questions on stdin, one line each. It reads
// stdin through one buffer, so the answers to several questions can come
// in one write.
type prompter struct {
	in *bufio.Reader
}

func newPrompter(stdin io.Reader) *prompter { return &prompter{in: bufio.NewReader(stdin)} }

// ask prints question and reports whether the answer is y or Y.
func (p *prompter) ask(question string) bool {
	fmt.Fprintf(os.Stderr, "%s [y/N] ", question)

	answer, _ := p.in.ReadString('\n')
	a := strings.TrimSpace(answer)

	return a == "y" || a == "Y"
}
