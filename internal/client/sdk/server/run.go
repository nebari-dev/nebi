package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// Run's timer (https://github.com/nebari-dev/nebi/issues/733, "Refresh and
// automatic pull").
const (
	// runEvery is how often Run refreshes the linked projects of the
	// connected server (assumption 25 of
	// https://github.com/nebari-dev/nebi/issues/733).
	runEvery = time.Minute
	// runMaxEvery is the longest Run waits between two rounds while the
	// server cannot be reached or keeps failing: the wait doubles after
	// each such round, up to this.
	runMaxEvery = 16 * time.Minute
)

// errRunning: Run was called while it runs already in this process.
var errRunning = errors.New("server: Run is already running in this process")

// roundEnd is how a round of Run ended, which sets the wait before the
// next one.
type roundEnd int

const (
	// roundDone: every link was tried, or there was nothing to refresh.
	roundDone roundEnd = iota
	// roundUnreachable: the server could not be reached. The round
	// stopped there, and the wait grows.
	roundUnreachable
	// roundFailing: the server answered, and did not serve the round: it
	// answered 429 (the round stopped there), or every refresh of the
	// round failed with an error that is not about one project. The wait
	// grows as for roundUnreachable.
	roundFailing
)

// Run refreshes the linked projects of the connected server on a timer
// and submits pull jobs, until ctx ends; it then returns nil. Only the
// process that owns the database calls it, once: a second call while one
// runs returns an error at once.
//
// A round runs when Run starts, then a minute after the end of the
// previous one, and at once after a successful Connect or sign-in in this
// process. A round reads the stored connection, and makes no network call
// when there is none or its credentials have expired (AuthExpired): an
// expired connection stops the refreshes until the user signs in again.
// Otherwise it refreshes, one at a time, every link to the connected
// server whose status is ok; a link the server answered gone or denied is
// skipped until another refresh (one the user asks for, a push, a pull,
// a connect or a refresh of the server project list) sets it back to ok.
// After each refresh that succeeds, a project that is behind, or that has
// a tag that changed on the server only, gets a pull job, the job a pull
// the user asks for gets (Pull, without ResetTags, so no tag changed here
// is touched), unless a push or a pull of the project is pending or
// running. A project that is diverged gets nothing, and GetSync reports it
// diverged with the missing versions. A pull installs nothing and writes no
// file.
//
// A failed refresh changes nothing in the copy and does not stop the
// round, except when the server cannot be reached, the credentials have
// expired, the connection was replaced or removed, or the server answered
// 429 (too many requests): the round stops there. A server that cannot be
// reached doubles the wait before the next round, up to 16 minutes, and so
// does a server that answers and fails: one that answered 429, whose
// Retry-After is waited at least (up to 16 minutes), and one that failed
// every refresh of the round with an error that is not about one project,
// such as a 500 or an answer the spec rules out. A project that is gone or
// denied, or whose version this machine rejected, is about that project
// alone and slows nothing down. The next round that refreshes a project
// sets the wait back to a minute. Only Run's pacing depends on this: a 500
// or a 429 does not make the server unreachable for the rest of the SDK.
//
// Refreshes, pushes, pulls and unlinks may run at the same time, here or
// in another process: a link that is gone when its turn comes is skipped.
// Errors are logged to Options.Logger, and none ends Run.
func (s *Service) Run(ctx context.Context) error {
	if s.local == nil {
		return errNoLocal
	}
	if !s.running.CompareAndSwap(false, true) {
		return errRunning
	}
	defer s.running.Store(false)
	wait := s.runInterval
	for {
		// The round that starts now covers a connect that came before it,
		// so it drops the wake of one; a connect during the round wakes Run
		// for another.
		select {
		case <-s.wake:
		default:
		}
		end, retryAfter := s.runRound(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if end == roundUnreachable || end == roundFailing {
			wait = min(max(wait*2, retryAfter), s.runMaxInterval)
		} else {
			wait = s.runInterval
		}
		select {
		case <-ctx.Done():
			return nil
		case <-s.wake:
		case <-s.after(wait):
		}
	}
}

// wakeRun makes Run start a round at once, or as soon as its current round
// ends. It never blocks.
func (s *Service) wakeRun() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// runRound is one round of Run. It returns how the round ended, and, for
// a round a 429 stopped, the wait the server asked for in its Retry-After
// (0 for none).
func (s *Service) runRound(ctx context.Context) (roundEnd, time.Duration) {
	db := s.db.WithContext(ctx)
	conn, err := readConnection(db)
	switch {
	case errors.Is(err, ErrNotConnected):
		return roundDone, 0
	case err != nil:
		s.logger.Warn("automatic pull: reading the server connection", "error", err)
		return roundDone, 0
	case conn.AuthExpired:
		return roundDone, 0
	}
	c, err := s.connected(ctx)
	if err != nil {
		return s.roundStopped(ctx, err), 0
	}
	if c.conn.ID != conn.ID {
		// Replaced since the read above: the connect wakes Run again.
		return roundDone, 0
	}
	var links []ProjectLink
	if err := db.Where("server_url = ? AND status = ?", conn.URL, linkOK).Order("id").Find(&links).Error; err != nil {
		s.logger.Warn("automatic pull: reading the links", "error", err)
		return roundDone, 0
	}
	hint := &retryHint{}
	ctx = context.WithValue(ctx, retryHintKey{}, hint)
	// served counts the refreshes the server served: those that succeeded,
	// and those that failed for one project only. failed counts the others.
	served, failed := 0, 0
	for i := range links {
		link := &links[i]
		if ctx.Err() != nil {
			return roundDone, 0
		}
		// A connect that replaced the connection, or a disconnect, ends the
		// round; a connect wakes Run for a round on the new one.
		if now, err := readConnection(db); err != nil || now.ID != conn.ID {
			return roundDone, 0
		}
		// Another process may have marked the link gone or denied, or
		// removed it, since the list was read.
		if current, err := linkByID(db, link.ID); err != nil || current == nil || current.Status != linkOK {
			continue
		}
		err := s.refreshLink(ctx, c, link)
		var se *ServerError
		switch {
		case ctx.Err() != nil:
			return roundDone, 0
		case errors.Is(err, ErrUnreachable), errors.Is(err, ErrAuthExpired), errors.Is(err, ErrNotConnected):
			return s.roundStopped(ctx, err), 0
		case errors.Is(err, ErrNotLinked), errors.Is(err, local.ErrNotFound):
			// Unlinked or deleted since the links were read.
			continue
		case errors.As(err, &se) && se.Status == http.StatusTooManyRequests:
			// The server asks for fewer requests: the round stops here.
			s.logger.Warn("automatic pull: the server asks to slow down", "server", c.host, "retry_after", hint.get())
			return roundFailing, hint.get()
		case errors.Is(err, ErrServerProjectGone), errors.Is(err, ErrForbidden), errors.Is(err, ErrVersionRejected):
			// About this project alone (a gone or denied link is marked
			// so). The copy is as it was; the other projects go on.
			served++
			s.logger.Warn("automatic pull: refreshing a project", "project", link.ProjectID, "server", c.host, "error", err)
			continue
		case err != nil:
			// The server failed, or sent something this machine refuses.
			// The copy is as it was; the other projects go on.
			failed++
			s.logger.Warn("automatic pull: refreshing a project", "project", link.ProjectID, "server", c.host, "error", err)
			continue
		}
		served++
		s.autoPull(ctx, link)
	}
	if failed > 0 && served == 0 {
		return roundFailing, 0
	}
	return roundDone, 0
}

// retryHint holds the longest wait a 429 asked for in its Retry-After
// header during one round of Run. The round puts it in the context of its
// requests (retryHintKey), and the HTTP client fills it (noteRetryAfter).
type retryHint struct {
	mu    sync.Mutex
	after time.Duration
}

// retryHintKey is the context key of a round's *retryHint.
type retryHintKey struct{}

func (h *retryHint) get() time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.after
}

