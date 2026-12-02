// @vitest-environment jsdom
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { render, waitFor } from "@testing-library/react";
import { DistPanel } from "../src/views/distcharts";
import { DistributionList, profilesOf } from "../src/views/Distributions";
import { parseRoute } from "../src/lib/router";
import type { Distribution } from "../src/lib/types";

// As in charts.test.tsx: size only Recharts' responsive box, which jsdom measures as 0x0.
const realRect = HTMLElement.prototype.getBoundingClientRect;
beforeAll(() => {
  HTMLElement.prototype.getBoundingClientRect = function (this: HTMLElement) {
    if (!this.classList.contains("recharts-responsive-container")) return realRect.call(this);
    return { x: 0, y: 0, top: 0, left: 0, right: 480, bottom: 220, width: 480, height: 220, toJSON() {} };
  };
});
afterAll(() => {
  HTMLElement.prototype.getBoundingClientRect = realRect;
});

const care: Distribution = {
  id: "holder/care",
  profile: "holder",
  group: "traits",
  label: "care trait",
  model: { family: "beta", params: { a: 2, b: 2 } },
  n: 4,
  samples: [0.2, 0.4, 0.5, 0.8],
};

const amount: Distribution = {
  id: "holder/amount",
  profile: "holder",
  group: "payments",
  label: "payment amount",
  unit: "lovelace",
  model: { family: "lognormal", params: { mu: 15, sigma: 1 } },
  n: 0,
  samples: [],
};

describe("DistPanel", () => {
  it("draws the density, the histogram and the samples, with the fit's numbers", async () => {
    const { container, getByRole } = render(<DistPanel d={care} />);
    expect(getByRole("figure", { name: "holder care trait" })).toBeTruthy();
    // Recharts 3 registers series a tick after the first render.
    await waitFor(() => expect(container.querySelectorAll(".recharts-line")).toHaveLength(1));
    expect(container.querySelectorAll(".recharts-area")).toHaveLength(1);
    expect(container.querySelectorAll(".recharts-scatter-symbol")).toHaveLength(4);
    const text = container.textContent ?? "";
    expect(text).toContain("Beta(α=2, β=2)");
    expect(text).toContain("n = 4");
    expect(text).toContain("0.475");
    expect(text).toContain("0.5");
    expect(text).toMatch(/KS/);
  });

  it("shows the model alone when nothing was sampled", async () => {
    const { container } = render(<DistPanel d={amount} />);
    await waitFor(() => expect(container.querySelectorAll(".recharts-line")).toHaveLength(1));
    expect(container.querySelectorAll(".recharts-scatter-symbol")).toHaveLength(0);
    expect(container.textContent).toContain("No samples");
    expect(container.textContent).toContain("log scale");
  });
});

describe("Distributions page", () => {
  it("lists the profiles to filter by", () => {
    expect(profilesOf([care, amount, { ...care, id: "humans/spread", profile: "humans" }])).toEqual(["holder", "humans"]);
  });

  it("filters by profile and says when the engine has nothing", () => {
    const { container } = render(<DistributionList view={{ profile_set: "m1", distributions: [care, { ...care, id: "humans/spread", profile: "humans", label: "spread" }] }} profile="humans" />);
    expect(container.querySelectorAll("figure")).toHaveLength(1);
    expect(render(<DistributionList view={{ profile_set: "", distributions: [] }} profile="" />).container.textContent).toContain("No distributions yet");
  });

  it("has a route", () => {
    expect(parseRoute("/distributions")).toEqual({ name: "distributions" });
  });
});
