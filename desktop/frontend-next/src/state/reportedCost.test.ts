import { expect, it } from "vitest";
import { initialState, reduce, type SessionEvent } from "./session";
import { sessionMoney } from "../i18n/format";
import { providerIcon } from "../ui/panels/providerIcon";

it("keeps USD precision and currency across live usage and restoration", () => {
  const quote = {original:{amount:"0.000012345",currency:"USD"},estimated:false,costComplete:true};
  const usage = {kind:"usage", usage:{costQuote:quote,cost:99,completionTokens:1,cacheHitTokens:0,cacheMissTokens:6}} as SessionEvent;
  const s = reduce(initialState, usage);
  expect(sessionMoney(s.metrics)).toContain("0.000012345");
  const restored = reduce(initialState, {kind:"__totals",hit:0,miss:6,quote});
  expect(sessionMoney(restored.metrics)).toBe(sessionMoney(s.metrics));
  const mixed = reduce(s,{kind:"usage",usage:{cost:2,currencyCode:"CNY"}} as SessionEvent);
  expect(sessionMoney(mixed.metrics)).toContain("2.00");
  expect(sessionMoney(mixed.metrics)).toContain("0.000012345");
  expect(sessionMoney(reduce(mixed,usage).metrics)).toContain("0.00002469");
});

it("matches provider names, aliases and endpoint slugs, without substring guesses", () => {
  expect(providerIcon("Baidu")).toMatch(/^data:image\//);
  for (const name of ["baidu/fp8", "Baidu Qianfan", "QianFan"]) {
    expect(providerIcon(name)).toBe(providerIcon("Baidu"));
  }
  expect(providerIcon("Fireworks Spot")).toBe(providerIcon("fireworks"));
  expect(providerIcon("unknown Baidu")).toBeUndefined();
  expect(providerIcon("--")).toBeUndefined();
});
