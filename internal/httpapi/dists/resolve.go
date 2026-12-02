package dists

import (
	"bytes"
	"slices"
	"strings"

	"github.com/chrisguiney/cardano-continuum/internal/adversary"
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
	return resolve(hash, nil)
}

// ResolveAttacks is Resolve for a run with --attack: its header hashes the
// set with each attack's built-in profile added, so the plain sets never
// match it. attacks are the run's attack names.
func ResolveAttacks(hash []byte, attacks []adversary.Name) (string, profile.File, bool) {
	if len(attacks) == 0 {
		return "", profile.File{}, false
	}
	advs, err := adversary.Profiles(attacks...)
	if err != nil {
		return "", profile.File{}, false
	}
	return resolve(hash, advs)
}

// attacksOf names the attacks whose built-in profiles the actors run, in
// name order.
func attacksOf(profiles map[uint64]string) []adversary.Name {
	var out []adversary.Name
	for _, p := range profiles {
		rest, ok := strings.CutPrefix(p, adversary.ProfileName(""))
		if !ok {
			continue
		}
		if n, err := adversary.Parse(rest); err == nil && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

func resolve(hash []byte, extra []profile.Profile) (string, profile.File, bool) {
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
		f.Profiles = append(f.Profiles, extra...)
		if h, err := engine.FileHash(f); err == nil && bytes.Equal(h[:], hash) {
			return name, f, true
		}
	}
	return "", profile.File{}, false
}
