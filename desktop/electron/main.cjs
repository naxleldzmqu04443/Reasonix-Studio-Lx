"use strict";

const { app, BrowserWindow, clipboard, ClipboardItem, dialog, ipcMain, Menu, nativeImage, Notification, shell, Tray } = require("electron");
const { spawn } = require("child_process");
const crypto = require("crypto");
const fs = require("fs");
const http = require("http");
const net = require("net");
const path = require("path");
const readline = require("readline");
const { BrowserManager } = require("./browser_manager.cjs");
const { imagePreviewHTML } = require("./image_preview.cjs");

// Match electron-builder's appId so every native Reasonix window shares one
// Windows taskbar group while still remaining a normal top-level window.
const STUDIO_APP_USER_MODEL_ID = "io.reasonix.studio";

// ---- 文件日志 ---------------------------------------------------------------
// 打包后的 Studio 没有控制台，DevTools 一关日志就没了。这里把主进程、Go host、
// 渲染进程三路输出统一落到 userData/logs/studio-<日期>.log，重启后仍可回看。
const LOG_DIR = path.join(app.getPath("userData"), "logs");
const LOG_MAX_BYTES = 16 * 1024 * 1024;
let logStream = null;
let logDay = "";

const logDayKey = () => new Date().toISOString().slice(0, 10);

const openLogStream = () => {
  const day = logDayKey();
  if (logStream && day === logDay) return logStream;
  if (logStream) {
    try { logStream.end(); } catch {}
    logStream = null;
  }
  try {
    fs.mkdirSync(LOG_DIR, { recursive: true });
    const file = path.join(LOG_DIR, `studio-${day}.log`);
    try {
      if (fs.statSync(file).size > LOG_MAX_BYTES) fs.renameSync(file, `${file}.1`);
    } catch {}
    logStream = fs.createWriteStream(file, { flags: "a" });
    logStream.on("error", () => { logStream = null; });
    logDay = day;
  } catch {
    logStream = null;
  }
  return logStream;
};

const formatLogArg = (value) => {
  if (typeof value === "string") return value;
  if (value instanceof Error) return value.stack || value.message;
  if (value && typeof value === "object") {
    try { return JSON.stringify(value); } catch { return String(value); }
  }
  return String(value);
};

const writeLog = (level, ...args) => {
  const stream = openLogStream();
  if (!stream) return;
  const text = args.map(formatLogArg).join(" ");
  try { stream.write(`[${new Date().toISOString()}] [${level}] ${text}\n`); } catch {}
};

for (const level of ["log", "info", "warn", "error", "debug"]) {
  const original = console[level].bind(console);
  console[level] = (...args) => {
    writeLog(level.toUpperCase(), ...args);
    original(...args);
  };
}

process.on("uncaughtException", (error) => writeLog("FATAL", "uncaughtException", error));
process.on("unhandledRejection", (reason) => writeLog("FATAL", "unhandledRejection", reason));

let mainWindow = null;
let sidecar = null;
let controlServer = null;
let manager = null;
let tray = null;
let launchHandshake = null;
let sidecarExit = Promise.resolve();
let shutdownPromise = null;
let quitting = false;

app.on("certificate-error", (event, webContents, url, error, certificate, callback) => {
  if (manager?.challengeCertificate(webContents, url, error, certificate, callback)) {
    event.preventDefault();
    return;
  }
  callback(false);
});

const PREFERENCE_KEYS = new Set(["rx-theme", "rx-contrast", "rx-weight", "rx-browser-width"]);
let preferences = null;

const preferenceFile = () => path.join(app.getPath("userData"), "ui-preferences.json");
const loadPreferences = () => {
  if (preferences) return preferences;
  try {
    const parsed = JSON.parse(fs.readFileSync(preferenceFile(), "utf8"));
    preferences = parsed && typeof parsed === "object" && !Array.isArray(parsed) ? parsed : {};
  } catch {
    preferences = {};
  }
  return preferences;
};
const savePreferences = () => {
  fs.mkdirSync(path.dirname(preferenceFile()), { recursive: true });
  fs.writeFileSync(preferenceFile(), JSON.stringify(loadPreferences(), null, 2), "utf8");
};

