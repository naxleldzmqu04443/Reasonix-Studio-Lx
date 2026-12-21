"use strict";

function setupImagePreview() {
  const viewport = document.getElementById("viewport");
  const image = document.getElementById("image");
  const percent = document.getElementById("percent");
  let scale = 1;
  let fitMode = true;
  let pan = { x: 0, y: 0 };
  let drag = null;

  const fitScale = () => image.naturalWidth && image.naturalHeight && viewport.clientWidth && viewport.clientHeight
    ? Math.min(viewport.clientWidth / image.naturalWidth, viewport.clientHeight / image.naturalHeight, 1)
    : 1;

  function render() {
    const width = image.naturalWidth * scale;
    const height = image.naturalHeight * scale;
    const maxX = Math.max(0, (width - viewport.clientWidth) / 2);
    const maxY = Math.max(0, (height - viewport.clientHeight) / 2);
    pan.x = Math.max(-maxX, Math.min(maxX, pan.x));
    pan.y = Math.max(-maxY, Math.min(maxY, pan.y));
    image.style.width = width + "px";
    image.style.height = height + "px";
    image.style.transform = "translate(" + pan.x + "px, " + pan.y + "px) translate(-50%, -50%)";
    viewport.dataset.pan = maxX > 0 || maxY > 0 ? "true" : "false";
    percent.textContent = Math.round(scale * 100) + "%";
  }

  function fit() {
    fitMode = true;
    scale = fitScale();
    pan = { x: 0, y: 0 };
    render();
  }

  function zoom(nextScale, x, y) {
    if (!image.naturalWidth) return;
    fitMode = false;
    const next = Math.max(Math.min(0.1, fitScale()), Math.min(8, nextScale));
    const ratio = next / scale;
    pan.x += (x - pan.x) * (1 - ratio);
    pan.y += (y - pan.y) * (1 - ratio);
    scale = next;
    render();
  }

  viewport.addEventListener("wheel", (event) => {
    event.preventDefault();
    const rect = viewport.getBoundingClientRect();
    const delta = event.deltaY * (event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? viewport.clientHeight : 1);
    zoom(scale * Math.exp(-delta * 0.0015), event.clientX - rect.left - rect.width / 2, event.clientY - rect.top - rect.height / 2);
  }, { passive: false });
  viewport.addEventListener("pointerdown", (event) => {
    if (event.button !== 0 || viewport.dataset.pan !== "true") return;
    drag = { id: event.pointerId, x: event.clientX, y: event.clientY, pan: { ...pan } };
    viewport.setPointerCapture(event.pointerId);
    viewport.dataset.dragging = "true";
  });
  viewport.addEventListener("pointermove", (event) => {
    if (!drag || drag.id !== event.pointerId) return;
    pan = { x: drag.pan.x + event.clientX - drag.x, y: drag.pan.y + event.clientY - drag.y };
    render();
  });
  const endDrag = (event) => {
    if (!drag || drag.id !== event.pointerId) return;
    drag = null;
    delete viewport.dataset.dragging;
  };
  viewport.addEventListener("pointerup", endDrag);
  viewport.addEventListener("pointercancel", endDrag);
  viewport.addEventListener("lostpointercapture", endDrag);
  viewport.addEventListener("dblclick", fit);
  document.getElementById("minus").addEventListener("click", () => zoom(scale / 1.25, 0, 0));
  document.getElementById("plus").addEventListener("click", () => zoom(scale * 1.25, 0, 0));
  document.getElementById("actual").addEventListener("click", () => zoom(1, 0, 0));
  document.getElementById("fit").addEventListener("click", fit);
  window.addEventListener("resize", () => fitMode ? fit() : render());
  image.addEventListener("load", fit);
  if (image.complete) fit();
}

function imagePreviewHTML(source) {
  const escaped = source.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  return `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="color-scheme" content="dark">
<style>
html,body{margin:0;width:100%;height:100%;overflow:hidden;background:#101319;color:#e0e5ee;font:13px system-ui,sans-serif}
body{display:flex;flex-direction:column}
#viewport{position:relative;flex:1;min-height:0;overflow:hidden;touch-action:none;user-select:none}
#viewport[data-pan="true"]{cursor:grab}#viewport[data-dragging="true"]{cursor:grabbing}
#image{position:absolute;left:50%;top:50%;pointer-events:none;user-select:none}
nav{display:flex;flex:none;justify-content:center;align-items:center;gap:7px;padding:8px;background:#161a21;border-top:1px solid #2c323d}
button{height:28px;padding:0 10px;border:1px solid #3a4350;border-radius:5px;background:#222833;color:inherit;cursor:pointer;font:inherit}
button:hover{background:#374255}button:focus-visible{outline:2px solid #7197ff;outline-offset:2px}
#percent{min-width:48px;text-align:center;font-variant-numeric:tabular-nums}
</style></head><body>
<main id="viewport"><img id="image" alt="图片预览" draggable="false" src="${escaped}"></main>
<nav aria-label="缩放">
<button id="minus" title="缩小" aria-label="缩小">−</button>
<span id="percent">100%</span>
<button id="plus" title="放大" aria-label="放大">＋</button>
<button id="actual" title="原始尺寸（100%）">原始尺寸</button>
<button id="fit" title="适应窗口">适应窗口</button>
</nav>
<script>(${setupImagePreview.toString()})();</script>
</body></html>`;
}

module.exports = { imagePreviewHTML, setupImagePreview };
