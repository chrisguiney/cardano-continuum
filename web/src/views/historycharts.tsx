import { useState } from "react";
import { censusSeries, mixProfiles, mixSlices, valueSeries, vitalSeries } from "../lib/history";
import { usePoll } from "../lib/hooks";
import type { Series } from "../lib/markets";
import type { CensusView, MarketPoint, MarketsView, MixView } from "../lib/types";
import { DonutChart, SeriesChart, StepBars } from "./charts";
import { ErrorNote, Grid, Note, Subheading } from "./common";
import { SelectField } from "./fields";

/** PopulationPanel is the population by lifecycle state, then its births and deaths, over simulated time. */
export function PopulationPanel({ v }: { v: CensusView }) {
  return (
    <>
      <SeriesChart series={censusSeries(v)} label="Actors by lifecycle state" empty="No actors have changed state yet." />
      <Note>Actors in each state at the end of each step. Genesis actors count from their first state change.</Note>
      <StepBars series={vitalSeries(v)} label="Births and deaths per step" empty="No births or deaths yet." />
      <Note>A birth is an actor spawned during the run; a death is a move to abandoned, retired or expired.</Note>
    </>
  );
}

/** Population polls /api/population. */
export function Population() {
  const { data, error } = usePoll<CensusView>("/api/population", 10_000);
  return (
    <>
      <ErrorNote error={error} />
      {data ? <PopulationPanel v={data} /> : !error && <Note>Loading…</Note>}
    </>
  );
}

/**
 * PortfolioPanel charts net lovelace in ADA and its market value: in USD
 * for a wallet, or, given a currency, in that currency beside the
 * household's cash (in cents).
 */
export function PortfolioPanel({ net, quotes, currency, cash }: { net: [number, number][]; quotes: MarketPoint[]; currency?: string; cash?: [number, number][] }) {
  const ada: Series[] = [{ label: "net ADA moved in", points: net.map(([t, v]): [number, number] => [t, v / 1_000_000]) }];
  const worth: Series[] = currency
    ? [
        { label: `ADA value in ${currency}`, points: valueSeries(net, quotes, (q) => q.mids[currency]) },
        { label: `cash in ${currency}`, points: (cash ?? []).map(([t, v]): [number, number] => [t, v / 100]) },
      ]
    : [{ label: "value in USD", points: valueSeries(net, quotes, (q) => q.ada) }];
  return (
    <>
      <SeriesChart series={ada} label="Net ADA moved in by confirmed payments" empty="No confirmed payment has moved ADA in or out yet." />
      <Note>
        Net ADA is what confirmed payments and refills moved in, less what went out and the fees paid. It is not the balance: genesis funds,
        staking rewards, deposits and script locks are not in it.
      </Note>
      <SeriesChart series={worth} label={currency ? `Value in ${currency}` : "Value in USD"} empty="Nothing to value: no quotes or no payments yet." />
      <Note>
        The value prices the net ADA at the latest quote at each time{currency ? `; cash is the household's ${currency}, what open buys hold included` : ""}.
      </Note>
    </>
  );
}

/** Portfolio polls /api/markets for the quotes that price net. */
export function Portfolio(props: { net: [number, number][]; currency?: string; cash?: [number, number][] }) {
  const { data } = usePoll<MarketsView>("/api/markets", 15_000);
  return <PortfolioPanel {...props} quotes={data?.quotes ?? []} />;
}

const MIX_HELP = { label: "Profile", help: "Whose decisions the donuts count: every profile, or one." };

/** MixPanel is two donuts of decision counts, by record kind and by chosen intent, for every profile or the one picked. */
export function MixPanel({ m }: { m: MixView }) {
  const [profile, setProfile] = useState("");
  const options = mixProfiles(m).map((p) => ({ value: p.profile, label: `${p.profile} (${p.total.toLocaleString("en-US")})` }));
  const who = profile || null;
  return (
    <>
      <SelectField id="mix-profile" help={MIX_HELP} value={profile} options={options} allLabel="All profiles" onChange={setProfile} />
      <Grid>
        <div>
          <Subheading>By record kind</Subheading>
          <DonutChart slices={mixSlices(m, who, "kinds", 6)} label="Decisions by record kind" />
        </div>
        <div>
          <Subheading>By chosen intent</Subheading>
          <DonutChart slices={mixSlices(m, who, "intents", 6)} label="Intents chosen" empty="No intents chosen yet." />
        </div>
      </Grid>
      <Note>Every decision the log records under an actor, since the run began. The engine's own records (quotes, prices, paydays) are left out.</Note>
    </>
  );
}

/** Mix polls /api/decisions/mix. */
export function Mix() {
  const { data, error } = usePoll<MixView>("/api/decisions/mix", 10_000);
  return (
    <>
      <ErrorNote error={error} />
      {data ? <MixPanel m={data} /> : !error && <Note>Loading…</Note>}
    </>
  );
}
