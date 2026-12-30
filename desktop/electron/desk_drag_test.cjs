"use strict";
const assert=require("node:assert/strict");
const vm=require("node:vm");
const fs=require("node:fs");
const calls=[],handlers={},dot={setPointerCapture(){},releasePointerCapture(){}};
const api={addEventListener:(name,fn)=>handlers[name]=fn};
vm.runInNewContext(fs.readFileSync(__dirname+"/desk_stream.js","utf8"),{
  window:api,document:{...api,querySelector:id=>id==="#dot"?dot:{}},
  RTCRtpSender:{getCapabilities:()=>({codecs:[]})},innerWidth:46,innerHeight:46,
  share:{on(){},send:(op,value)=>calls.push([op,value])}
});
const event=(x,buttons=1)=>({clientX:12,clientY:27,screenX:x,screenY:400,button:0,buttons,pointerId:1,preventDefault(){}});
calls.length=0;
dot.onpointerdown(event(400));
handlers.pointermove(event(403));
handlers.pointerup(event(401,0));
assert.deepEqual(calls.map(c=>c[0]),["expand"]);
calls.length=0;
dot.onpointerdown(event(400));
for(const x of [345,285,201,400])handlers.pointermove(event(x));
handlers.pointerup(event(400,0));
handlers.pointermove(event(451));
assert.equal(calls.length,5);
for(const [op,v] of calls){
  assert.equal(op,"drag");
  assert.equal(v.x,12/46);
  assert.equal(v.y,27/46);
}
calls.length=0;
dot.onpointerdown(event(500));
dot.onlostpointercapture(event(500));
handlers.pointermove(event(370));
handlers.pointerup(event(510,0));
assert.equal(calls.length,0);
dot.onpointerdown(event(500));
handlers.pointerup(event(480,0));
assert.deepEqual(calls.map(c=>c[0]),["drag"]);
console.log("PASS click, drift, return to origin, release, lost capture, fast drag");
