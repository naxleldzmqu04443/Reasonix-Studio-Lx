"use strict";
const { BrowserWindow } = require("electron");
const { randomUUID } = require("node:crypto");
const { pathToFileURL } = require("node:url");
const path = require("node:path");
const fs = require("node:fs/promises");

const readers = new Map();

function dispose(id) {
  const reader = readers.get(id);
  if (!reader) return;
  readers.delete(id);
  clearTimeout(reader.timer);
  if (!reader.window.isDestroyed()) reader.window.destroy();
}

function arm(id, reader) {
  clearTimeout(reader.timer);
  reader.timer = setTimeout(() => dispose(id), 60000);
  reader.timer.unref();
}

async function readVideo(input) {
  if (input.action === "open") {
    if (typeof input.path !== "string" || !path.isAbsolute(input.path) ||
        !(await fs.stat(input.path)).isFile()) throw new Error("Invalid local video");
    if (readers.size >= 4) throw new Error("Video readers busy. Retry after the previous call finishes.");
    const id = randomUUID();
    const window = new BrowserWindow({
      show: false, skipTaskbar: true, focusable: false,
      webPreferences: {
        partition: "reasonix-video", sandbox: true, nodeIntegration: false,
        contextIsolation: true, backgroundThrottling: false, devTools: false,
      },
    });
    const reader = { window };
    readers.set(id, reader);
    arm(id, reader);
    try {
      window.webContents.setAudioMuted(true);
      window.webContents.setWindowOpenHandler(() => ({action:"deny"}));
      window.webContents.on("will-navigate", e => e.preventDefault());
      await window.loadFile(path.join(__dirname, "video_frames.html"));
      const url = pathToFileURL(input.path).href;
      const meta = await window.webContents.executeJavaScript("openVideo(" + JSON.stringify(url) + ")");
      return { id, ...meta };
    } catch (error) {
      dispose(id);
      throw error;
    }
  }
  if (input.action === "close") {
    dispose(input.id);
    return {};
  }
  const reader = readers.get(input.id);
  if (input.action !== "frame" || !reader) throw new Error("Video session unavailable");
  arm(input.id, reader);
  try {
    const data = await reader.window.webContents.executeJavaScript("readFrame(" + JSON.stringify(input) + ")");
    return Buffer.from(data, "base64");
  } catch (error) {
    dispose(input.id);
    throw error;
  }
}

module.exports = { readVideo };
