"use strict";

const { contextBridge, ipcRenderer, webUtils } = require("electron");

// 渲染进程这边没有自己的日志文件，把慢调用和失败转发给主进程统一落盘。
const log = (level, text) => {
  try { ipcRenderer.send("reasonix:log", level, String(text)); } catch {}
};
const invoke = async (name, ...args) => {
  const started = Date.now();
  try {
    const result = await ipcRenderer.invoke(`reasonix:${name}`, ...args);
    const ms = Date.now() - started;
    if (ms > 300) log("IPC", `${name} ok ${ms}ms`);
    return result;
  } catch (error) {
    log("IPC", `${name} failed ${Date.now() - started}ms: ${error?.message || error}`);
    throw error;
  }
};
const browser = {
  list: () => invoke("browser-list"),
  activate: (target) => invoke("browser-activate", target),
  bounds: (bounds) => invoke("browser-bounds", bounds),
  hide: () => invoke("browser-hide"),
  navigate: (target, url) => invoke("browser-navigate", target, url),
  trustCertificate: (target) => invoke("browser-trust-certificate", target),
  back: (target) => invoke("browser-back", target),
  forward: (target) => invoke("browser-forward", target),
  reload: (target) => invoke("browser-reload", target),
  popout: (target, number) => invoke("browser-popout", target, number),
  theme: (target, theme) => invoke("browser-theme", target, theme),
  dock: (target) => invoke("browser-dock", target),
  devtools: (target) => invoke("browser-devtools", target),
  onState: (callback) => {
    const listener = (_event, state) => callback(state);
    ipcRenderer.on("reasonix:browser-state", listener);
    return () => ipcRenderer.removeListener("reasonix:browser-state", listener);
  },
};

const preferences = {
  get: (key) => ipcRenderer.sendSync("reasonix:preference-get", String(key)),
  set: (key, value) => invoke("preference-set", String(key), String(value)),
};

const app = {
  PickWorkspace: () => invoke("pick-workspace"),
  OpenExternal: (url) => invoke("open-external", url),
  OpenPath: (path) => invoke("open-path", path),
  ShowFileMenu: (path) => invoke("file-menu", path),
  Versions: () => desktopJSON("/desktop/version"),
  PinVersion: async (version) => {
    const response = await fetch("/desktop/version-pin", {
      method: "POST",
      credentials: "same-origin",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ version: String(version || "") }),
    });
    if (!response.ok) throw new Error(await response.text());
  },
  GoToVersion: async (target) => {
    const hub = await desktopJSON("/desktop/version");
    if (String(target) === hub.current) return;
    throw new Error("Electron 版不会安装旧 Wails 更新目录中的包；发布 Electron 安装包后才能安全切换版本");
  },
  SaveText: (name, content) => invoke("save-text", name, content),
  SavePluginExport: async (name) => {
    const response = await fetch(`/desktop/plugins/${encodeURIComponent(String(name))}/export`, { credentials: "same-origin" });
    if (!response.ok) throw new Error(await response.text());
    const required = (response.headers.get("X-Reasonix-Required-Env") || "").split(",").filter(Boolean);
    const path = await invoke("save-bytes", `${name}.zip`, await response.arrayBuffer());
    return { path, required };
  },
  OpenImagePreview: async (runtimeId, path) => invoke("image-preview", { dataURL: await attachmentData(runtimeId, path), path }),
  OnImageQuote: (callback) => {
    const listener = (_event, path) => callback(path);
    ipcRenderer.on("reasonix:image-quote", listener);
    return () => ipcRenderer.removeListener("reasonix:image-quote", listener);
  },
  CopyImage: async (runtimeId, path) => invoke("image-copy", await attachmentData(runtimeId, path)),
  NotifyCompletion: (title) => invoke("notify", title),
  SetUnreadCount: (count) => invoke("unread", count),
  MinimiseWindow: () => invoke("window-minimise"),
  ToggleMaximiseWindow: () => invoke("window-toggle-maximise"),
  IsWindowMaximised: () => invoke("window-is-maximised"),
  CloseWindow: () => invoke("window-close"),
};

async function desktopJSON(route) {
  const response = await fetch(route, { credentials: "same-origin" });
  if (!response.ok) throw new Error(await response.text());
  return response.json();
}

async function attachmentData(runtimeId, imagePath) {
  const route = `/rt/${encodeURIComponent(String(runtimeId))}/attachments/preview?path=${encodeURIComponent(String(imagePath))}`;
  const response = await fetch(route, { credentials: "same-origin" });
  if (!response.ok) throw new Error(`image preview: ${response.status}`);
  const body = await response.json();
  if (typeof body.dataUrl !== "string" || !body.dataUrl.startsWith("data:image/")) throw new Error("image preview returned no image");
  return body.dataUrl;
}

const runtime = {
  Environment: async () => ({
    platform: process.platform === "win32" ? "windows" : process.platform === "darwin" ? "darwin" : "linux",
    arch: process.arch,
  }),
  OnFileDrop: (callback) => {
    addEventListener("drop", (event) => {
      const paths = [...(event.dataTransfer?.files || [])].map((file) => webUtils.getPathForFile(file)).filter(Boolean);
      if (paths.length) callback(0, 0, paths);
    }, true);
  },
};

function subscribePane(id, feed) {
  const { port1, port2 } = new MessageChannel();
  port1.onmessage = event => feed(event.data);
  ipcRenderer.postMessage("reasonix:pane-events", id, [port2]);
  return () => {
    port1.onmessage = null;
    port1.close();
  };
}
contextBridge.exposeInMainWorld("reasonixElectron", { browser, preferences, subscribePane, platform: process.platform });
contextBridge.exposeInMainWorld("go", { main: { App: app } });
contextBridge.exposeInMainWorld("runtime", runtime);

let bindings = {};
ipcRenderer.on("mobile:bindings", (_, value) => { bindings = value; });
let mobileEpoch = null;
ipcRenderer.on("mobile:sync", (_, epoch) => { mobileEpoch = epoch; });
contextBridge.exposeInMainWorld("companion", {
  invoke: async (name, value) => {
    if (!["roster","routeChange","check","credentials","accessToken","renew","start","stop","status","reply","source","publish","input","release"].includes(name)) throw Error("Invalid method");
    const started = Date.now();
    try {
      const result = await ipcRenderer.invoke("mobile:" + name, value);
      const ms = Date.now() - started;
      if (ms > 300) log("MOBILE", `${name} ok ${ms}ms`);
      return result;
    } catch (error) {
      log("MOBILE", `${name} failed ${Date.now() - started}ms: ${error?.message || error}`);
      throw error;
    }
  },
  listen: (name, fn) => {
    if (!["status","sync","command","leave","bindings","read"].includes(name)) throw Error("Invalid event");
    const listener = (_, data) => fn(data);
    ipcRenderer.on("mobile:" + name, listener);
    if (name === "sync") fn(mobileEpoch);
    if (name === "bindings") fn(bindings);
    return () => ipcRenderer.removeListener("mobile:" + name, listener);
  }
});
