// Package conform is the conform command: it turns TLC traces of the
// governance models into the Agda replay's script (internal/conform).
package conform

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/chrisguiney/cardano-continuum/internal/conform"
	"github.com/chrisguiney/cardano-continuum/internal/tla"
)

// Run reads the model config named by --cfg and each trace argument, and
// writes the replay script to --out (stdout when empty).
//
//	continuum conform [--model committee|hardfork] --cfg X.cfg [--out FILE] TRACE.json ...
func Run(_ context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("conform", flag.ContinueOnError)
	model := fs.String("model", "committee", "the model the traces are of: committee or hardfork")
	cfg := fs.String("cfg", "", "the model config the traces ran under")
	dst := fs.String("out", "", "the script to write; stdout when empty")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if *cfg == "" || fs.NArg() == 0 {
		return errors.New("conform: --cfg and at least one trace are required")
	}

	b, err := os.ReadFile(*cfg)
	if err != nil {
		return fmt.Errorf("conform: %w", err)
	}

	write, err := writer(*model, b)
	if err != nil {
		return fmt.Errorf("conform %s: %w", *cfg, err)
	}

	var traces []conform.Named
	for _, p := range fs.Args() {
		tr, err := readTrace(p)
		if err != nil {
			return fmt.Errorf("conform: %w", err)
		}
		name := strings.TrimSuffix(filepath.Base(*cfg), ".cfg") + "/" + strings.TrimSuffix(filepath.Base(p), ".json")
		traces = append(traces, conform.Named{Name: name, Trace: tr})
	}

	if *dst == "" {
		return write(out, traces)
	}

	f, err := os.Create(*dst)
	if err != nil {
		return fmt.Errorf("conform: %w", err)
	}

	if err := write(f, traces); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// writer is the script writer for model, with its constants from cfg.
func writer(model string, cfg []byte) (func(io.Writer, []conform.Named) error, error) {
	switch model {
	case "committee":
		c, err := conform.ParseConsts(cfg)
		if err != nil {
			return nil, err
		}
		return func(w io.Writer, ts []conform.Named) error { return conform.Write(w, c, ts) }, nil
	case "hardfork":
		c, err := conform.ParseForkConsts(cfg)
		if err != nil {
			return nil, err
		}
		return func(w io.Writer, ts []conform.Named) error { return conform.WriteFork(w, c, ts) }, nil
	}
	return nil, fmt.Errorf("unknown model %q", model)
}

func readTrace(p string) (tla.Trace, error) {
	f, err := os.Open(p)
	if err != nil {
		return tla.Trace{}, err
	}
	defer func() { _ = f.Close() }()

	tr, err := tla.ParseTrace(f)
	if err != nil {
		return tla.Trace{}, fmt.Errorf("trace %s: %w", p, err)
	}
	return tr, nil
}
