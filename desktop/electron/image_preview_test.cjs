"use strict";

const assert = require("node:assert/strict");
const { imagePreviewHTML, setupImagePreview } = require("./image_preview.cjs");

class Element {
  constructor() {
    this.style = {};
    this.dataset = {};
    this.handlers = {};
  }
  addEventListener(name, handler) { this.handlers[name] = handler; }
  emit(name, event = {}) { this.handlers[name](event); }
  getBoundingClientRect() { return { left: 0, top: 0, width: this.clientWidth, height: this.clientHeight }; }
  setPointerCapture() {}
}

const elements = Object.fromEntries(["viewport", "image", "percent", "minus", "plus", "actual", "fit"].map((id) => [id, new Element()]));
const { viewport, image, percent } = elements;
Object.assign(viewport, { clientWidth: 600, clientHeight: 400 });
Object.assign(image, { naturalWidth: 1200, naturalHeight: 600, complete: true });
global.document = { getElementById: (id) => elements[id] };
global.window = new Element();
setupImagePreview();

assert.equal(percent.textContent, "50%");
assert.equal(image.style.width, "600px");
elements.plus.emit("click");
assert.equal(percent.textContent, "63%");
viewport.emit("wheel", { deltaY: -180, deltaMode: 0, clientX: 300, clientY: 200, preventDefault() {} });
assert.ok(parseFloat(image.style.width) > 750);
elements.actual.emit("click");
assert.equal(percent.textContent, "100%");
assert.equal(image.style.width, "1200px");
viewport.emit("pointerdown", { button: 0, pointerId: 1, clientX: 300, clientY: 200 });
viewport.emit("pointermove", { pointerId: 1, clientX: 900, clientY: 200 });
assert.match(image.style.transform, /translate\(300px, 0px\)/);
viewport.emit("pointerup", { pointerId: 1 });
viewport.emit("dblclick");
assert.equal(image.style.width, "600px");
assert.equal(viewport.dataset.pan, "false");
viewport.clientWidth = 300;
window.emit("resize");
assert.equal(percent.textContent, "25%");
const html = imagePreviewHTML('data:image/test;base64,"<&');
assert.ok(html.includes('data:image/test;base64,&quot;&lt;&amp;'));
assert.ok(html.includes("setupImagePreview"));
process.stdout.write("native image zoom, drag, fit and resize: ok\n");
