package artifact

// The most characters (Unicode code points, as JSON Schema's maxLength
// counts them) the text fields of a version and of a publication record
// may have. The client refuses to record a version over them and the
// server refuses to store one, so a client never records a version that
// no server accepts. Each bound is far above what a real project has, and
// keeps what a list of versions or a refused push returns small: a page of
// 500 versions holds at most 500 authors and descriptions.
const (
	// MaxAuthorLen bounds a version's author: a name a client chose, such
	// as a user name. Operating system user names have at most 32
	// characters, and people's names far fewer than 256.
	MaxAuthorLen = 256
	// MaxDescriptionLen bounds a version's description: a note shown next
	// to the version in lists, like the summary of a commit. 4096
	// characters are several screens of text. A page of 500 versions then
	// holds at most 8 MiB of descriptions, and a refused push, which lists
	// up to 100 versions, under 2 MiB.
	MaxDescriptionLen = 4096
	// MaxRegistryHostLen bounds the registry host of a publication
	// record: a DNS name has at most 253 characters, and a port adds at
	// most 6 (":65535").
	MaxRegistryHostLen = 259
	// MaxRepositoryLen bounds the repository of a publication record.
	// Registries cap a repository name at 255 or 256 characters; the bound
	// leaves room for one that does not.
	MaxRepositoryLen = 1024
	// MaxRegistryTagLen bounds the tag of a publication record: the OCI
	// distribution spec's tag grammar allows 128 characters, and
	// registries refuse longer tags.
	MaxRegistryTagLen = 128
	// MaxDigestLen bounds the digest of a publication record: an
	// algorithm, ":" and the encoded hash, 71 characters for sha256 and 135
	// for sha512.
	MaxDigestLen = 256
)
