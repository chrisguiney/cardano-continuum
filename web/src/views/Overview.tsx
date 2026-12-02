import { count, short, simTime, wallTime } from "../lib/format";
import { forkLine, versionText } from "../lib/governance";
import { usePoll } from "../lib/hooks";
import type { Snapshot } from "../lib/types";
import { VIEW_BLURB } from "../lib/help";
import { cn } from "../lib/utils";
import { ErrorNote, Grid, Heading, Muted, Note, Panel, Stat, Stats, Subheading, Title } from "./common";
import { Blurb } from "./fields";
import { lazy, Suspense } from "react";

// Recharts is most of the bundle; loading it apart lets the stats paint first.
const AdaChart = lazy(() => import("./charts").then((m) => ({ default: m.AdaChart })));
const Population = lazy(() => import("./historycharts").then((m) => ({ default: m.Population })));

function Breakdown({ title, items }: { title: string; items: Record<string, number> }) {
  const entries = Object.entries(items).sort((a, b) => b[1] - a[1]);
  const max = Math.max(...entries.map((e) => e[1]), 1);
  return (
    <Panel>
      <Subheading className="mt-0">{title}</Subheading>
      {entries.length === 0 && <Note>None yet.</Note>}
      <ul>
        {entries.map(([k, v]) => (
          <li key={k} className="my-1 grid grid-cols-[5rem_1fr_3rem] items-center gap-2 sm:grid-cols-[8rem_1fr_4rem]">
            <span className="truncate" title={k}>{k}</span>
            <span className="h-3 overflow-hidden rounded bg-muted"><span className="block h-full bg-chart-a" style={{ width: `${(v / max) * 100}%` }} /></span>
            <span className="text-right tabular-nums">{count(v)}</span>
          </li>
        ))}
      </ul>
    </Panel>
  );
}

/** EpochClock is the run's simulated time with, when known, the real time it corresponds to beneath it. */
export function EpochClock({ simMs, wallMs }: { simMs: number; wallMs?: number }) {
  return (
    <>
      <span className="block">sim time {simTime(simMs)}</span>
      {wallMs !== undefined && <span className="block">wall {wallTime(wallMs)}</span>}
    </>
  );
}

export function Overview() {
  const { data: s, error } = usePoll<Snapshot>("/api/overview", 2000);
  return (
    <>
      <Title>Overview</Title>
      <Blurb text={VIEW_BLURB.overview!} />
      <ErrorNote error={error} />
      {!s && !error && <Note>Loading…</Note>}
      {s && (
        <>
          <Stats>
            <Stat help="Slot number of the newest block. A slot is one tick of the chain clock." label="Tip slot" value={s.tip ? count(s.tip.slot) : "none"} sub={s.tip ? short(s.tip.hash, 12) : "no block yet"} />
            <Stat help="A fixed run of slots; stake and rewards are recalculated at its end. Below it, the simulated time since the network's start and, on a live network, the real UTC time of the newest event." label="Epoch" value={s.epoch === null ? "unknown" : String(s.epoch)} sub={<EpochClock simMs={s.sim_time_ms} wallMs={s.wall_time_ms} />} />
            <Stat help="Transactions confirmed per second of simulated time." label="Tx per second" value={s.tx_per_sec.toFixed(2)} sub={`${s.submit_per_sec.toFixed(2)} submitted/s`} />
            <Stat help="Blocks made so far; a rollback replaces recent blocks with a different branch." label="Blocks" value={count(s.blocks)} sub={`${count(s.rollbacks)} rollbacks`} />
            <Stat help="Simulated participants alive in the run." label="Actors" value={count(s.population.total)} />
            <Stat help="The Cardano protocol version in force; a hard fork moves it (a scheduled fork proposes itself; the hard_fork scenario on the Controls page forces one)." label="Protocol version" value={versionText(s.protocol_version)} sub={s.scheduled_fork || s.pending_fork ? forkLine(s.pending_fork, s.scheduled_fork) : undefined} />
          </Stats>
          <Panel>
            <Heading>ADA accounting</Heading>
            <Suspense fallback={<div className="h-[140px]" />}><AdaChart a={s.ada} /></Suspense>
            <Note>
              {count(s.txs.confirmed)} of {count(s.txs.submitted)} submissions confirmed; {count(s.txs.retries)} retries, {count(s.txs.refused)} refused,{" "}
              {count(s.txs.released)} released, {count(s.txs.gave_up)} gave up, {count(s.txs.skipped)} skipped.
            </Note>
          </Panel>
          <Panel aria-labelledby="h-population">
            <Heading id="h-population">Population over time</Heading>
            <Suspense fallback={<div className="h-[480px]" />}><Population /></Suspense>
          </Panel>
          <Grid>
            <Breakdown title="Population by profile" items={s.population.by_profile} />
            <Breakdown title="Population by state" items={s.population.by_state} />
          </Grid>
          <Panel>
            <Heading>Invariants</Heading>
            <ul className="flex flex-wrap gap-x-6 gap-y-2">
              {s.invariants.map((i) => (
                <li key={i.name} className="flex items-center gap-1.5">
                  <span className={cn("inline-grid size-6 place-items-center rounded-full font-bold text-background", i.ok ? "bg-ok" : "bg-destructive")} aria-hidden="true">{i.ok ? "✓" : "✗"}</span>
                  <span>{i.name}</span>
                  <span className="sr-only">{i.ok ? "holding" : "violated"}</span>
                  {i.detail && <Muted> {i.detail}</Muted>}
                </li>
              ))}
            </ul>
          </Panel>
        </>
      )}
    </>
  );
}
