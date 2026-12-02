package history

// ProfileMix is one profile's decisions: how many actors made any, the
// count of each decision kind, and of each intent kind its agenda chose.
type ProfileMix struct {
	Profile string         `json:"profile"`
	Actors  int            `json:"actors"`
	Kinds   map[string]int `json:"kinds"`
	Intents map[string]int `json:"intents"`
}

// MixView is /api/decisions/mix: the decision counts of every profile, in
// profile order. Records the engine logs under no actor are left out.
type MixView struct {
	Profiles []ProfileMix `json:"profiles"`
}

// counts is one actor's decisions.
type counts struct {
	kinds, intents map[string]int
}
