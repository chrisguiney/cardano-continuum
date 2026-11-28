import { useMemo, useState } from "react";
import { ada, count, simTime } from "../lib/format";
import { VIEW_BLURB } from "../lib/help";
import { usePoll } from "../lib/hooks";
import { bids, bounds, currencies, dashFor, flowRows, indexed, linePath, shareRows, splitShare, type Series } from "../lib/markets";
import type { DexView } from "../lib/extypes";
import type { MarketsView, PeopleView } from "../lib/types";
import { flowCurrencies, flowSeries, outShare } from "../lib/people";
import { HUMAN_HELP } from "../lib/humanhelp";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { EmptyRow, ErrorNote, Heading, Link, Muted, Note, Stat, Stats, TableFrame, Title } from "./common";
import { Addr } from "./exparts";
import { Blurb, HelpTip } from "./fields";

const W = 720;
const H = 200;
/** SWATCH are the chart tokens, cycled when there are more lines than tokens. */
const SWATCH = ["var(--chart-a)", "var(--chart-b)", "var(--chart-c)"];

/** Chart draws lines of series in one box, with the drawdown window shaded when given. */
function Chart({ series, label, shade }: { series: Series[]; label: string; shade?: [number, number] }) {
  const box = bounds(series);
  if (!box) return <Note>No quotes yet.</Note>;
  const sx = (x: number) => (box.x1 === box.x0 ? 0 : ((x - box.x0) / (box.x1 - box.x0)) * W);
  return (
    <figure className="my-2">
      <svg viewBox={`0 0 ${W} ${H}`} role="img" aria-label={label} className="h-auto w-full rounded-md border bg-card">
        {shade && shade[1] > shade[0] && (
          <rect x={sx(shade[0])} y={0} width={Math.max(1, sx(shade[1]) - sx(shade[0]))} height={H} fill="var(--muted)" />
        )}
        {series.map((s, i) => (
          <path key={s.label} d={linePath(s.points, box, W, H)} fill="none" stroke={SWATCH[i % SWATCH.length]} strokeWidth={1.5}
            strokeDasharray={dashFor(i, SWATCH.length)} />
        ))}
      </svg>
      <figcaption className="mt-1 flex flex-wrap gap-3 text-xs text-muted-foreground">
        {series.map((s, i) => (
          <span key={s.label} className="inline-flex items-center gap-1">
            <svg width="16" height="4" aria-hidden="true">
              <line x1="0" y1="2" x2="16" y2="2" stroke={SWATCH[i % SWATCH.length]} strokeWidth={2} strokeDasharray={dashFor(i, SWATCH.length)} />
            </svg>
            {s.label}
          </span>
        ))}
        <span>
          {box.y0.toPrecision(3)} to {box.y1.toPrecision(3)}, {simTime(box.x0)} to {simTime(box.x1)}
        </span>
      </figcaption>
    </figure>
  );
}

/** FiatFlows is the humans' money moving into and out of ADA, per currency. */
function FiatFlows() {
  const { data } = usePoll<PeopleView>("/api/people", 5000);
  const fs = useMemo(() => data?.flows ?? [], [data]);
  const codes = useMemo(() => flowCurrencies(fs), [fs]);
  const [cur, setCur] = useState("");
  if (codes.length === 0) return null;
  const shown = codes.includes(cur) ? cur : codes[0]!;
  const out = outShare(fs, shown);
  return (
    <>
      <Heading>Fiat flows <HelpTip id="mk-fiat" label="fiat flows" text={HUMAN_HELP.fiat!.help} /></Heading>
      <Muted>
        The humans' own money in {shown}, per five minutes: pay in, bills out, and what went into ADA, split between purchases from
        income and buys the wallets' agendas chose, against what sales brought back.
        {out === null ? "" : ` ${(100 * out).toFixed(0)}% of paydays were out of work.`}
      </Muted>
      <label className="block text-sm">
        Currency{" "}
        <select className="rounded-md border bg-background px-2 py-1" value={shown} onChange={(e) => setCur(e.target.value)}>
          {codes.map((c) => <option key={c} value={c}>{c}</option>)}
        </select>
      </label>
      <Chart series={flowSeries(fs, shown)} label={`Fiat flows in ${shown}`} />
    </>
  );
}

