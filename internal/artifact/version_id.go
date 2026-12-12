package artifact

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"time"
)

// VersionInputs is everything a version ID covers.
type VersionInputs struct {
	// Base is the ID of the version this one is recorded on; nil for the
	// first version of a project.
	Base *string
	// Manifest and Lock are the version's pixi.toml and pixi.lock.
	Manifest string
	Lock     string
	Author   string
	// CreatedAt counts in Unix microseconds: finer precision and the time
	// zone play no part.
	CreatedAt time.Time
}

// VersionID computes the ID of a version: the SHA-256, in hex, of its
// base version ID, pixi.toml, pixi.lock, author and creation time in Unix
// microseconds. Like a git commit, it covers history as well as content,
// so an unchanged copy of an older version gets an ID of its own.
//
// The client computes it once, when it records a version, and stores it.
// The server computes it again from the fields a pushed version carries
// and refuses the version when the IDs differ, so both sides must call
// this function. The content hash of the same version, which covers only
// pixi.toml and pixi.lock, is contenthash.Hash(Manifest, Lock).
func VersionID(in VersionInputs) string {
	baseID := ""
	if in.Base != nil {
		baseID = *in.Base
	}
	h := sha256.New()
	// Each field is length-prefixed, so no two different inputs encode to
	// the same bytes.
	for _, f := range []string{baseID, in.Manifest, in.Lock, in.Author, strconv.FormatInt(in.CreatedAt.UnixMicro(), 10)} {
		fmt.Fprintf(h, "%d:%s", len(f), f)
	}
	return hex.EncodeToString(h.Sum(nil))
}
