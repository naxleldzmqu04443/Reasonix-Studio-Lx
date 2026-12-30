"use strict";
const {execFileSync}=require("node:child_process");
const path=require("node:path");
const fs=require("node:fs");

module.exports=async ({electronPlatformName})=>{
  if(electronPlatformName!=="win32")return;
  const out=path.join(__dirname,"bin","win-x64","reasonix-desk-input.exe");
  fs.mkdirSync(path.dirname(out),{recursive:true});
  execFileSync("go",["build","-trimpath","-ldflags=-s -w","-o",out,"./deskinput"],{
    cwd:path.resolve(__dirname,".."),stdio:"inherit",windowsHide:true,
    env:{...process.env,GOOS:"windows",GOARCH:"amd64",CGO_ENABLED:"0"}
  });
};