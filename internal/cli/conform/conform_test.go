package conform

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/goleak"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestRequiresConfigAndTraces(t *testing.T) {
	t.Parallel()
	if err := Run(context.Background(), nil, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "--cfg") {
		t.Fatalf("no flags: err = %v", err)
	}
}

// A dumped trace of the committee model becomes a script named after the
// config and the trace file.
func TestWritesScriptFromTrace(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	trace := filepath.Join(dir, "walk-7.json")
	body := `{"vars":["obs"],"counterexample":{"state":[[1,{"obs":{"op":"none"}}],` +
		`[2,{"obs":{"op":"block","tx":{"kind":"auth","seat":1,"choice":"-"}}}]],` +
		`"action":[[[1,{}],{"name":"ONext"},[2,{}]]]}}`
	if err := os.WriteFile(trace, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	cfg := "../../../models/specs/committee/Committee.cfg"
	if err := Run(context.Background(), []string{"--cfg", cfg, trace}, &out); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(out.String(), "trace Committee/walk-7\nblock auth 1 -\n") {
		t.Fatalf("script:\n%s", out.String())
	}
}

func TestRejectsUnknownModel(t *testing.T) {
	t.Parallel()
	cfg := "../../../models/specs/committee/Committee.cfg"
	err := Run(context.Background(), []string{"--model", "utxo", "--cfg", cfg, "x.json"}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "unknown model") {
		t.Fatalf("err = %v", err)
	}
}
