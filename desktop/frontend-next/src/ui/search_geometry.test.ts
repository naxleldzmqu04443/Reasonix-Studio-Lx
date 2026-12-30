import { describe, it, expect } from "vitest";
import { nearestHit, hitLineHeight, revealDelta } from "./search_geometry";
import { railPage } from "./rail_page";
import rail from "./Rail.tsx?raw";

describe("search geometry regressions", () => {
  it("keeps the latest turn on screen across page boundaries and resizes", () => {
    for (const height of [300, 668, 1024]) {
      const { capacity } = railPage(500, height, null);
      for (const n of [0, 1, 3 * capacity, 3 * capacity + 1, 4 * capacity]) {
        const tail = railPage(n, height, null);
        expect(tail.page).toBe(tail.count - 1);
        expect(tail.end).toBe(n);
        expect(railPage(n, height, 0).page).toBe(0);
      }
    }
  });
  it("only paginates dense rails, accounting for buttons and the partial last page", () => {
    expect(railPage(81, 668, 0).count).toBe(1);
    expect(railPage(82, 668, 0).count).toBe(2);
    for (const height of [180, 668, 1024]) {
      const all: number[] = [];
      for (let i = 0; i < 501;) {
        const page = railPage(501, height, i);
        expect(page.start).toBe(i);
        expect(page.gap).toBeGreaterThanOrEqual(8);
        page.tops.forEach(y => {
          expect(y).toBeGreaterThanOrEqual(42);
          expect(y).toBeLessThanOrEqual(height - 46);
          all.push(page.start + nearestHit(page.tops, y));
        });
        i = page.end;
      }
      expect(all).toEqual(Array.from({length:501}, (_,i)=>i));
    }
  });
  it("selects the nearest center even with overlapping 18px buttons", () => {
    const tops = Array.from({ length: 2000 }, (_, i) => 12 + i * 0.25);
    for (let i = 0; i < tops.length; i++) {
      expect(nearestHit(tops, tops[i] + 0.1)).toBe(i);
      expect(hitLineHeight(0.25, true)).toBeLessThan(0.25);
    }
    expect(nearestHit([], 20)).toBe(-1);
    expect(nearestHit([12, 16, 20], 17)).toBe(1);
  });
  it("reveals either edge without moving an already visible hit", () => {
    expect(revealDelta(200, 230, 0, 100)).toBe(142);
    expect(revealDelta(-40, -10, 0, 100)).toBe(-52);
    expect(revealDelta(30, 50, 0, 100)).toBe(0);
    expect(revealDelta(20, 200, 0, 100)).toBe(8);
    expect(revealDelta(700, 720, 100, 500)).toBe(232);
  });
  it("routes pointer events through nav coordinates, not child mouseenter", () => {
    const nav = rail.slice(rail.indexOf("ref={navRef}"));
    expect(nav).toContain("nearestHit(hitTops, y)");
    expect(nav).toContain("nearestHit(hitTops, railLocalY(e.clientY, e.currentTarget))");
    expect(nav).not.toContain("onMouseEnter={() => enterHits(i)}");
    expect(nav).toContain("if (e.detail !== 0) return;");
    expect(nav).toContain("const lift = 0;");
  });
});
