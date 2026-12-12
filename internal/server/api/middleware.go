package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/nebari-dev/nebi/internal/server/core"
)

// middleware is one step of the chain every request goes through.
type middleware struct {
	name string
	wrap func(http.Handler) http.Handler
}

// chain is the middleware of every request, outermost first, in the order
// https://github.com/nebari-dev/nebi/issues/737 gives under "Router and
// middleware": recover from a panic, limit the body, log the request, set
// the security headers, authenticate. The router comes after them.
func (s *Server) chain() []middleware {
	return []middleware{
		{"recover", s.recoverPanics},
		{"limit_body", s.limitBody},
		{"log", s.logRequests},
		{"security_headers", securityHeaders},
		{"authenticate", s.authenticate},
	}
}

// statusRecorder remembers the status a handler wrote.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (rec *statusRecorder) WriteHeader(status int) {
	if rec.status == 0 {
		rec.status = status
	}
	rec.ResponseWriter.WriteHeader(status)
}

func (rec *statusRecorder) Write(b []byte) (int, error) {
	if rec.status == 0 {
		rec.status = http.StatusOK
	}
	return rec.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the writer below.
func (rec *statusRecorder) Unwrap() http.ResponseWriter { return rec.ResponseWriter }

// recoverPanics answers a panic with a 500 internal_error and logs the
// panic and its stack. The panic is not returned. http.ErrAbortHandler is
// passed on, as net/http uses it to abort a response on purpose.
func (s *Server) recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w}
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v == http.ErrAbortHandler {
				panic(v)
			}
			s.logger.LogAttrs(r.Context(), slog.LevelError, "panic while serving a request",
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Any("panic", v),
				slog.String("stack", string(debug.Stack())),
			)
			if rec.status != 0 {
				// The response has begun: all that is left is to cut it.
				panic(http.ErrAbortHandler)
			}
			writeErrorResponse(rec, internalError(fmt.Errorf("panic: %v", v)))
		}()
		next.ServeHTTP(rec, r)
	})
}

// limitBody refuses a body over the server's limit with a 413
// body_too_large, without reading it: at once when its Content-Length is
// over the limit, and otherwise when a handler reads past the limit, which
// http.MaxBytesReader stops.
//
// A request refused at once never reaches logRequests, which comes after
// this middleware in the design's order, so its log line is written here,
// in the same shape. It has no user ID, as authentication has not run.
func (s *Server) limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > s.bodyLimit {
			start := time.Now()
			s.errors.write(w, r, errBodyTooLarge)
			s.logRequest(r, http.StatusRequestEntityTooLarge, start, "")
			return
		}
		if r.Body != nil && r.Body != http.NoBody {
			r.Body = http.MaxBytesReader(w, r.Body, s.bodyLimit)
		}
		next.ServeHTTP(w, r)
	})
}

// requestLog is what a request's log line learns from the middleware after
// the logger: the authenticate middleware sets the user ID.
type requestLog struct {
	userID string
}

type requestLogKey struct{}

// logRequests logs one line per request, when it ends: the method, the
// path, the status, the duration and the user ID. It never logs the
// token, the query string or the body. A request whose handler panics is
// logged with status 500, the response recoverPanics writes.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		info := &requestLog{}
		rec := &statusRecorder{ResponseWriter: w}
		completed := false
		defer func() {
			status := rec.status
			switch {
			case !completed:
				status = http.StatusInternalServerError
			case status == 0:
				status = http.StatusOK
			}
			s.logRequest(r, status, start, info.userID)
		}()
		next.ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), requestLogKey{}, info)))
		completed = true
	})
}

// logRequest writes the log line of a request that started at start and
// was answered with status.
func (s *Server) logRequest(r *http.Request, status int, start time.Time, userID string) {
	s.logger.LogAttrs(r.Context(), slog.LevelInfo, "request",
		slog.String("method", r.Method),
		slog.String("path", r.URL.Path),
		slog.Int("status", status),
		slog.Duration("duration", time.Since(start)),
		slog.String("user_id", userID),
	)
}

// setSecurityHeaders sets the headers every response has.
func setSecurityHeaders(h http.Header) {
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
}

// securityHeaders sets X-Content-Type-Options: nosniff and Cache-Control:
// no-store on every response.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w.Header())
		next.ServeHTTP(w, r)
	})
}

type callerKey struct{}

// callerFrom returns the caller the authenticate middleware put in ctx.
// Every operation that is not public has one.
func callerFrom(ctx context.Context) (core.Caller, error) {
	c, ok := ctx.Value(callerKey{}).(core.Caller)
	if !ok {
		return core.Caller{}, internalError(errors.New("no caller in the request: the operation is public, or the authenticate middleware did not run"))
	}
	return c, nil
}

// authenticate works out who the caller is, for every route that is not
// public, before the route's handler runs, and puts the caller in the
// request's context. A request that is not a route is left to the router,
// which answers 404 or 405.
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		op, ok := s.router.lookup(r)
		if !ok || op.public {
			next.ServeHTTP(w, r)
			return
		}
		caller, err := s.auth.authenticate(r)
		if err != nil {
			s.errors.write(w, r, err)
			return
		}
		if info, ok := r.Context().Value(requestLogKey{}).(*requestLog); ok {
			info.userID = caller.User.ID.String()
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), callerKey{}, caller)))
	})
}
