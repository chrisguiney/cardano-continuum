import { describe, expect, it } from "vitest";
import { renderToStaticMarkup as render } from "react-dom/server";
import { EpochClock } from "../src/views/Overview";
import { wallTime } from "../src/lib/format";

describe("epoch clock", () => {
  it("shows the wall time under the sim time when the server knows it", () => {
    const wall = Date.UTC(2026, 10, 30, 12, 1, 1);
    const html = render(<EpochClock simMs={61_000} wallMs={wall} />);
    expect(html).toContain("sim time 0:01:01");
    expect(html).toContain("wall 2026-11-30 12:01:01 UTC");
    expect(html.indexOf("sim time")).toBeLessThan(html.indexOf("wall "));
  });

  it("leaves the wall time out when the server does not know it", () => {
    const html = render(<EpochClock simMs={61_000} />);
    expect(html).toContain("sim time 0:01:01");
    expect(html).not.toContain("wall");
  });
});

describe("wallTime", () => {
  it("renders Unix milliseconds as a UTC date and time", () => {
    expect(wallTime(Date.UTC(2026, 0, 2, 3, 4, 5, 678))).toBe("2026-01-02 03:04:05 UTC");
  });
});
