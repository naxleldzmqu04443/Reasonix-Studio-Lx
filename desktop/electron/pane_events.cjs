"use strict";

const http = require("node:http");
const readline = require("node:readline");

// Each pane used to occupy one of Chromium's six HTTP/1.1 slots indefinitely.
// Keep only this read-only stream on Node sockets. Normal requests stay in the page.
function registerPaneEvents(web, { url, token }, log) {
  const origin = new URL(url).origin;
  const sessions = new Set();
  const clear = () => {
    for (const stop of sessions) stop();
  };
  web.on("render-process-gone", clear);
  web.once("destroyed", clear);
  web.ipc.on("reasonix:pane-events", (event, id) => {
    const [port] = event.ports;
    if (!port) return;
    if (event.senderFrame !== web.mainFrame || event.senderFrame.origin !== origin ||
        typeof id !== "string" || !/^r[1-9]\d*$/.test(id)) {
      port.close();
      return;
    }
    const target = new URL("/rt/" + id + "/events", origin);
    let cursor = "", request, retry;
    const stop = () => {
      if (!sessions.delete(stop)) return;
      clearTimeout(retry);
      request?.destroy();
      port.close();
    };
    const connect = () => {
      if (!sessions.has(stop)) return;
      const headers = { cookie: "reasonix_token=" + token, accept: "text/event-stream" };
      if (cursor) headers["Last-Event-ID"] = cursor;
      const req = http.get(target, { headers, agent: false }, res => {
        if (res.statusCode !== 200 || !res.headers["content-type"]?.startsWith("text/event-stream")) {
          log("WARN", "pane stream " + id + " HTTP " + res.statusCode);
          res.destroy();
          if (res.statusCode >= 400 && res.statusCode < 500) stop();
          return;
        }
        const lines = readline.createInterface({ input: res, crlfDelay: Infinity });
        let next = "", data = [];
        lines.on("line", line => {
          if (!sessions.has(stop)) return;
          if (line.startsWith("id:")) next = line.slice(3).trim();
          if (line.startsWith("data:")) data.push(line.slice(5).trimStart());
          if (line !== "") return;
          if (data.length) {
            port.postMessage(data.join("\n"));
            if (/^\d+$/.test(next)) cursor = next;
          }
          data = [];
          next = "";
        });
        lines.on("error", () => res.destroy());
        res.once("close", () => lines.close());
      });
      request = req;
      req.setTimeout(50000, () => req.destroy());
      req.on("error", error => {
        if (sessions.has(stop)) log("WARN", "pane stream " + id + " " + error.code);
      });
      req.once("close", () => {
        if (sessions.has(stop)) retry = setTimeout(connect, 1000);
      });
    };
    sessions.add(stop);
    port.once("close", stop);
    port.start();
    connect();
  });
}

module.exports = { registerPaneEvents };

