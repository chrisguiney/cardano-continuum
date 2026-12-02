// Package dists is the Distributions page's read model: every probability
// distribution a run's profile set samples from, with its family and
// parameters, beside values the run actually drew.
//
// It never draws. The samples are values the log or the store already
// holds: a Fold reads payment amounts (Submitted), dormancy lengths
// (Transition), ADA/USD log returns (Quote) and each human's household
// (HumanBorn) in log order. Build adds what only the store holds: each
// actor's traits from its identity row, the profile of a genesis actor
// (which the log never spawns) and a genesis human's household. The
// models come from the shipped profile set whose hash the log's header
// carries (Resolve). It holds no lock: the caller serialises Add and
// Build.
package dists
