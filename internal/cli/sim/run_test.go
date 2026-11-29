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
