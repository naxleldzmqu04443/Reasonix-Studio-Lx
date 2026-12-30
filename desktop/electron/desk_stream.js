"use strict";
const q=s=>document.querySelector(s);
const caps=RTCRtpSender.getCapabilities("video").codecs;
const codecs=["AV1","H264","VP8","VP9"].filter(c=>caps.some(v=>v.mimeType.toUpperCase()==="VIDEO/"+c));
let session,started=0,ticker=0;

const pad=n=>String(n).padStart(2,"0");
function tick(){
  if(!started)return;
  const s=Math.max(0,Math.floor((Date.now()-started)/1000));
  q("#clock").textContent=pad(Math.floor(s/3600))+":"+pad(Math.floor(s/60)%60)+":"+pad(s%60);
}
function clock(at){
  started=at||Date.now();
  clearInterval(ticker);tick();
  ticker=setInterval(tick,1000);
}

// 折叠成角落的小圆点：按住拖动，松手没移动就展开控制条。
const dot=q("#dot");
let press=null;
function dragTo(e){
  const p=press;
  if(!p||p.id!==e.pointerId)return;
  if(!p.moved&&Math.hypot(e.screenX-p.x,e.screenY-p.y)<=4)return;
  p.moved=true;
  share.send("drag",p.anchor);
}
function endDrag(e){
  const p=press;
  if(!p||(e&&p.id!==e.pointerId))return;
  if(e)dragTo(e);
  press=null;
  try{dot.releasePointerCapture(p.id)}catch{}
  if(e&&!p.moved)share.send("expand");
}
dot.onpointerdown=e=>{
  if(e.button!==0||press)return;
  press={x:e.screenX,y:e.screenY,id:e.pointerId,moved:false,anchor:{x:e.clientX/innerWidth,y:e.clientY/innerHeight}};
  try{dot.setPointerCapture(e.pointerId)}catch{}
  e.preventDefault();
};
window.addEventListener("pointermove",e=>{
  if(press?.id!==e.pointerId)return;
  if(e.buttons&1)dragTo(e);else endDrag(null);
},true);
window.addEventListener("pointerup",endDrag,true);
dot.onpointercancel=dot.onlostpointercapture=e=>{if(press?.id===e.pointerId)endDrag(null)};
window.addEventListener("blur",()=>endDrag(null));
document.addEventListener("visibilitychange",()=>{if(document.hidden)endDrag(null)});
dot.oncontextmenu=e=>e.preventDefault();
q("#stop").onclick=()=>share.send("stop");
q("#fold").onclick=()=>share.send("collapse");
share.on("mode",({mode})=>{
  q("#dot").hidden=mode!=="collapsed";
  q("#bar").hidden=mode!=="expanded";
});

function close(s){
  if(!s)return;
  session=null;
  clearInterval(ticker);started=0;
  s.peer.close();
  s.stream?.getTracks().forEach(t=>t.stop());
}
function videoLimits(width,height,quality){
  const fps=[10,15,18,24,30,45,60].includes(quality.fps)?quality.fps:18;
  const h=quality.height;
  const size=[480,720,1080,1440,2160].includes(h)?Math.min(h/Math.min(width,height),h*16/9/Math.max(width,height)):
    h===-1?1:Math.min(1600/width,1050/height);
  const even=v=>Math.max(2,Math.floor(v*Math.min(size,1)/2)*2);
  return {maxFrameRate:fps,maxWidth:even(width),maxHeight:even(height)};
}
share.on("cursor",line=>{
  const ch=session?.channel;
  if(ch?.readyState==="open"&&ch.bufferedAmount<4096)ch.send(line);
});
share.on("offer",async({source,serial,sdp,width,height,quality,iceServers,startedAt})=>{
  close(session);
  clock(startedAt);
  const peer=new RTCPeerConnection({iceServers});
  const s=session={peer};
  const emit=(cmd,data={})=>{if(s===session)share.send(cmd,{serial,...data})};
  const finish=()=>{if(session===s){emit("end");close(s)}};
  try{
    // 手机切后台时 WebRTC 会短暂 disconnected，等它恢复；真的 failed 才收尾。
    peer.onconnectionstatechange=()=>{
      if(peer.connectionState==="failed")finish();
    };
    peer.ondatachannel=({channel})=>{
      if(s.channel||channel.label!=="control"){channel.close();return}
      s.channel=channel;
      channel.onopen=()=>{q("#status").textContent="手机正在控制桌面"};
      channel.onclose=channel.onerror=finish;
      channel.onmessage=({data})=>{
        if(typeof data!=="string"||data.length>10000)return finish();
        try{
          const input=JSON.parse(data);
          if(input.op==="clipboard")return share.send("clipboard",typeof input.text==="string"?input.text:"");
          emit("event",{input});
        }catch{finish()}
      };
    };
    const limits=videoLimits(width,height,quality);
    const video={mandatory:{chromeMediaSource:"desktop",chromeMediaSourceId:source,...limits}};
    const withAudio=quality.audio===true && /^m=audio [1-9]/m.test(sdp);
    let stream;
    try{
      stream=await navigator.mediaDevices.getUserMedia({video,
        audio:withAudio?{mandatory:{chromeMediaSource:"desktop"}}:false});
    }catch(error){
      if(!withAudio||session!==s)throw error;
      stream=await navigator.mediaDevices.getUserMedia({audio:false,video});
    }
    if(session!==s){stream.getTracks().forEach(t=>t.stop());return}
    s.stream=stream;
    const track=stream.getVideoTracks()[0];
    track.contentHint="detail";
    track.onended=finish;
    const sender=peer.addTrack(track,stream);
    const audio=stream.getAudioTracks()[0];
    if(audio)peer.addTrack(audio,stream);
    await peer.setRemoteDescription({type:"offer",sdp});
    if(codecs.includes(quality.codec)){
      const preferred=c=>c.mimeType.toUpperCase()==="VIDEO/"+quality.codec;
      peer.getTransceivers().find(t=>t.sender===sender)?.setCodecPreferences([...caps.filter(preferred),...caps.filter(c=>!preferred(c))]);
    }
    await peer.setLocalDescription(await peer.createAnswer());
    const params=sender.getParameters();
    const kbps=Number.isInteger(quality.kbps)?Math.max(300,Math.min(30000,quality.kbps)):500;
    params.encodings[0].maxFramerate=limits.maxFrameRate;
    params.encodings[0].maxBitrate=kbps*1000;
    await sender.setParameters(params);
    await new Promise(done=>{
      if(peer.iceGatheringState==="complete")return done();
      peer.onicegatheringstatechange=()=>{if(peer.iceGatheringState==="complete")done()};
      setTimeout(done,2300);
    });
    emit("answer",{sdp:peer.localDescription.sdp,audio:!!audio});
  }catch(error){
    emit("answer",{error:"桌面共享失败 · "+error.message});
    if(session===s)close(s);
  }
});
share.on("clipboard",text=>{
  const ch=session?.channel;
  if(!ch||ch.readyState!=="open")return;
  try{ch.send(JSON.stringify({op:"clipboard",text:String(text||"").slice(0,200000)}))}catch{}
});
share.send("ready",{codecs});
