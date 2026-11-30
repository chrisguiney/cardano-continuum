package market

import (
	"math"

	"github.com/chrisguiney/cardano-continuum/internal/profile"
)

// Fall is ADA/USD's recent move as a wallet's panic reads it
// (profile.Panic): the log return over the window to Step, and the step
// returns' moving sd as of the step before the window, floored, so a
// crash is measured against the volatility before it.
type Fall struct {
	// Step is the step the fall is read at.
	Step int `json:"step"`
	// Short is the log return over the window: negative is a fall.
	Short float64 `json:"short"`
	// Sigma is the sd of one step's return the trigger scales by.
	Sigma float64 `json:"sigma"`
	// Window is the window in steps.
	Window int `json:"window"`
}

// Past reports whether the fall is beyond k sds of the window's return:
// Short < -k Sigma sqrt(Window).
func (f Fall) Past(k float64) bool {
	return f.Window > 0 && f.Short < -k*f.Sigma*math.Sqrt(float64(f.Window))
}

// walkSD is one step's sd of the walk: news, noise and jumps over dt
// hours, which add because they are independent. The regime's drift and
// the pull move a step by far less than a shock of sqrt(dt) and are left
// out, as lab/market/split.py step_sd does. The trading clock
// (profile.ADAPath.Activity) leaves it alone: its variance multiplier has
// mean 1, so the thinning's calm sd, the panic's floor and the attention's
// unit read the clocked walk's unconditional sd, as the lab's do.
func walkSD(a profile.ADAPath, dt float64) float64 {
	jumps := a.JumpRate * (a.JumpSD*a.JumpSD + a.JumpMean*a.JumpMean)
	return math.Sqrt((a.NewsVol*a.NewsVol + a.NoiseVol*a.NoiseVol + jumps) * dt)
}
