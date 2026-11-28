#!/usr/bin/env bash
# Replays TLC traces of the governance models against the executable formal
# ledger spec (models/conform/README.md).
#
# For every config of specs/committee, and every HardFork*.cfg of
# specs/governance-change, it runs the model under its observing wrapper
# (conform/CommitteeObs.tla, conform/HardForkObs.tla: the model with a
# history variable naming what each step decided) under TLC 1.8.0, the jar
# with -dumpTrace:
#   - a passing config: WALKS random simulation walks (seeds 1..WALKS), each
#     to the run's last epoch; every step in them is one the model allows;
#   - a *Bug.cfg: the counterexample for the property it names, ending in
#     the step the model forbids.
# `continuum conform` turns the traces into one script, and the pinned
# image (models/conform/Dockerfile) replays it: every block must pass the
# spec's LEDGER rule, every refusal and proposal must get the verdict the
# model's ledger gave, and every boundary must ratify, remove and enact as
# the model did. Any disagreement fails the run. First the image must fail
# conform/testdata/negative.script, a script of known disagreements, on
# every one of them: a replay that cannot disagree checks nothing.
#
# Usage: scripts/conform.sh [WALKS]   (from models/; default 10 walks)
# CONFORM_IMAGE names the image to build and run (default
# continuum-conform:local). TLC runs one at a time under the runner's lock.
set -euo pipefail
exec </dev/null

walks="${1:-10}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
repo="$(cd "$root/.." && pwd)"
image="${CONFORM_IMAGE:-continuum-conform:local}"
jar="$root/.tools/tla2tools-1.8.0.jar"

[[ -f "$jar" ]] || { echo "conform: $jar missing; run make models-install" >&2; exit 2; }
command -v docker >/dev/null || { echo "conform: docker is required" >&2; exit 2; }

lock="${TLC_LOCK:-${TMPDIR:-/tmp}/continuum-tlc.lock}"
work="$(mktemp -d "${TMPDIR:-/tmp}/conform.XXXXXX")"
release() {
  rm -rf "$work"
  if [[ "$(cat "$lock/pid" 2>/dev/null)" == "$$" ]]; then rm -rf "$lock"; fi
}
trap release EXIT
for ((i = 0; ; i++)); do
  mkdir "$lock" 2>/dev/null && break
  holder="$(cat "$lock/pid" 2>/dev/null || true)"
  if [[ -n "$holder" ]] && ! kill -0 "$holder" 2>/dev/null; then rm -rf "$lock"; continue; fi
  (( i < 3600 )) || { echo "conform: TLC lock $lock held by ${holder:-?}" >&2; exit 2; }
  sleep 1
done
echo $$ >"$lock/pid"

docker build -q -t "$image" "$root/conform" >/dev/null

neg="$root/conform/testdata/negative.script"
want="$(sed -n 's/^# disagreements: //p' "$neg")"
if docker run --rm -i "$image" <"$neg" >"$work/neg.out" 2>&1; then
  echo "conform: the replay accepted $neg" >&2
  exit 1
fi
if ! grep -q " $want disagreements\$" "$work/neg.out"; then
  echo "conform: $neg: want $want disagreements" >&2
  cat "$work/neg.out" >&2
  exit 1
fi

mkdir -p "$work/java"

# tlc CFG TRACE [extra TLC options]: one TLC run of $obs in $model; it
# must end in a violation, whose trace lands in TRACE.
tlc() {
  local cfg="$1" trace="$2"
  shift 2
  if ! (cd "$model" && JAVA_TOOL_OPTIONS="-Djava.io.tmpdir=$work/java" TLA2TOOLS_JAR="$jar" \
      "$root/bin/tlc" -noGenerateSpecTE -workers 1 -metadir "$work/states" \
      -dumpTrace json "$trace" "$@" -config "$cfg" "$obs.tla" >"$work/tlc.out" 2>&1); then
    :
  fi
  if [[ ! -s "$trace" ]]; then
    echo "conform: no trace from $(basename "$cfg") $*" >&2
    tail -20 "$work/tlc.out" >&2
    exit 1
  fi
}

# wrap CFG INVARIANT: the config under OSpec, checking INVARIANT only.
wrap() {
  sed -e 's/^SPECIFICATION Spec$/SPECIFICATION OSpec/' -e '/^INVARIANTS/,$d' "$1"
  printf 'INVARIANTS\n    %s\n' "$2"
}

: >"$work/script"
(cd "$repo" && go build -o "$work/continuum" ./cmd/continuum)

# replay KIND SPECDIR MODULE OBS CFG...: traces of each config into the script.
replay() {
  local kind="$1" dir="$2" module="$3"
  obs="$4"
  shift 4
  model="$work/$kind"
  mkdir -p "$model"
  cp "$dir/$module.tla" "$root/conform/$obs.tla" "$model/"
  for cfg in "$@"; do
    local name traces=()
    name="$(basename "$cfg" .cfg)"
    if [[ "$name" == *Bug ]]; then
      prop="$(sed -n 's/^\\\* *EXPECT: *\([^ ]*\).*/\1/p' "$cfg" | head -1)"
      [[ -n "$prop" ]] || prop="$(sed -n '/^INVARIANTS/,$p' "$cfg" | sed -n '2s/^ *//p')"
      wrap "$cfg" "$prop" >"$model/$name.cfg"
      tlc "$model/$name.cfg" "$work/$name-$prop.json"
      traces+=("$work/$name-$prop.json")
    else
      wrap "$cfg" Stop >"$model/$name.cfg"
      for ((s = 1; s <= walks; s++)); do
        tlc "$model/$name.cfg" "$work/$name-walk$s.json" -simulate num=1000000 -depth 400 -seed "$s"
        traces+=("$work/$name-walk$s.json")
      done
    fi
    "$work/continuum" conform --model "$kind" --cfg "$cfg" "${traces[@]}" >>"$work/script"
    echo "conform: $name: ${#traces[@]} traces"
  done
}

replay committee "$root/specs/committee" Committee CommitteeObs "$root/specs/committee"/*.cfg
replay hardfork "$root/specs/governance-change" HardFork HardForkObs "$root/specs/governance-change"/HardFork*.cfg

docker run --rm -i "$image" <"$work/script"
