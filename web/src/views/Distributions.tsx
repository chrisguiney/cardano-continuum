import { useState } from "react";
import { FIELD_HELP, VIEW_BLURB } from "../lib/help";
import { usePoll } from "../lib/hooks";
import type { Distribution, DistributionsView } from "../lib/types";
import { ErrorNote, Filters, Muted, Note, Title } from "./common";
import { DistPanel } from "./distcharts";
import { Blurb, SelectField } from "./fields";

/** profilesOf are the profiles the distributions belong to, in first-seen order. */
export function profilesOf(ds: Distribution[]): string[] {
  return [...new Set(ds.map((d) => d.profile))];
}

/** DistributionList is one panel per distribution of profile, or of every profile when it is empty. */
export function DistributionList({ view, profile }: { view: DistributionsView; profile: string }) {
  const ds = view.distributions.filter((d) => profile === "" || d.profile === profile);
  if (view.distributions.length === 0) return <Note>No distributions yet: the engine has logged no samples and this server does not know the run's profile set.</Note>;
  const sampled = view.distributions.some((d) => d.samples.length > 0);
  return (
    <>
      {!sampled && <Note>No samples yet. The models below are the profile set's; the samples appear as the run draws them.</Note>}
      <div className="grid gap-4 lg:grid-cols-2">
        {ds.map((d) => <DistPanel key={d.id} d={d} />)}
      </div>
    </>
  );
}

/** Distributions shows every distribution the run samples from against what it drew. */
export function Distributions() {
  const { data, error } = usePoll<DistributionsView>("/api/distributions", 10000);
  const [profile, setProfile] = useState("");
  const profiles = profilesOf(data?.distributions ?? []);
  return (
    <>
      <Title>Distributions</Title>
      <Blurb text={VIEW_BLURB.distributions!} />
      <ErrorNote error={error} />
      {data && (
        <>
          <Muted className="mb-2 block text-sm">
            {data.profile_set ? `Profile set: ${data.profile_set}.` : "The run's profile set is not one this server ships, so the samples show without a model."}
          </Muted>
          <Filters>
            <SelectField id="dist-profile" help={FIELD_HELP.profile!} value={profiles.includes(profile) ? profile : ""} options={profiles.map((p) => ({ value: p, label: p }))} onChange={setProfile} />
          </Filters>
          <DistributionList view={data} profile={profiles.includes(profile) ? profile : ""} />
        </>
      )}
    </>
  );
}
