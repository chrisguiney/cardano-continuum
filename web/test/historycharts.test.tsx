// @vitest-environment jsdom
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { fireEvent, render, waitFor } from "@testing-library/react";
import { DonutChart, PIE_SWATCH } from "../src/views/charts";
import { MixPanel, PopulationPanel, PortfolioPanel } from "../src/views/historycharts";
import type { CensusView, MarketPoint, MixView } from "../src/lib/types";

// As in charts.test.tsx: jsdom has no layout, so size only Recharts' box.
const realRect = HTMLElement.prototype.getBoundingClientRect;
beforeAll(() => {
  HTMLElement.prototype.getBoundingClientRect = function (this: HTMLElement) {
    if (!this.classList.contains("recharts-responsive-container")) return realRect.call(this);
    return { x: 0, y: 0, top: 0, left: 0, right: 720, bottom: 220, width: 720, height: 220, toJSON() {} };
  };
});
afterAll(() => {
  HTMLElement.prototype.getBoundingClientRect = realRect;
});

describe("DonutChart", () => {
  it("draws a wedge per slice and names each with its count and share", async () => {
    const slices = [{ name: "Submitted", count: 30, share: 0.75 }, { name: "Confirmed", count: 10, share: 0.25 }];
    const { container, getByRole } = render(<DonutChart slices={slices} label="kinds" />);
    expect(getByRole("figure", { name: "kinds" })).toBeTruthy();
    await waitFor(() => expect(container.querySelectorAll(".recharts-pie-sector")).toHaveLength(2));
    const legend = container.querySelector("figcaption")!.textContent!;
    expect(legend).toContain("Submitted");
    expect(legend).toContain("30");
    expect(legend).toContain("75%");
  });

  it("has more colours than the line charts, and says so when empty", () => {
    expect(PIE_SWATCH.length).toBeGreaterThanOrEqual(6);
    const { container } = render(<DonutChart slices={[]} label="none" />);
    expect(container.textContent).toBe("No decisions yet.");
  });
});

const census: CensusView = {
  step_ms: 60_000,
  points: [
    { at: 0, births: 2, deaths: 0, states: { active: 2 } },
    { at: 60_000, births: 0, deaths: 1, states: { active: 1, abandoned: 1 } },
  ],
};

describe("PopulationPanel", () => {
  it("draws the states as lines and the births and deaths as bars", async () => {
    const { container } = render(<PopulationPanel v={census} />);
    await waitFor(() => expect(container.querySelectorAll(".recharts-line")).toHaveLength(2));
    await waitFor(() => expect(container.querySelectorAll(".recharts-bar")).toHaveLength(2));
    for (const t of ["active", "abandoned", "births per 1m", "deaths per 1m"]) expect(container.textContent).toContain(t);
  });
});

const quotes: MarketPoint[] = [{ at: 0, ada: 0.5, mids: { EUR: 0.4 }, venues: {} }];

describe("PortfolioPanel", () => {
  it("draws a wallet's net ADA and its USD value, and says what the net leaves out", async () => {
    const { container } = render(<PortfolioPanel net={[[1000, 2_000_000], [70_000, 1_000_000]]} quotes={quotes} />);
    await waitFor(() => expect(container.querySelectorAll(".recharts-line")).toHaveLength(2));
    expect(container.textContent).toContain("value in USD");
    expect(container.textContent).toMatch(/not the balance/i);
  });

  it("draws a human's ADA value and cash in its own currency", async () => {
    const { container } = render(<PortfolioPanel net={[[1000, 2_000_000]]} quotes={quotes} currency="EUR" cash={[[1000, 50_000]]} />);
    await waitFor(() => expect(container.querySelectorAll(".recharts-line")).toHaveLength(3));
    expect(container.textContent).toContain("ADA value in EUR");
    expect(container.textContent).toContain("cash in EUR");
  });
});

const mix: MixView = {
  profiles: [
    { profile: "holder", actors: 3, kinds: { Submitted: 6, Confirmed: 4 }, intents: { send: 5 } },
    { profile: "voter", actors: 1, kinds: { Submitted: 2 }, intents: { vote: 2 } },
  ],
};

describe("MixPanel", () => {
  it("draws kinds and intents for every profile, then for the one picked", async () => {
    const { container, getByLabelText } = render(<MixPanel m={mix} />);
    await waitFor(() => expect(container.querySelectorAll(".recharts-pie")).toHaveLength(2));
    expect(container.textContent).toContain("send");
    fireEvent.change(getByLabelText("Profile", { selector: "select" }), { target: { value: "voter" } });
    await waitFor(() => expect(container.textContent).not.toContain("send"));
    expect(container.textContent).toContain("vote");
  });
});
