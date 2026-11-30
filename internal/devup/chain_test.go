package devup

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// chainKubectl answers require_one_chain from files under POOL_DIR: pods
// lists "name impl" lines, logs-<pod> is the pod's node log and exec-<pod>
// is what a command run in it prints (a missing file fails the exec).
const chainKubectl = `#!/usr/bin/env bash
while [ $# -gt 0 ]; do
  case "$1" in
    --context|-n|-c) shift 2 ;;
    get) cat "$POOL_DIR/pods"; exit 0 ;;
    logs) cat "$POOL_DIR/logs-$2" 2>/dev/null; exit 0 ;;
    exec) cat "$POOL_DIR/exec-$2" 2>/dev/null; exit ;;
    *) shift ;;
  esac
done
exit 0
`

// chainPool is one pool pod as the stub serves it.
type chainPool struct {
	name, impl string
	forged     int    // blocks the pool's log says it forged
	tip        string // block number, empty for no answer
}

func chainRun(t *testing.T, pools []chainPool) (string, bool) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("kubectl", chainKubectl)
	var list strings.Builder
	cardano, dingo := 0, 0
	for _, p := range pools {
		list.WriteString(p.name + " " + p.impl + "\n")
		var log strings.Builder
		for range p.forged {
			if p.impl == "dingo" {
				log.WriteString(`level=INFO msg="forge timing" slot=7 outcome=forged adopted=true` + "\n")
			} else {
				log.WriteString(`{"data":{"kind":"TraceForgedBlock"},"ns":"Forge.Loop.ForgedBlock"}` + "\n")
			}
		}
		if p.impl == "dingo" {
			// A forged block the chain did not adopt is not counted.
			log.WriteString(`level=INFO msg="forge timing" slot=9 outcome=forged adopted=false` + "\n")
			dingo++
		} else {
			cardano++
		}
		write("logs-"+p.name, log.String())
		if p.tip == "" {
			continue
		}
		if p.impl == "dingo" {
			write("exec-"+p.name, "# TYPE cardano_node_metrics_blockNum_int gauge\ncardano_node_metrics_blockNum_int{network=\"devnet\"} "+p.tip+"\ncardano_node_metrics_slotNum_int{network=\"devnet\"} 900\n")
		} else {
			write("exec-"+p.name, `{"block": `+p.tip+`, "epoch": 1, "slot": 900}`+"\n")
		}
	}
	write("pods", list.String())

	cmd := exec.CommandContext(t.Context(), "bash", "-c", `source "$UP"; require_one_chain`)
	cmd.Env = append(os.Environ(),
		"UP=../../hack/up.sh", "CONTEXT=test", "NAMESPACE=ns",
		"POOLS="+strconv.Itoa(cardano), "DINGO_POOLS="+strconv.Itoa(dingo),
		"CONTINUUM_REGISTRY=registry.example/c", "IMAGES="+filepath.Join(dir, "pods"),
		"K_BIN="+filepath.Join(dir, "kubectl"), "POOL_DIR="+dir,
	)
	out, err := cmd.CombinedOutput()
	return string(out), err == nil
}

// require_one_chain counts dingo pools' adopted blocks with the
// cardano-nodes' and holds every pool's tip, dingo's too, within k: a dingo
// pool that forks off or stops answering fails the deploy.
func TestRequireOneChainChecksDingoPools(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed")
		}
	}
	for _, tc := range []struct {
		name  string
		dingo [2]string // the dingo pools' tips
		ok    bool
		want  string
	}{
		{"agree", [2]string{"30", "28"}, true, "one chain: tips 28..31, 12 blocks forged"},
		{"dingo forked", [2]string{"30", "20"}, false, "tips differ by 11 blocks"},
		{"dingo silent", [2]string{"30", ""}, false, "3 of 4 pools report a tip"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, ok := chainRun(t, []chainPool{
				{"pool-a", "cardano-node", 5, "31"},
				{"pool-b", "cardano-node", 5, "30"},
				{"pool-c", "dingo", 1, tc.dingo[0]},
				{"pool-d", "dingo", 1, tc.dingo[1]},
			})
			if ok != tc.ok || !strings.Contains(out, tc.want) {
				t.Fatalf("ok = %v, want %v and output naming %q:\n%s", ok, tc.ok, tc.want, out)
			}
		})
	}
}
