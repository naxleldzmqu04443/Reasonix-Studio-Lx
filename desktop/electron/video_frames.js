"use strict";

const video = document.querySelector("video");
const canvas = document.querySelector("canvas");

function waitFor(event, action) {
  return new Promise((resolve, reject) => {
    const cleanup = () => {
      clearTimeout(timer);
      video.removeEventListener(event, ready);
      video.removeEventListener("error", fail);
    };
    const ready = () => { cleanup(); resolve(); };
    const fail = () => { cleanup(); reject(new Error("Cannot decode video. Check the file and codec.")); };
    const timer = setTimeout(fail, 15000);
    video.addEventListener(event, ready);
    video.addEventListener("error", fail);
    action();
  });
}

async function openVideo(url) {
  await waitFor("loadeddata", () => { video.src = url; });
  if (!video.videoWidth || !video.videoHeight || !Number.isFinite(video.duration) || video.duration <= 0)
    throw new Error("Expected a finite video with a visual track");
  return { width: video.videoWidth, height: video.videoHeight, duration: video.duration };
}

async function readFrame({second, crop, width, height}) {
  const [x,y,w,h] = crop;
  if (![x,y,w,h,width,height].every(Number.isSafeInteger) || x < 0 || y < 0 ||
      w <= 0 || h <= 0 || x+w > video.videoWidth || y+h > video.videoHeight ||
      width <= 0 || height <= 0 || width > 4096 || height > 4096 ||
      !Number.isFinite(second) || second < 0 || second >= video.duration)
    throw new Error("Invalid frame bounds");
  if (video.currentTime !== second)
    await waitFor("seeked", () => { video.currentTime = second; });
  if (canvas.width !== width) canvas.width = width;
  if (canvas.height !== height) canvas.height = height;
  const ctx = canvas.getContext("2d", {alpha:false, willReadFrequently:true});
  ctx.imageSmoothingQuality = "high";
  ctx.drawImage(video, x,y,w,h, 0,0,width,height);
  return canvas.toDataURL("image/png").split(",")[1];
}
