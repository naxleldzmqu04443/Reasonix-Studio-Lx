"use strict";

const fs = require("node:fs");
const path = require("node:path");

// Check the binary actually copied by electron-builder. Prebuilt sidecars
// may come from another OS, so inspect Go build info without running them.
module.exports = async ({appOutDir, electronPlatformName, packager}) => {
  const mac = electronPlatformName === "darwin" || electronPlatformName === "mas";
  const resources = mac
    ? path.join(appOutDir, packager.appInfo.productFilename + ".app", "Contents", "Resources")
    : path.join(appOutDir, "resources");
  const host = path.join(resources, "bin",
    electronPlatformName === "win32" ? "reasonix-electron-host.exe" : "reasonix-electron-host");
  const bytes = fs.readFileSync(host);
  const marker = Buffer.from("build\t-tags=");
  const start = bytes.indexOf(marker);
  const end = bytes.indexOf(10, start + marker.length);
  const tags = start < 0 || end < 0 ? [] :
    bytes.toString("utf8", start + marker.length, end).split(/[,\s"]+/);
  if (!tags.includes("desktop")) {
    throw new Error("Missing desktop browser support in " + host +
      ". Rebuild electron-host with go build -tags desktop before packaging.");
  }
  console.log("Verified desktop build tag in " + host);
};
