"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const { EventEmitter, once } = require("node:events");
const { MessageChannel } = require("node:worker_threads");
const http = require("node:http");
const { registerPaneEvents } = require("./pane_events.cjs");

test("pane streams keep their own resume cursor and release sockets on teardown", { timeout: 6500 }, async t => {
  const active = new Map();
  const requests = [];
  const server = http.createServer((req, res) => {
    const id = req.url.split("/")[2];
    requests.push({ path: req.url, cookie: req.headers.cookie, after: req.headers["last-event-id"] });
    active.set(id, res);
    res.on("close", () => { if (active.get(id) === res) active.delete(id); });
    res.writeHead(200, { "Content-Type": "text/event-stream; charset=utf-8" });
    res.write(": ping\n\nid: 41\ndata: " + id);
    res.write("\n\n");
  });
  const web = Object.assign(new EventEmitter(), { ipc: new EventEmitter() });
  const ports = [];
  t.after(() => {
    web.emit("destroyed");
    for (const port of ports) port.close();
    server.closeAllConnections();
    server.close();
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const origin = "http://127.0.0.1:" + server.address().port;
  web.mainFrame = { origin };
  registerPaneEvents(web, { url: origin + "/?token=fixture", token: "fixture" }, () => {});
  function open(id, senderFrame = web.mainFrame) {
    const { port1, port2 } = new MessageChannel();
    ports.push(port1);
    web.ipc.emit("reasonix:pane-events", { ports: [port2], senderFrame }, id);
    return port1;
  }
  await once(open("r1", { origin }), "close");
  await once(open("r1/other"), "close");
  const a = open("r1"), b = open("r2");
  assert.deepEqual(await Promise.all([once(a, "message"), once(b, "message")]), [["r1"], ["r2"]]);
  assert.equal(requests.length, 2);
  const resumed = once(a, "message");
  active.get("r1").end("id: 42\ndata: incomplete");
  await resumed;
  assert.deepEqual(requests[2], { path: "/rt/r1/events", cookie: "reasonix_token=fixture", after: "41" });
  const closing = once(active.get("r1"), "close");
  a.close();
  await closing;
  assert.equal(active.size, 1);
  const done = once(active.get("r2"), "close");
  web.emit("render-process-gone");
  await done;
  assert.equal(active.size, 0);
});

