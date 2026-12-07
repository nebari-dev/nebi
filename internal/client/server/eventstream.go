package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// eventStream writes a job's output as server-sent events. A chunk can end
// in the middle of a UTF-8 character; the stream holds those bytes back
// until the rest arrives, so every log event is whole text and its id is
// an offset the next request can resume from.
type eventStream struct {
	w  http.ResponseWriter
	rc *http.ResponseController
	// held are the bytes of an incomplete character at the end of the last
	// chunk, and next is the offset after them.
	held []byte
	next int64
}

// startEventStream sends the headers of an event stream.
func startEventStream(w http.ResponseWriter) *eventStream {
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	s := &eventStream{w: w, rc: http.NewResponseController(w)}
	s.flush()
	return s
}

func (s *eventStream) chunk(c jobs.LogChunk) error {
	if c.Skipped > 0 {
		// The held bytes are followed by a gap: they can never become a
		// whole character, so they go out as they are.
		if err := s.log(); err != nil {
			return err
		}
		start := c.Next - int64(len(c.Data))
		if err := s.event("skipped", strconv.FormatInt(start, 10), strconv.AppendInt(nil, c.Skipped, 10)); err != nil {
			return err
		}
	}
	// Bytes are held only after a chunk that ended inside a character, so
	// most chunks are used as they are, without a copy.
	data := c.Data
	if len(s.held) > 0 {
		data = append(s.held, c.Data...)
	}
	s.next = c.Next
	n := wholeRunes(data)
	s.held = append([]byte(nil), data[n:]...)
	if n == 0 {
		return nil
	}
	return s.logText(data[:n], s.next-int64(len(s.held)))
}

// log sends the held bytes, if any.
func (s *eventStream) log() error {
	if len(s.held) == 0 {
		return nil
	}
	text := s.held
	s.held = nil
	return s.logText(text, s.next)
}

// done sends the held bytes, then the done event with the final job. A
// write error means the client went away, and the response has started,
// so it is not reported.
func (s *eventStream) done(j api.Job) {
	if s.log() != nil {
		return
	}
	data, _ := json.Marshal(j)
	_ = s.event("done", "", data)
}

func (s *eventStream) logText(text []byte, next int64) error {
	data, _ := json.Marshal(string(text))
	return s.event("log", strconv.FormatInt(next, 10), data)
}

// event writes one event, in one write, and flushes it. data must hold no
// newline. A log event can be several MiB, so data is copied only once on
// the way out.
func (s *eventStream) event(name, id string, data []byte) error {
	idLine := ""
	if id != "" {
		idLine = "id: " + id + "\n"
	}
	if _, err := fmt.Fprintf(s.w, "%sevent: %s\ndata: %s\n\n", idLine, name, data); err != nil {
		return err
	}
	s.flush()
	return nil
}

func (s *eventStream) flush() {
	// A writer that cannot flush, such as a recorder in a test, sends the
	// events when the handler returns.
	_ = s.rc.Flush()
}

// wholeRunes returns the length of the longest prefix of b that does not
// end inside a UTF-8 character. Bytes that are not UTF-8 count as whole.
func wholeRunes(b []byte) int {
	for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			if utf8.FullRune(b[i:]) {
				return len(b)
			}
			return i
		}
	}
	return len(b)
}
