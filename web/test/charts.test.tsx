// @vitest-environment jsdom
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { render, waitFor } from "@testing-library/react";
import { AdaChart, SeriesChart } from "../src/views/charts";

// jsdom has no layout, so Recharts' ResponsiveContainer would measure 0x0 and
// draw nothing. Size only that box: a legend measured at full height too would
// leave the plot no room.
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

const two = [
  { label: "USD", points: [[0, 100], [1000, 110], [2000, 90]] as [number, number][] },
  { label: "EUR", points: [[0, 100], [2000, 105]] as [number, number][] },
];

describe("SeriesChart", () => {
  // Recharts 3 registers series in its store after the first render, so lines and bars appear a tick later.
  it("draws one line per series and names each in the legend", async () => {
    const { container, getByRole } = render(<SeriesChart series={two} label="mids" />);
    expect(getByRole("figure", { name: "mids" })).toBeTruthy();
    await waitFor(() => expect(container.querySelectorAll(".recharts-line")).toHaveLength(2));
    expect(container.textContent).toContain("USD");
    expect(container.textContent).toContain("EUR");
  });

  it("shades a window only when it has width", () => {
    const shaded = render(<SeriesChart series={two} label="a" shade={[500, 1500]} />);
    expect(shaded.container.querySelector(".recharts-reference-area")).not.toBeNull();
    const empty = render(<SeriesChart series={two} label="b" shade={[500, 500]} />);
    expect(empty.container.querySelector(".recharts-reference-area")).toBeNull();
  });

  it("says so when there is nothing to draw", () => {
    const { container } = render(<SeriesChart series={[{ label: "x", points: [] }]} label="none" empty="No quotes yet." />);
    expect(container.textContent).toBe("No quotes yet.");
  });
});

describe("AdaChart", () => {
  it("draws a bar for submitted, confirmed and fees, each labelled in ADA", async () => {
    const { container } = render(<AdaChart a={{ submitted_lovelace: 3_000_000, confirmed_lovelace: 2_000_000, fees_lovelace: 170_000 }} />);
    await waitFor(() => expect(container.querySelectorAll(".recharts-bar-rectangle")).toHaveLength(3));
    for (const t of ["Submitted", "Confirmed", "Fees"]) expect(container.textContent).toContain(t);
  });
});