const reservePort = () => new Promise((resolve, reject) => {
  const server = net.createServer();
  server.once("error", reject);
  server.listen(0, "127.0.0.1", () => {
    const port = server.address().port;
    server.close((error) => error ? reject(error) : resolve(port));
  });
});

const waitForDebug = async (origin) => {
  let last = null;
  for (let attempt = 0; attempt < 80; attempt += 1) {
    try {
      const response = await fetch(`${origin}/json/version`);
      if (response.ok) return;
      last = new Error(`DevTools endpoint returned ${response.status}`);
    } catch (error) {
      last = error;
    }
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  throw last || new Error("Electron DevTools endpoint did not start");
};

const readControlBody = async (request) => {
  const chunks = [];
  let size = 0;
  for await (const chunk of request) {
    size += chunk.length;
    if (size > 16 * 1024) throw new Error("control request body is too large");
    chunks.push(chunk);
  }
  if (!size) return {};
  return JSON.parse(Buffer.concat(chunks).toString("utf8"));
};

const startControlServer = (browserManager, token) => new Promise((resolve, reject) => {
  const server = http.createServer(async (request, response) => {
    response.setHeader("content-type", "application/json; charset=utf-8");
    if (request.headers.authorization !== `Bearer ${token}`) {
      response.statusCode = 401;
      response.end(JSON.stringify({ error: "unauthorized" }));
      return;
    }
    if (request.method !== "POST" || !["/create-tab", "/capture-target", "/video-frame"].includes(request.url)) {
      response.statusCode = 404;
      response.end(JSON.stringify({ error: "not found" }));
      return;
    }
    try {
      const input = await readControlBody(request);
      if (request.url === "/video-frame") {
        const result = await require("./video_frames.cjs").readVideo(input);
        if (Buffer.isBuffer(result)) {
          response.setHeader("content-type", "image/png");
          response.end(result);
        } else response.end(JSON.stringify(result));
        return;
      }
      if (request.url === "/capture-target") {
        const target = String(input?.target || "");
        if (!target) throw new Error("target is required");
        const data = await browserManager.capture(target);
        response.end(JSON.stringify({ data }));
        return;
      }
      const tab = await browserManager.createTab(
        "about:blank",
        String(input?.scope || ""),
        String(input?.context || "c1"),
        String(input?.storageKey || input?.context || "c1"),
        input?.ignoreHTTPSErrors === true,
      );
      response.end(JSON.stringify({ target: tab.target }));
    } catch (error) {
      response.statusCode = 500;
      response.end(JSON.stringify({ error: error instanceof Error ? error.message : String(error) }));
    }
  });
  server.once("error", reject);
  server.listen(0, "127.0.0.1", () => {
    const address = server.address();
    resolve({ server, origin: `http://127.0.0.1:${address.port}` });
  });
});

const appPaths = () => {
  if (app.isPackaged) {
    return {
      host: path.join(process.resourcesPath, "bin", process.platform === "win32" ? "reasonix-electron-host.exe" : "reasonix-electron-host"),
      assets: path.join(process.resourcesPath, "frontend"),
      icon: path.join(process.resourcesPath, "icons", process.platform === "win32" ? "appicon.ico" : "reasonix-studio.png"),
    };
  }
  const platform = process.platform === "win32" ? "win" : process.platform === "darwin" ? "mac" : "linux";
  const arch = process.arch === "x64" ? "x64" : process.arch;
  return {
    host: process.env.REASONIX_ELECTRON_HOST || path.join(__dirname, "bin", `${platform}-${arch}`, process.platform === "win32" ? "reasonix-electron-host.exe" : "reasonix-electron-host"),
    assets: process.env.REASONIX_ELECTRON_ASSETS || path.resolve(__dirname, "../frontend-next/dist"),
    icon: process.platform === "win32"
      ? path.resolve(__dirname, "../next/build/windows/appicon.ico")
      : path.resolve(__dirname, "../next/build/linux/icons/reasonix-studio.png"),
  };
};

const startSidecar = ({ debugOrigin, controlOrigin, token }) => new Promise((resolve, reject) => {
  const located = appPaths();
  if (!fs.existsSync(located.host)) return reject(new Error(`Reasonix kernel host is missing: ${located.host}`));
  if (!fs.existsSync(path.join(located.assets, "index.html"))) return reject(new Error(`Reasonix frontend is missing: ${located.assets}`));
  const child = spawn(located.host, [
    "--assets", located.assets,
    "--browser-debug", debugOrigin,
    "--browser-control", controlOrigin,
    "--browser-token", token,
  ], { windowsHide: true, stdio: ["ignore", "pipe", "pipe"] });
  sidecar = child;
  sidecarExit = new Promise((resolve) => child.once("exit", resolve));
  readline.createInterface({ input: child.stderr }).on("line", (line) => {
    if (line.trim()) writeLog("HOST", line);
  });
  child.stderr.on("data", (chunk) => process.stderr.write(chunk));
  child.once("error", (error) => {
    writeLog("FATAL", "kernel spawn error", error);
    reject(error);
  });
  child.once("exit", (code, signal) => {
    writeLog("FATAL", `kernel exited code=${code} signal=${signal}`);
    if (!quitting) dialog.showErrorBox("Reasonix kernel stopped", `The kernel process exited (${signal || code}).`);
  });
  const lines = readline.createInterface({ input: child.stdout });
  const timeout = setTimeout(() => reject(new Error("Reasonix kernel did not publish its startup address")), 30000);
  let handshakeLine = "";
  lines.once("line", (line) => {
    handshakeLine = line;
    clearTimeout(timeout);
    writeLog("HOST", `handshake ${line}`);
    try {
      resolve(JSON.parse(line));
    } catch (error) {
      reject(new Error(`Invalid Reasonix kernel handshake: ${line}`));
    }
  });
  lines.on("line", (line) => {
    if (line !== handshakeLine && line.trim()) writeLog("HOST", line);
  });
});

const showMainWindow = () => {
  if (!mainWindow) return;
  if (mainWindow.isMinimized()) mainWindow.restore();
  mainWindow.show();
  mainWindow.focus();
};

const createTray = () => {
  const iconPath = appPaths().icon;
  if (!fs.existsSync(iconPath)) return;
  const image = nativeImage.createFromPath(iconPath);
  if (image.isEmpty()) return;
  tray = new Tray(image);
  tray.setToolTip("Reasonix Studio");
  tray.setContextMenu(Menu.buildFromTemplate([
    { label: "打开 Reasonix Studio", click: showMainWindow },
    { type: "separator" },
    { label: "退出", click: () => void gracefulQuit() },
  ]));
  tray.on("click", showMainWindow);
};

const currentWindow = (event) => BrowserWindow.fromWebContents(event.sender) || mainWindow;

const instrumentIpc = () => {
  const handle = ipcMain.handle.bind(ipcMain);
  const on = ipcMain.on.bind(ipcMain);
  ipcMain.handle = (channel, listener) => handle(channel, async (event, ...args) => {
    const started = Date.now();
    try {
      const result = await listener(event, ...args);
      const ms = Date.now() - started;
      if (ms > 200) writeLog("IPC", `${channel} ok ${ms}ms`);
      return result;
    } catch (error) {
      writeLog("IPC", `${channel} failed ${Date.now() - started}ms`, error);
      throw error;
    }
  });
  ipcMain.on = (channel, listener) => on(channel, (event, ...args) => {
    try {
      return listener(event, ...args);
    } catch (error) {
      writeLog("IPC", `${channel} threw`, error);
      throw error;
    }
  });
};

const wireIPC = () => {
  instrumentIpc();
  ipcMain.on("reasonix:log", (_event, level, text) => writeLog(String(level || "UI"), String(text ?? "")));
  ipcMain.on("reasonix:preference-get", (event, key) => {
    const name = String(key || "");
    event.returnValue = PREFERENCE_KEYS.has(name) ? String(loadPreferences()[name] ?? "") || null : null;
  });
  ipcMain.handle("reasonix:preference-set", (_event, key, value) => {
    const name = String(key || "");
    if (!PREFERENCE_KEYS.has(name)) throw new Error("unsupported UI preference");
    const next = String(value ?? "");
    const store = loadPreferences();
    if (store[name] === next) return;
    store[name] = next;
    savePreferences();
  });
  ipcMain.handle("reasonix:browser-list", () => manager.list());
  ipcMain.handle("reasonix:browser-activate", (_event, target) => manager.activate(String(target)));
  ipcMain.handle("reasonix:browser-bounds", (_event, bounds) => manager.setBounds(bounds));
  ipcMain.handle("reasonix:browser-hide", () => manager.hide());
  ipcMain.handle("reasonix:browser-navigate", (_event, target, url) => manager.navigate(String(target), String(url)));
  ipcMain.handle("reasonix:browser-trust-certificate", (_event, target) => manager.trustCertificate(String(target)));
  ipcMain.handle("reasonix:browser-back", (_event, target) => manager.back(String(target)));
  ipcMain.handle("reasonix:browser-forward", (_event, target) => manager.forward(String(target)));
  ipcMain.handle("reasonix:browser-reload", (_event, target) => manager.reload(String(target)));
  ipcMain.handle("reasonix:browser-reset-viewport", (_event, target) => manager.resetViewport(String(target)));
  ipcMain.handle("reasonix:browser-popout", (_event, target, number) => manager.popout(String(target), Number(number)));
  ipcMain.handle("reasonix:browser-theme", (_event, target, theme) => manager.theme(String(target), theme));
  ipcMain.handle("reasonix:browser-dock", (_event, target) => manager.dock(String(target)));
  ipcMain.handle("reasonix:browser-devtools", (_event, target) => manager.devtools(String(target)));
  ipcMain.handle("reasonix:pick-workspace", async (event) => {
    const result = await dialog.showOpenDialog(currentWindow(event), { properties: ["openDirectory", "createDirectory"] });
    return result.canceled ? "" : result.filePaths[0] || "";
  });
  ipcMain.handle("reasonix:open-external", async (_event, raw) => {
    const url = new URL(String(raw));
    if (!["http:", "https:", "mailto:"].includes(url.protocol)) throw new Error("Unsupported external URL");
    await shell.openExternal(url.toString());
  });
  // show_file 的条目：左键用系统默认程序打开，右键给出文件管理器那套操作。
  ipcMain.handle("reasonix:open-path", async (_event, raw) => {
    const target = String(raw || "");
    if (!target) return "";
    const error = await shell.openPath(target);
    if (error) shell.showItemInFolder(target);
    return error;
  });
  ipcMain.handle("reasonix:file-menu", async (event, raw) => {
    const target = String(raw || "");
    if (!target) return;
    const stats = await fs.promises.stat(target).catch(() => null);
    const items = [
      { label: "打开文件", click: () => { void shell.openPath(target).then(error => { if (error) shell.showItemInFolder(target); }); } },
      { label: "在资源管理器中打开", click: () => shell.showItemInFolder(target) },
      { label: "打开方式…", click: () => { spawn("rundll32.exe", ["shell32.dll,OpenAs_RunDLL", target], { detached: true, stdio: "ignore" }); } },
      { type: "separator" },
      { label: "另存为…", click: async () => {
        const result = await dialog.showSaveDialog(currentWindow(event), { defaultPath: path.basename(target) });
        if (result.canceled || !result.filePath) return;
        await fs.promises.copyFile(target, result.filePath);
      } },
      { label: "复制路径", click: () => clipboard.writeText(target) },
    ];
    if (stats && stats.isFile() && stats.size <= 1024 * 1024) {
      items.push({ label: "复制文件内容", click: async () => {
        const text = await fs.promises.readFile(target, "utf8").catch(() => "");
        if (text) clipboard.writeText(text);
      } });
    }
    Menu.buildFromTemplate(items).popup({ window: currentWindow(event) });
  });
  ipcMain.handle("reasonix:save-text", async (event, name, content) => {
    if (!String(content).trim()) throw new Error("nothing to save");
    const result = await dialog.showSaveDialog(currentWindow(event), { defaultPath: String(name || "reasonix.txt") });
    if (result.canceled || !result.filePath) return "";
    await fs.promises.writeFile(result.filePath, String(content), "utf8");
    return result.filePath;
  });
  ipcMain.handle("reasonix:save-bytes", async (event, name, content) => {
    const result = await dialog.showSaveDialog(currentWindow(event), { defaultPath: String(name || "reasonix.bin") });
    if (result.canceled || !result.filePath) return "";
    await fs.promises.writeFile(result.filePath, Buffer.from(content));
    return result.filePath;
  });
  ipcMain.handle("reasonix:image-copy", async (_event, dataURL) => {
    const image = nativeImage.createFromDataURL(String(dataURL));
    if (image.isEmpty()) return false;
    // Electron 45 dropped clipboard.writeImage for the W3C-style write():
    // one ClipboardItem per call, carrying a Blob of the same MIME type.
    await clipboard.write([new ClipboardItem({ "image/png": new Blob([image.toPNG()], { type: "image/png" }) })]);
    return true;
  });
  ipcMain.handle("reasonix:image-preview", async (event, payload) => {
    // The dock passes { dataURL, path } so the window can offer copy/quote;
    // a bare data URL string still opens the same window.
    const source = typeof payload === "string" ? payload : String(payload?.dataURL || "");
    const imagePath = typeof payload === "string" ? "" : String(payload?.path || "");
    if (!source.startsWith("data:image/")) return false;
    const previewTitle = imagePath ? path.basename(imagePath) : "Reasonix Image Preview";
    const preview = new BrowserWindow({
      // The old Windows host used WS_EX_APPWINDOW without an owner: Explorer
      // grouped it under Reasonix, but minimize/restore stayed native. An
      // Electron parent turns it into an owned window and Windows collapses it
      // into a small desktop caption instead of the grouped taskbar thumbnail.
      ...(process.platform === "win32" ? {} : { parent: currentWindow(event) || undefined }),
      width: 960,
      height: 720,
      minWidth: 360,
      minHeight: 260,
      title: previewTitle,
      backgroundColor: "#101319",
      autoHideMenuBar: true,
      show: false,
      skipTaskbar: false,
      minimizable: true,
      webPreferences: {
        contextIsolation: true,
        nodeIntegration: false,
        sandbox: true,
        preload: path.join(__dirname, "image_preview_preload.cjs"),
        additionalArguments: [`--reasonix-image-preview-path=${imagePath}`],
      },
    });
    const html = imagePreviewHTML(source);
    const encoded = encodeURIComponent(html);
    if (encoded.length <= 1500000) {
      await preview.loadURL(`data:text/html;charset=utf-8,${encoded}`);
    } else {
      // Chromium caps a data: URL at 2 MB. A picture bigger than that used to
      // make loadURL throw, which the renderer read as "no native preview" and
      // quietly fell back to the in-page window — no toolbar, no context menu.
      // document.write carries the same HTML over IPC, which has no such cap.
      await preview.loadURL("about:blank");
      await preview.webContents.executeJavaScript(
        `document.open();document.write(${JSON.stringify(html)});document.close();`
      );
    }
    preview.setTitle(previewTitle);
    preview.show();
    return true;
  });
  ipcMain.handle("reasonix:image-preview-copy-text", async (_event, text) => {
    await clipboard.writeText(String(text || ""));
    return true;
  });
  ipcMain.handle("reasonix:image-preview-quote", (_event, imagePath) => {
    const target = mainWindow;
    if (!target || target.isDestroyed()) return false;
    target.webContents.send("reasonix:image-quote", String(imagePath || ""));
    return true;
  });
  ipcMain.handle("reasonix:notify", (_event, title) => {
    if (Notification.isSupported()) {
      const notification = new Notification({ title: "Reasonix Studio", body: String(title || "会话已完成") });
      notification.on("click", () => {
        showMainWindow();
        mainWindow?.flashFrame(false);
      });
      notification.show();
    }
    if (mainWindow && !mainWindow.isFocused()) mainWindow.flashFrame(true);
  });
  ipcMain.handle("reasonix:unread", (_event, count) => {
    const unread = Math.max(0, Number(count) || 0);
    app.setBadgeCount(unread);
    tray?.setToolTip(unread > 0 ? `Reasonix Studio · ${unread} 个任务已完成` : "Reasonix Studio");
    if (unread === 0) mainWindow?.flashFrame(false);
  });
  ipcMain.handle("reasonix:window-minimise", (event) => currentWindow(event)?.minimize());
  ipcMain.handle("reasonix:window-toggle-maximise", (event) => {
    const window = currentWindow(event);
    if (!window) return;
    if (window.isMaximized()) window.unmaximize(); else window.maximize();
  });
  ipcMain.handle("reasonix:window-is-maximised", (event) => !!currentWindow(event)?.isMaximized());
  ipcMain.handle("reasonix:window-close", (event) => currentWindow(event)?.close());
};

const createWindow = async (url) => {
  const windowsFrame = process.platform === "linux";
  const window = new BrowserWindow({
    width: 1440,
    height: 920,
    minWidth: 880,
    minHeight: 620,
    show: false,
    frame: windowsFrame,
    titleBarStyle: process.platform === "darwin" ? "hiddenInset" : "default",
    backgroundColor: "#0b0e13",
    autoHideMenuBar: true,
    webPreferences: {
      preload: path.join(__dirname, "preload.cjs"),
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
    },
  });
  window.webContents.setWindowOpenHandler(({ url: requested }) => {
    if (/^https?:/i.test(requested)) void shell.openExternal(requested);
    return { action: "deny" };
  });
  window.webContents.on("will-navigate", (event, requested) => {
    const current = new URL(url).origin;
    if (new URL(requested).origin !== current) event.preventDefault();
  });
  window.once("ready-to-show", () => window.show());
  window.on("focus", () => window.flashFrame(false));
  window.webContents.on("console-message", (event, level, message) => {
    const detail = level && typeof level === "object" ? level : { message };
    const text = typeof detail.message === "string" ? detail.message : "";
    if (!text) return;
    const where = detail.sourceId ? ` (${String(detail.sourceId).split("/").pop()}:${detail.lineNumber ?? ""})` : "";
    writeLog("UI", `${text}${where}`);
  });
  window.webContents.on("render-process-gone", (_event, details) => writeLog("FATAL", "render-process-gone", details));
  window.webContents.on("did-fail-load", (_event, code, description, failedUrl) => writeLog("ERROR", `did-fail-load ${code} ${description} ${failedUrl}`));
  window.on("unresponsive", () => writeLog("WARN", "window unresponsive"));
  window.on("responsive", () => writeLog("INFO", "window responsive"));
  window.on("minimize", () => writeLog("INFO", "window minimize"));
  window.on("restore", () => writeLog("INFO", "window restore"));
  window.on("show", () => writeLog("INFO", "window show"));
  window.on("hide", () => writeLog("INFO", "window hide"));
  window.on("close", (event) => {
    if (quitting) return;
    if (launchHandshake?.closeBehavior === "background" && tray) {
      event.preventDefault();
      window.hide();
      return;
    }
    event.preventDefault();
    void gracefulQuit();
  });
  window.on("closed", () => {
    if (mainWindow === window) mainWindow = null;
  });
  require("./mobile.cjs").registerMobile(ipcMain, window, manager);
  require("./pane_events.cjs").registerPaneEvents(window.webContents, launchHandshake, writeLog);
  await window.loadURL(url);
  mainWindow = window;
  manager.setMainWindow(window);
};

// 渲染进程卡死时主进程还活着，用心跳把「没有响应」写进日志。
function startRendererWatchdog() {
  setInterval(() => {
    const target = mainWindow;
    if (!target || target.isDestroyed()) return;
    const started = Date.now();
    let answered = false;
    target.webContents.executeJavaScript("1").then(
      () => { answered = true; },
      () => { answered = true; },
    );
    setTimeout(() => {
      if (!answered) writeLog("WARN", `renderer unresponsive: no reply in ${Date.now() - started}ms`);
    }, 4000);
  }, 5000);
}

const forceShutdown = () => {
  manager?.close();
  controlServer?.close();
  tray?.destroy();
  tray = null;
  if (sidecar && !sidecar.killed) sidecar.kill();
};

const gracefulQuit = () => {
  if (shutdownPromise) return shutdownPromise;
  writeLog("INFO", "graceful quit requested");
  quitting = true;
  shutdownPromise = (async () => {
    if (launchHandshake) {
      const shutdownURL = new URL("/desktop/shutdown", launchHandshake.url);
      try {
        await fetch(shutdownURL, {
          method: "POST",
          headers: { Authorization: `Bearer ${launchHandshake.token}` },
          signal: AbortSignal.timeout(8000),
        });
        await Promise.race([
          sidecarExit,
          new Promise((resolve) => setTimeout(resolve, 8000)),
        ]);
      } catch (error) {
        console.error("Reasonix kernel graceful shutdown failed", error);
      }
    }
    forceShutdown();
    app.quit();
  })();
  return shutdownPromise;
};

async function bootstrap() {
  if (process.platform === "win32") app.setAppUserModelId(STUDIO_APP_USER_MODEL_ID);
  const requestedPort = Number(process.env.REASONIX_ELECTRON_DEBUG_PORT || 0);
  const debugPort = Number.isInteger(requestedPort) && requestedPort > 0 && requestedPort < 65536
    ? requestedPort
    : await reservePort();
  app.commandLine.appendSwitch("remote-debugging-address", "127.0.0.1");
  app.commandLine.appendSwitch("remote-debugging-port", String(debugPort));
  app.commandLine.appendSwitch("disable-features", "CalculateNativeWinOcclusion");
  if (!app.requestSingleInstanceLock()) {
    app.quit();
    return;
  }
  app.on("second-instance", () => {
    if (!mainWindow) return;
    if (mainWindow.isMinimized()) mainWindow.restore();
    mainWindow.show();
    mainWindow.focus();
  });
  writeLog("INFO", `bootstrap pid=${process.pid} electron=${process.versions.electron} packaged=${app.isPackaged} debugPort=${debugPort} logDir=${LOG_DIR}`);
  await app.whenReady();
  writeLog("INFO", "app ready");
  const debugOrigin = `http://127.0.0.1:${debugPort}`;
  await waitForDebug(debugOrigin);
  manager = new BrowserManager(debugOrigin);
  const token = crypto.randomBytes(32).toString("hex");
  const control = await startControlServer(manager, token);
  controlServer = control.server;
  wireIPC();
  const handshake = await startSidecar({ debugOrigin, controlOrigin: control.origin, token });
  launchHandshake = handshake;
  manager.setHub(handshake.url, handshake.token);
  await createWindow(handshake.url);
  writeLog("INFO", `window created url=${handshake.url}`);
  createTray();
  startRendererWatchdog();
  app.on("activate", () => {
    if (mainWindow) showMainWindow();
    else void createWindow(handshake.url);
  });
}

app.on("before-quit", (event) => {
  if (quitting) return;
  event.preventDefault();
  void gracefulQuit();
});
app.on("window-all-closed", () => {
  if (process.platform !== "darwin" && !quitting) void gracefulQuit();
});

bootstrap().catch((error) => {
  writeLog("FATAL", "bootstrap failed", error);
  const message = error instanceof Error ? error.stack || error.message : String(error);
  dialog.showErrorBox("Reasonix Studio could not start", message);
  quitting = true;
  forceShutdown();
  app.quit();
});
