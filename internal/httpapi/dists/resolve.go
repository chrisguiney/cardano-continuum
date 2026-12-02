package dists

import (
	"bytes"

	"github.com/chrisguiney/cardano-continuum/internal/engine"
	"github.com/chrisguiney/cardano-continuum/internal/profile"
	shipped "github.com/chrisguiney/cardano-continuum/profiles"
)

// shippedNames are the profile sets continuum ships.
var shippedNames = append([]string{"m1", "m3"}, shipped.Fitted...)

// Resolve finds the shipped profile set whose hash is hash, the hash a
// log's header carries (eventlog.HeaderBody.ProfileHash). A run of a file
// of its own resolves to nothing.
func Resolve(hash []byte) (string, profile.File, bool) {
	if len(hash) == 0 {
		return "", profile.File{}, false
	}

	for _, name := range shippedNames {
		raw, err := shipped.Named(name)
		if err != nil {
			continue
		}
		f, err := profile.ParseFile(bytes.NewReader(raw))
		if err != nil {
			continue
		}
		if h, err := engine.FileHash(f); err == nil && bytes.Equal(h[:], hash) {
			return name, f, true
		}
	}
	return "", profile.File{}, false
}
