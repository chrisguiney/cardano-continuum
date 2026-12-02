// Package history keeps the bounded time series the charts read: the
// population by lifecycle state with births and deaths, each wallet's net
// ADA moved by confirmed payments, and each actor's decision counts. A Fold
// reads the log's records in order; every series is bounded, so a long run
// thins its older points rather than growing. It holds no lock: the caller
// serialises Add and the reads.
package history
