import type {AgentPort, BrowserTab} from "../port/port";
import {electronBrowser} from "../port/electron";

const codecs=["AV1","H264","VP8","VP9"];
export function senderCodecs(){
  const list=RTCRtpSender.getCapabilities?.("video")?.codecs;
  return list ? codecs.filter(name=>list.some(c=>c.mimeType.toUpperCase()==="VIDEO/"+name)) : [];
}

export function mirrorOptions(raw?:Record<string,unknown>){
  const fps=Number(raw?.fps), kbps=Number(raw?.kbps), height=Number(raw?.height);
  const codec=String(raw?.codec||"").toUpperCase();
  return {
    fps:[10,15,18,24,30,45,60].includes(fps)?fps:18,
    kbps:Number.isInteger(kbps)&&kbps>=300&&kbps<=30000?kbps:500,
    audio:raw?.audio===true,
    height:[480,720,1080,1440,2160,-1].includes(height)?height:0,
    codec:codecs.includes(codec)?codec:"auto"
  };
}

// Keep the tab's aspect ratio. Do not resize the PC user's dock to fill a preset.
export function captureSize(width:number,height:number,limit:number){
  const w=Math.max(width,height),h=Math.min(width,height);
  const scale=limit===0?Math.min(1,1600/width,1050/height):
    limit<0?1:Math.min(1,limit*16/9/w,limit/h);
  const even=(v:number)=>Math.max(2,Math.floor(v*scale/2)*2);
  return {maxWidth:even(width),maxHeight:even(height)};
}

export function preferCodec(transceiver:RTCRtpTransceiver|undefined,codec:string){
  if(!transceiver?.setCodecPreferences||codec==="auto")return;
  const list=RTCRtpSender.getCapabilities?.("video")?.codecs??[];
  const matches=(c:{mimeType:string})=>c.mimeType.toUpperCase()==="VIDEO/"+codec;
  if(list.some(matches)){
    try{ transceiver.setCodecPreferences([...list.filter(matches),...list.filter(c=>!matches(c))]); }
    catch { /* Receiver preferences still apply on older Chromium builds. */ }
  }
}

export function webAddress(raw:string){
  const text=raw.trim();
  if(text==="about:blank")return text;
  if(!text||text.length>8192||/[\s\\]/.test(text))throw Error("请输入有效网址");
  const local=/^(localhost|127\.0\.0\.1|\[::1\]|\d{1,3}(\.\d{1,3}){3})(:\d+)?(\/|$)/i.test(text);
  const candidate=/^https?:\/\//i.test(text)?text:(local?"http://":"https://")+text;
  if(/^[a-z][a-z\d+.-]*:/i.test(text)&&!/^https?:\/\//i.test(text)&&!/^[\w.-]+:\d+(?:\/|$)/.test(text))
    throw Error("仅支持 HTTP 或 HTTPS 网址");
  const url=new URL(candidate);
  if(url.username||url.password)throw Error("请勿在网址中包含登录凭据");
  return url.href;
}

export async function browserCommand(port:AgentPort,tabs:BrowserTab[],op:string,id:string,url:string){
  const tab=tabs.find(t=>t.id===id);
  const bridge=electronBrowser();
  if(op==="new"||op==="open"){
    if(!port.browserOpen)throw Error("当前会话不支持浏览器");
    if(op==="open"&&id&&!tab)throw Error("标签页已关闭");
    const create=op==="new"||!tab;
    const opened=await port.browserOpen(op==="new"?"about:blank":webAddress(url),create?"":id,create);
    if(opened.target)await bridge?.activate(opened.target);
    return;
  }
  if(!tab)throw Error("标签页已关闭");
  if(op==="activate"&&port.browserActivate){
    const next=await port.browserActivate(id);
    if(next.target)await bridge?.activate(next.target);
  }else if(op==="close"&&port.browserClose){
    await port.browserClose(id);
  }else if(op==="back"||op==="forward"||op==="reload"||op==="reset_viewport"){
    if(op!=="reset_viewport"&&bridge&&tab.target)await bridge[op](tab.target);
    else if(port.browserInput)await port.browserInput({tab:id,action:op});
    else throw Error("此操作不可用");
  }else throw Error("不支持的浏览器操作");
}