/** Liquidity is the on-chain market pool: its reserves, price and who holds its shares. It shows nothing without the chain explorer. */
function Liquidity() {
  const { data } = usePoll<DexView>("/api/explorer/dex", 5000);
  const p = data?.pools[0];
  if (!data) return null;
  return (
    <>
      <Heading>Liquidity pool</Heading>
      <Muted>
        The constant-product ADA/token market script users and trading wallets trade at. Depositors get shares in proportion to
        what they add; a share redeems for its part of both reserves, and the opening locked a minimum no one holds.
      </Muted>
      {!p && <Note>No pool is open yet.</Note>}
      {p && (
        <>
          <Stats>
            <Stat label="ADA reserve" value={ada(p.ada)} />
            <Stat label="Token reserve" value={count(p.tokens)} />
            <Stat label="Price" value={`${(p.price / 1_000_000).toPrecision(4)} ADA`} sub="per token" />
            <Stat label="Shares" value={count(p.shares)} sub={`${count(p.holders.length)} holders`} />
          </Stats>
          <TableFrame>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Holder</TableHead><TableHead className="text-right">Shares</TableHead><TableHead className="text-right">Part</TableHead>
                  <TableHead className="text-right">Redeems ADA</TableHead><TableHead className="text-right">Redeems tokens</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {shareRows(p).map((r) => (
                  <TableRow key={r.address ?? r.label}>
                    <TableCell>
                      {r.actor !== undefined ? <Link to={`/actors/${r.actor}`}>{r.label}</Link> : r.address ? <Addr value={r.address} /> : <Muted>{r.label}</Muted>}
                    </TableCell>
                    <TableCell className="text-right tabular-nums">{count(r.shares)}</TableCell>
                    <TableCell className="text-right tabular-nums">{(100 * r.part).toFixed(2)}%</TableCell>
                    <TableCell className="text-right tabular-nums">{ada(r.lovelace)}</TableCell>
                    <TableCell className="text-right tabular-nums">{count(r.tokens)}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </TableFrame>
        </>
      )}
    </>
  );
}

export function Markets() {
  const { data, error } = usePoll<MarketsView>("/api/markets", 5000);
  const quotes = useMemo(() => data?.quotes ?? [], [data]);
  const codes = useMemo(() => currencies(quotes), [quotes]);
  const [cur, setCur] = useState("");
  const shown = cur || codes[0] || "";
  const d = data?.drawdown;
  const window: [number, number] | undefined = d && d.depth < 0 ? [d.peak_at, d.trough_at] : undefined;
  const flows = flowRows(data?.flows ?? []);
  const share = d ? splitShare(d.hodlers, d.sellers) : null;
  const last = quotes[quotes.length - 1];
  return (
    <>
      <Title>Markets</Title>
      <Blurb text={VIEW_BLURB.markets!} />
      <ErrorNote error={error} />
      {data && quotes.length === 0 && <Note>This run has no market: its profile file has no markets section.</Note>}
      <Stats>
        <Stat label="ADA/USD" value={last ? last.ada.toFixed(4) : "–"} sub={last ? `at ${simTime(last.at)}` : undefined} />
        <Stat label="Largest drawdown" value={d && d.depth < 0 ? `${(100 * d.depth).toFixed(1)}%` : "none"}
          sub={window ? `${simTime(window[0])} to ${simTime(window[1])}` : undefined} />
        <Stat label="Held in it" value={d ? count(d.hodlers) : "–"} sub="wallets under water that never sold" />
        <Stat label="Sold in it" value={d ? count(d.sellers) : "–"} sub={share === null ? undefined : `${(100 * share).toFixed(0)}% of those under water`} />
      </Stats>

      <Heading>ADA in each currency</Heading>
      {data?.seeded && <Muted>Rates seeded from a snapshot dated {data.seeded}.</Muted>}
      <Muted>Mid rate rebased to 100 at the first quote; the shaded span is the largest ADA/USD drawdown.</Muted>
      <Chart series={indexed(quotes, codes)} label="ADA mid rate per currency, rebased to 100" shade={window} />

      <Heading>Exchange bids</Heading>
      <label className="text-sm">
        Currency{" "}
        <select className="rounded-md border bg-background px-2 py-1" value={shown} onChange={(e) => setCur(e.target.value)}>
          {codes.map((c) => <option key={c} value={c}>{c}</option>)}
        </select>
      </label>
      <Chart series={bids(quotes, shown)} label={`Each exchange's bid for ADA in ${shown}`} />

      <Heading>Flows by exchange</Heading>
      <TableFrame>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Exchange</TableHead><TableHead className="text-right">Buys</TableHead><TableHead className="text-right">ADA bought</TableHead>
              <TableHead className="text-right">Sells</TableHead><TableHead className="text-right">ADA sold</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {flows.map((f) => (
              <TableRow key={f.exchange}>
                <TableCell>{f.exchange}</TableCell>
                <TableCell className="text-right tabular-nums">{count(f.buys)}</TableCell>
                <TableCell className="text-right tabular-nums">{ada(f.bought)}</TableCell>
                <TableCell className="text-right tabular-nums">{count(f.sells)}</TableCell>
                <TableCell className="text-right tabular-nums">{ada(f.sold)}</TableCell>
              </TableRow>
            ))}
            {flows.length === 0 && <EmptyRow cols={5}>No trade has settled yet.</EmptyRow>}
          </TableBody>
        </Table>
      </TableFrame>

      <FiatFlows />

      <Liquidity />

      <Heading>Births by currency</Heading>
      <TableFrame>
        <Table>
          <TableHeader>
            <TableRow><TableHead>Currency</TableHead><TableHead className="text-right">Wallets born</TableHead></TableRow>
          </TableHeader>
          <TableBody>
            {Object.entries(data?.births ?? {}).sort().map(([c, n]) => (
              <TableRow key={c}><TableCell>{c}</TableCell><TableCell className="text-right tabular-nums">{count(n)}</TableCell></TableRow>
            ))}
            {Object.keys(data?.births ?? {}).length === 0 && <EmptyRow cols={2}>No wallet born yet.</EmptyRow>}
          </TableBody>
        </Table>
      </TableFrame>
    </>
  );
}
