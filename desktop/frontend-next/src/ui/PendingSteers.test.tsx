import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import type { PendingSteer } from "../port/port";
import { PendingSteers } from "./PendingSteers";

it("shows the bulk action only when at least two items can be sent", () => {
  const noOp = async () => {};
  const port = { sendInboxSteerNow: noOp, sendInboxSteersNow: noOp };
  const first: PendingSteer = { id: "1", intent: "steer", state: "steer_accepted", preview: "first" };
  const second: PendingSteer = { id: "2", intent: "steer", state: "queued", preview: "second" };
  const render = (items: PendingSteer[]) => renderToStaticMarkup(
    <PendingSteers items={items} port={port} refresh={noOp} onError={noOp} onWithdraw={noOp} />,
  );

  expect(render([first])).not.toContain("pending-steer-send-all");
  expect(render([first, second])).toContain("pending-steer-send-all");
  expect(render([first, { ...second, state: "blocked" }])).not.toContain("pending-steer-send-all");
});
