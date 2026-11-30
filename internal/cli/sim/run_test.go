package sim

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/chrisguiney/cardano-continuum/internal/eventlog"
	"github.com/chrisguiney/cardano-continuum/internal/store"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

// run dispatches the commands these tests drive, as the binary does.
func run(ctx context.Context, args []string, out io.Writer) error {
	switch args[0] {
	case "run":
		return Run(ctx, args[1:], out)
	case "replay":
		return Replay(ctx, args[1:], out)
	}
	return fmt.Errorf("unknown command %q", args[0])
}

// A fake run writes its log as it goes rather than holding every record in
// memory until the end, so a run stopped part way leaves the records it made
// on disk. A log held in memory is lost when the stop cancels its write-out.
func TestFakeRunLogOnDiskBeforeEnd(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	dir := filepath.Join(t.TempDir(), "run")
	args := []string{"run", "--fake", "--epochs", "100000", "--seed", "7", "--wallets", "20", "--epoch-slots", "120", "--out", dir}
	if err := run(ctx, args, io.Discard); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("run err = %v, want the deadline", err)
	}
	l, err := eventlog.Open(filepath.Join(dir, "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	if l.LastSeq() == 0 {
		t.Fatal("events.log is empty after the run was stopped")
	}
}

// A run stopped part way, or still running, must already have named its
// genesis actors in the store: serve reads their names, roles and profiles
// from nowhere else. A store checkpointed only when the run ends is empty
// until then, and stays empty when the run is stopped.
func TestFakeRunStoresActorsBeforeEnd(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	dir := filepath.Join(t.TempDir(), "run")
	args := []string{"run", "--fake", "--epochs", "100000", "--seed", "7", "--wallets", "20", "--epoch-slots", "120", "--out", dir}
	if err := run(ctx, args, io.Discard); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("run err = %v, want the deadline", err)
	}
	db, err := store.Open(context.Background(), filepath.Join(dir, "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.Actors(context.Background(), store.ActorQuery{SortBy: "id", Limit: store.MaxLimit})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) < 20 {
		t.Fatalf("store holds %d actors after the run was stopped, want at least the 20 genesis wallets", len(rows))
	}
	for _, r := range rows {
		if r.Profile == "" || r.Name == "" {
			t.Fatalf("actor %d has name %q, profile %q", r.ID, r.Name, r.Profile)
		}
	}
}