// noteRetryAfter records the Retry-After header of a 429, value, in the
// *retryHint of ctx, when there is one: a number of seconds, or an HTTP
// date, read against now. A value that is neither, or in the past, is
// ignored, and a wait is capped at runMaxEvery, the longest Run waits.
func noteRetryAfter(ctx context.Context, value string, now time.Time) {
	h, ok := ctx.Value(retryHintKey{}).(*retryHint)
	if !ok {
		return
	}
	var d time.Duration
	value = strings.TrimSpace(value)
	if secs, err := strconv.ParseInt(value, 10, 64); err == nil {
		d = time.Duration(min(max(secs, 0), int64(runMaxEvery/time.Second))) * time.Second
	} else if at, err := http.ParseTime(value); err == nil {
		d = min(at.Sub(now), runMaxEvery)
	}
	if d <= 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.after = max(h.after, d)
}

// roundStopped is the end of a round that err stopped.
func (s *Service) roundStopped(ctx context.Context, err error) roundEnd {
	switch {
	case ctx.Err() != nil, errors.Is(err, ErrNotConnected), errors.Is(err, ErrAuthExpired):
		// Nothing to do until the user connects or signs in again; the
		// connection says so.
		return roundDone
	case errors.Is(err, ErrUnreachable):
		return roundUnreachable
	}
	s.logger.Warn("automatic pull: the server connection", "error", err)
	return roundDone
}

// autoPull submits a pull job of the link's project when it needs one: it
// is behind, or a tag changed on the server only. It reads only this
// machine's database before it submits.
func (s *Service) autoPull(ctx context.Context, link *ProjectLink) {
	v, err := s.loadView(ctx, link.ProjectID)
	if err != nil {
		if !errors.Is(err, local.ErrNotFound) {
			s.logger.Warn("automatic pull: reading a project", "project", link.ProjectID, "error", err)
		}
		return
	}
	if v.link == nil || v.link.ID != link.ID || !needsPull(v) {
		return
	}
	job, err := s.Pull(ctx, PullRequest{ProjectID: link.ProjectID})
	switch {
	case err == nil:
		s.logger.Info("automatic pull: pulling a project", "project", link.ProjectID, "job", job.ID)
	case errors.Is(err, local.ErrProjectBusy), errors.Is(err, ErrNotLinked), errors.Is(err, local.ErrNotFound),
		errors.Is(err, ErrNotConnected), ctx.Err() != nil:
		// A push or a pull of the project is pending or running already,
		// or the project, its link or the connection went meanwhile.
	default:
		s.logger.Warn("automatic pull: submitting a pull", "project", link.ProjectID, "error", err)
	}
}

// needsPull reports whether an automatic pull has something to bring down
// onto the project: it is behind, or it is in sync or ahead and a tag
// changed on the server only, on a version this machine has (a pull
// brings down no other). A diverged project, and one whose link is gone or
// denied, never needs one.
func needsPull(v *syncView) bool {
	switch v.projectState() {
	case StateBehind:
		return true
	case StateInSync, StateAhead:
		for _, t := range v.tagStates() {
			if t.State != TagChangedOnServer {
				continue
			}
			if _, here := v.here[t.ServerVersionID]; here || t.ServerVersionID == "" {
				return true
			}
		}
	}
	return false
}
