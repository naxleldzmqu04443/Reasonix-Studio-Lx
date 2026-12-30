import { expect, it } from "vitest";
import { appendRate, type RateTrail } from "./num";

it("keeps the latest 60 samples and the original peak on both displays", () => {
  let state: RateTrail = { points: [], peak: 1 };
  state = appendRate(state, 100);
  const first = state;
  for (let n=0; n<60; n++) state = appendRate(state, n);
  expect(first.points).toEqual([100]);
  expect(state.points).toEqual(Array.from({length:60}, (_,i)=>i));
  expect(state.peak).toBe(100);
});

it("represents stalls without dividing by zero", () => {
  const initial = { points: [], peak: 1 };
  expect(appendRate(appendRate(initial, 0), 0)).toEqual({points:[0,0],peak:1});
});
