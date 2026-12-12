package server

import "time"

// ShortenHTTPTimeouts sets the read header timeout and the time a request
// has to be answered after the read timeout, which are 10 seconds and a
// minute, so tests can see them pass. Call it before any Run, from
// TestMain.
func ShortenHTTPTimeouts(header, writeGrace time.Duration) {
	readHeaderTimeout = header
	writeTimeoutGrace = writeGrace
}
