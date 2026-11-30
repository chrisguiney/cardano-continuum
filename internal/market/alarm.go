package market

// Alarm is a wallet's panic state: armed, or fired at the step it last
// panicked at. A fired alarm re-arms once the refractory time has passed
// and its trigger has cleared, so a wallet panics at most once per run of
// steps its trigger holds through (profile.Panic). The zero value is
// armed.
type Alarm struct {
	// Fired is set from a panic until the alarm re-arms.
	Fired bool `json:"fired,omitzero"`
	// At is the step of the panic that fired it.
	At int `json:"at,omitzero"`
}

// Armed reports whether a triggered wallet would panic.
func (a Alarm) Armed() bool { return !a.Fired }

// Fire records a panic at step.
func (a *Alarm) Fire(step int) { a.Fired, a.At = true, step }

// Rearm re-arms a fired alarm at step when refractory steps have passed
// since it fired and the wallet is not triggered. Reading the alarm again
// at the same step changes nothing.
func (a *Alarm) Rearm(step int, triggered bool, refractory int) {
	if a.Fired && !triggered && step-a.At >= refractory {
		*a = Alarm{}
	}
}
