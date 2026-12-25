"use strict";

const { contextBridge, ipcRenderer } = require("electron");

const prefix = "--reasonix-image-preview-path=";
const imagePath = process.argv.find((arg) => arg.startsWith(prefix))?.slice(prefix.length) || "";
const invoke = (name, ...args) => ipcRenderer.invoke(`reasonix:${name}`, ...args);

contextBridge.exposeInMainWorld("reasonixImagePreview", {
  path: imagePath,
  copyImage: (dataURL) => invoke("image-copy", String(dataURL)),
  copyAddress: () => invoke("image-preview-copy-text", imagePath),
  quote: () => invoke("image-preview-quote", imagePath),
});
