import {mirrorOptions,captureSize,preferCodec,senderCodecs,browserCommand} from "./mobileBrowser";
import type {RateTrail} from "./num";
import {agentsOf} from "./delegation";
import {tasksOf} from "./panels/Agents";
import {sessionMoney,tokens} from "../i18n/format";
import {useEffect, useRef} from "react";
import type {AgentPort, BrowserTab, PendingSteer, ContextBreakdown, SessionStatus} from "../port/port";
import {isWorkspaceAction} from "./mobileWorkspaces";
import type {SessionState, Item} from "../state/session";
import {electronBrowser} from "../port/electron";
import {splitQueuedSteerAttachments} from "./queued_steer_attachments";
import type {Attachment} from "../port/port";
import {type MobileImageRegistry,imageAttachmentRefs} from "./ImagePreview";

declare global {
  interface Window {
    companion?: {
      invoke(name:string,value?:unknown):Promise<any>;
      listen(name:string,fn:(arg:any)=>void):()=>void;
    };
  }
}

type Answers = {questionId:string;selected:string[]}[];
type Context = {
  ctx:ContextBreakdown|null; tps:number; rateTrail:RateTrail; status:SessionStatus|null;
  refreshRuntimeState:()=>void; active:boolean; port:AgentPort; runtime:string; title:string; session:SessionState;
  mobileRegistry:MobileImageRegistry; takeSteer:(id:string)=>Promise<string>; refreshSteers:()=>Promise<void>;
  pendingSteers:PendingSteer[]; submit:(text:string)=>Promise<boolean>; imageInputEnabled:boolean; waitHintEnabled?:boolean;
  approve:(item:string,id:string,v:"once"|"deny")=>Promise<void>;
  answer:(item:string,id:string,a:Answers)=>Promise<void>;
};

class Mirror {
  constructor(private readonly others:Map<string,Mirror>,readonly streamId=""){}
  peer?:RTCPeerConnection;
  target="";
  stream?:MediaStream;
  stop(){
    if(this.target&&![...this.others.values()].some(m=>m!==this&&m.target===this.target))
      void window.companion?.invoke("release",this.target);
    this.target="";
    this.stream?.getTracks().forEach(track=>track.stop());
    this.stream=undefined;
    this.peer?.close();
    this.peer=undefined;
  }
  async offer(tab:BrowserTab,sdp:string,iceServers:RTCIceServer[],options:ReturnType<typeof mirrorOptions>){
    this.stop();
    const peer=this.peer=new RTCPeerConnection({iceServers});
    this.target=tab.target;
    const capture=async(audio:boolean)=>{
      const {source,width,height,scale=1}=await window.companion!.invoke("source",tab.target);
      if(peer!==this.peer)throw Error("镜像已关闭");
      const density=options.height===0?1:scale;
      const limits=captureSize(width*density,height*density,options.height);
      const tabSource={chromeMediaSource:"tab",chromeMediaSourceId:source};
      return navigator.mediaDevices.getUserMedia({
        audio:audio?{mandatory:tabSource} as MediaTrackConstraints:false,
        video:{mandatory:{...tabSource,maxFrameRate:options.fps,...limits}} as MediaTrackConstraints
      });
    };
    const withAudio=options.audio && /^m=audio [1-9]/m.test(sdp);
    const stream=await capture(withAudio).catch(err=>{
      if(!withAudio||peer!==this.peer)throw err;
      return capture(false);
    });
    if(peer!==this.peer){stream.getTracks().forEach(t=>t.stop());throw Error("镜像已关闭");}
    this.stream=stream;
    const track=stream.getVideoTracks()[0];
    track.contentHint="detail";
    track.onended=()=>{if(this.peer===peer)this.stop();};
    peer.onconnectionstatechange=()=>{
      if(peer===this.peer && peer.connectionState==="failed")this.stop();
    };
    const sender=peer.addTrack(track,stream);
    const audio=stream.getAudioTracks()[0];
    if(audio)peer.addTrack(audio,stream);
    await peer.setRemoteDescription({type:"offer",sdp});
    preferCodec(peer.getTransceivers().find(t=>t.sender===sender),options.codec);
    await peer.setLocalDescription(await peer.createAnswer());
    const params=sender.getParameters();
    if(params.encodings.length){
      params.encodings[0].maxBitrate=options.kbps*1000;
      params.encodings[0].maxFramerate=options.fps;
      await sender.setParameters(params);
    }
    await new Promise<void>(resolve=>{
      if(peer.iceGatheringState==="complete")return resolve();
      peer.onicegatheringstatechange=()=>{if(peer.iceGatheringState==="complete")resolve();};
      setTimeout(resolve,2200);
    });
    return {sdp:peer.localDescription?.sdp,quality:options,audio:!!audio};
  }
}

function paths(item:Item){
  if(item.t==="user")return imageAttachmentRefs(item.text);
  const tools=item.t==="tool"?[item.tool,...item.children]:item.t==="reads"?item.tools:[];
  return tools.flatMap(t=>t.imagePath?[t.imagePath]:[]);
}

function queueItem(item:PendingSteer){
  const {text,attachments}=splitQueuedSteerAttachments(item.preview);
  const imageCount=attachments.filter(a=>a.attachment.image).length;
  const summary=text.replace(/^\[(?:user_image|referenced_image)\b[^\]]*$/,"").trim() ||
    (imageCount?"":attachments.map(a=>a.attachment.name).filter(Boolean).join(" · "));
  return {...item,preview:summary,thumbnail:imageCount>0,imageCount};
}
function serialize(a:Attachment){
  if(!a.imageId||!a.imageIndex)return a.ref;
  const name=(a.name||a.path.split(/[\\/]/).pop()||"image").replace(/["<>\r\n]/g,"_");
  const head=a.referenced?'referenced_image img_index="'+a.imageIndex+'" ref_index="'+(a.refIndex||0)+'"':
    'user_image img_index="'+a.imageIndex+'"';
  return a.ref+' ['+head+' image_id="'+a.imageId+'" name="'+name+'"]';
}
function mobilePath(c:Context,image:string){
  const sep=image.lastIndexOf(":");
  const item=c.session.items.find(r=>r.id===image.slice(0,sep));
  const path=item&&paths(item)[Number(image.slice(sep+1))];
  if(!path)throw Error("图片已失效");
  return path;
}

function project(item:Item){
  if(item.t==="user"||item.t==="tool"||item.t==="reads")
    return {...item,images:paths(item).map((_,i)=>item.id+":"+i)};
  return item;
}

// Use the pane's reducer as the single source for both clients. On a fresh
// subscription we send the whole state. Afterwards send only changed rows,
// and append the growing assistant text without re-sending its prefix.
export function useCompanion(ctx:Context){
  const latest=useRef(ctx);
  latest.current=ctx;
  const reportRate=useRef(()=>{});
  const dirty=useRef(()=>{});
  useEffect(()=>{
    const bridge=window.companion;
    if(!bridge)return;
    let live=true, epoch:string|null=null, previous:Context|undefined, timer=0;
    let tabs:BrowserTab[]=[], lastTabs="", mirrorEnabled=false;
    const mirrors=new Map<string,Mirror>();
    const stopAll=()=>{for(const m of mirrors.values())m.stop();mirrors.clear();};
    const offLeave=bridge.listen("leave",id=>{mirrors.get(id)?.stop();mirrors.delete(id);});
    const publish=(patch:unknown,targets?:string[])=>bridge.invoke("publish",{epoch,patch,targets,runtime:ctx.runtime});
    const flush=()=>{
      timer=0;
      if(!epoch || !live)return;
      const c=latest.current, s=c.session, old=previous?.session.items??[];
      const changes:unknown[]=[];
      s.items.forEach((item,i)=>{
        const prev=old[i];
        if(prev===item)return;
        if(item.t==="say" && prev?.t==="say" && prev.id===item.id && item.text.startsWith(prev.text) &&
          (item.reasoning??"").startsWith(prev.reasoning??"")){
          changes.push({i,append:{...item,text:item.text.slice(prev.text.length),
            reasoning:item.reasoning?.slice(prev.reasoning?.length??0)}});
        }else changes.push({i,row:project(item)});
      });
      void publish({kind:"state",reset:!previous,runtime:c.runtime,title:c.title,running:s.running,
        canContinue:!s.running&&(s.canContinueResponse||!!c.status?.canContinue),
        modelRef:c.status?.modelRef??"",effort:c.status?.effort||"auto",
        doing:s.doing,error:s.error,count:s.items.length,changes,queue:c.pendingSteers.map(queueItem),mobileComposer:2,waitHintEnabled:!!c.waitHintEnabled,images:c.imageInputEnabled});
      previous=c;
    };
    dirty.current=()=>{if(epoch&&!timer)timer=window.setTimeout(flush,65);};
    let tabUpdate=0;
    const refreshTabs=async()=>{
      const sequence=++tabUpdate;
      const key=epoch;
      if(!key||!mirrorEnabled)return;
      const next=await latest.current.port.browserTabs?.().catch(()=>[])??[];
      if(!live||key!==epoch)return;
      const shown=await electronBrowser()?.list().catch(()=>[])??[];
      if(!live||key!==epoch)return;
      if(sequence!==tabUpdate)return;
      const current=next.find(t=>shown.some(v=>v.target===t.target&&v.active));
      const publicTabs=next.map(t=>{
        const native=shown.find(v=>v.target===t.target);
        return {id:t.id,active:current?current.id===t.id:t.active,
          url:(native?.url||t.url||"").slice(0,8192),title:(native?.title||t.title||"").slice(0,256)};
      });
      const summary=JSON.stringify(publicTabs)+next.map(t=>t.target).join(",");
      tabs=next;
      if(summary===lastTabs)return;
      lastTabs=summary;
      for(const m of mirrors.values())if(!tabs.some(t=>t.target===m.target))m.stop();
      void publish({kind:"tabs",tabs:publicTabs,browserTools:true,audioSupported:true,codecs:senderCodecs()},tabs.map(t=>t.target));
    };
    let timers:string[]|null=null, metricsKey="", tick=0, routerVersion="";
    let routerModel="", modelVersion="";
    const routeUpdate=(e:Event)=>{
      const {port,catalog}=(e as CustomEvent).detail;
      if(port===latest.current.port){
        routerModel=catalog.model;
        modelVersion=catalog.modelVersion;
        routerVersion=catalog.version;
        reportRate.current();
      }else if(routerModel===catalog.model&&catalog.modelVersion!==modelVersion){
        modelVersion=catalog.modelVersion;
        routerVersion=modelVersion;
        reportRate.current();
      }
    };
    window.addEventListener("rx-router",routeUpdate);
    const metrics=(poll=false)=>{
      if(!live||!epoch)return;
      const {session:s,ctx,tps,status,runtime,rateTrail}=latest.current;
      const key=epoch;
      if(poll && tick++%4===0){
        void latest.current.port.schedules().then(result=>{
          if(live&&key===epoch)timers=result.items.map(entry=>entry.prompt.slice(0,120));
        }).catch(()=>{if(key===epoch)timers=null;});
      }
      const agents=tasksOf(s.items).map(({tool,running})=>({
        name:tool.profile?.name||tool.name,count:agentsOf(tool),running
      }));
      const data={kind:"metrics",routerVersion,runtime,metrics:s.metrics,agents,trail:rateTrail.points,peak:rateTrail.peak,tps,
        cost:sessionMoney(s.metrics),plan:s.plan,timers,
        jobs:status?.jobs?.map(j=>({label:j.label,status:j.status}))??[],
        duration:status?.runDurationMs??0,lastDuration:status?.lastRunDurationMs??0,ctx,
        contextLabel:ctx?.window?tokens(ctx.used)+" / "+tokens(ctx.window):"—",
        threshold:ctx?.compactAt?tokens(ctx.compactAt).replace(/k$/,"K"):"—"};
      const signature=JSON.stringify(data);
      if(signature!==metricsKey){metricsKey=signature;void publish(data);}
    };
    reportRate.current=metrics;
    const meter=window.setInterval(()=>metrics(true),1000);
    const interval=window.setInterval(refreshTabs,1800);
    const offSync=bridge.listen("bindings",async bindings=>{
      const key=bindings?.[ctx.runtime]??null;
      if(key===epoch)return;
      stopAll(); previous=undefined; epoch=key; lastTabs=""; tabs=[]; mirrorEnabled=false;
      clearTimeout(timer);timer=0;
      if(key){
        flush();
        timers=null;metricsKey="";tick=0;metrics(true);
        const status=await bridge.invoke("status");
        if(key===epoch && live){mirrorEnabled=status.mirror;void refreshTabs();}
      }
    });
    // Only opaque handles cross the wire. Resolve all references against this
    // pane's transcript or files returned by the desktop attachment API.
    const staged=new Map<string,{owner:string;attachment:Attachment;serialized:string}>();
    const uploads=new Map<string,{name:string;mime:string;parts:Uint8Array<ArrayBuffer>[]}>();
    const stage=(owner:string,attachment:Attachment,serialized=serialize(attachment))=>{
      const handle=crypto.randomUUID();
      if(staged.size>=512)staged.delete(staged.keys().next().value!);
      staged.set(handle,{owner,attachment,serialized});
      return {handle,name:attachment.name||attachment.path.split(/[\\/]/).pop(),image:!!attachment.image};
    };
    const lookup=(owner:string,handle:string)=>{
      const entry=staged.get(handle);
      if(!entry||entry.owner!==owner)throw Error("附件已失效，请重新添加");
      return entry;
    };
    let sending=false,changingModel=false,editing=false,memoryBusy=false;
    const run=async(data:any,key:string)=>{
      const c=latest.current;
      if(!live||data.runtime!==c.runtime)throw Error("PC 会话已切换，请重新确认");
      const row=c.session.items.find(r=>r.id===data.item);
      const mirror=mirrors.get(data.client)??new Mirror(mirrors);
      switch(data.action){
        case "memories":
        case "saveMemory":
        case "deleteMemory":{
          const write=data.action!=="memories";
          if(memoryBusy)throw Error("正在同步记忆，请稍候");
          if(write)memoryBusy=true;
          try{
            const list=async()=>({memories:(await c.port.memories()).memories.map(m=>({
              name:m.name,title:m.title,description:m.description,body:m.body,scope:m.scope,
              revision:m.revision,updatedAt:m.updatedAt,activation:m.activation
            }))});
            const catalog=await list();
            if(!write)return catalog;
            if(!live||key!==epoch||latest.current.runtime!==c.runtime)throw Error("会话已切换");
            const matches=catalog.memories.filter(m=>m.name===data.name);
            const row=matches[0];
            if(matches.length!==1||row.scope!==data.scope||row.revision!==data.revision||row.updatedAt!==data.updatedAt)
              throw Error("记忆已变化或存在同名项，请返回列表刷新后重试");
            if(data.action==="deleteMemory")await c.port.forgetMemory(row.name);
            else{
              if(![data.title,data.description,data.body].every(v=>typeof v==="string"))throw Error("记忆内容无效");
              await c.port.saveMemory({name:row.name,activation:row.activation,title:data.title,
                description:data.description,body:data.body});
            }
            window.dispatchEvent(new Event("reasonix-memory-change"));
            return await list();
          }finally{if(write)memoryBusy=false;}
        }
        case "routerHistory":
          if (typeof data.tag !== "string" || typeof data.version !== "string") throw Error("无效的端点");
          return c.port.routerHistory?.(data.version,data.tag);
        case "routerList":return c.port.routerList?.(data.refresh===true);
        case "routerSelect":{
          if(!Array.isArray(data.order)||typeof data.version!=="string")throw Error("路由参数无效");
          if(data.scope!==undefined&&data.scope!=="session"&&data.scope!=="model")throw Error("无效的应用范围");
          return c.port.routerSelect?.(data.version,data.order,data.scope);
        }
        case "routerPage":{
          const list=await c.port.routerList?.();
          if(!list || data.version!==list.version) throw Error("请刷新路由列表");
          await c.port.openExternal("https://openrouter.ai/"+list.model+"#providers");
          return {ok:true};
        }
        case "models":
        case "setModel":
        case "setEffort":{
          const write=data.action!=="models";
          if(changingModel)throw Error("正在切换模型或思考强度");
          if(write)changingModel=true;
          try{
            const read=async()=>{
              const [status,entries]=await Promise.all([c.port.status(),c.port.models()]);
              if(!live||key!==epoch||latest.current.runtime!==c.runtime)throw Error("PC 会话已切换");
              const models=entries.map(({ref,provider,model,efforts})=>({ref,provider,model,efforts:efforts??[]}));
              return {modelRef:status.modelRef??models.find((_,i)=>entries[i].active)?.ref??"",
                effort:status.effort||"auto",models,running:status.running};
            };
            const current=await read();
            if(!write)return current;
            if(current.running||latest.current.session.running)throw Error("请等待本轮对话结束后切换");
            if(!current.modelRef||data.previous!==current.modelRef)throw Error("当前模型已变更，请重新选择");
            if(data.action==="setModel"){
              if(!current.models.some(m=>m.ref===data.ref))throw Error("模型不可用，请刷新");
              await c.port.setModel(data.ref);
            }else{
              const model=current.models.find(m=>m.ref===current.modelRef);
              if(!model?.efforts.includes(data.effort))throw Error("当前模型不支持此强度");
              await c.port.setEffort(data.effort);
            }
            c.refreshRuntimeState();
            return await read();
          }finally{if(write)changingModel=false;}
        }
        case "image":return c.port.attachmentPreview(mobilePath(c,data.image));
        case "stageImage":{
          if(!c.imageInputEnabled)throw Error("当前会话未开启图片输入");
          const registry=c.mobileRegistry.current;
          if(!registry)throw Error("请等待会话就绪");
          let file:Attachment;
          if(data.image){
            const path=mobilePath(c,data.image);
            const a=await c.port.referenceImage(path,path.split(/[\\/]/).pop());
            file={...a,image:true,referenced:true,refIndex:registry.source(path),imageIndex:registry.next()};
          }else{
            const bytes=Uint8Array.from(atob(data.photo),x=>x.charCodeAt(0));
            if(bytes[0]!==255||bytes[1]!==216)throw Error("图片格式无效");
            const name=String(data.name||"mobile.jpg").replace(/[\\/<>:"|?*\x00-\x1f]/g,"_").slice(-128);
            const a=await c.port.attach(new Blob([bytes],{type:"image/jpeg"}),name);
            file={...a,image:true,imageIndex:registry.next()};
          }
          return stage(data.client,file);
        }
        case "stageFileChunk":{
          const id=String(data.id||"");
          let entry=uploads.get(id);
          if(!entry){
            entry={name:String(data.name||"mobile-file"),mime:String(data.mime||"application/octet-stream"),parts:[]};
            uploads.set(id,entry);
          }
          if(entry.parts.length>=512)throw Error("文件超过 500MB");
          entry.parts.push(Uint8Array.from(atob(data.data),x=>x.charCodeAt(0)));
          return {ok:true};
        }
        case "stageFileCommit":{
          const id=String(data.id||"");
          const entry=uploads.get(id);
          if(!entry)throw Error("文件已失效，请重新选择");
          uploads.delete(id);
          const name=entry.name.replace(/[\\/<>:"|?*\x00-\x1f]/g,"_").slice(-128);
          const a=await c.port.attach(new Blob(entry.parts,{type:entry.mime}),name);
          return stage(data.client,a);
        }
        case "steerPreview":{
          if(data.handle){
            const {attachment:a}=lookup(data.client,data.handle);
            if(a.image)return c.port.attachmentPreview(a.path);
          }else{
            const item=c.pendingSteers.find(p=>p.id===data.id);
            const img=item&&splitQueuedSteerAttachments(item.preview).attachments.filter(a=>a.attachment.image)[Number(data.index||0)];
            if(img)return c.port.attachmentPreview(img.attachment.path);
          }
          throw Error("图片不可用");
        }
        case "steerEdit":
        case "steerNow":{
          if(editing)throw Error("请等待上一次插话操作完成");
          const ids:string[]=Array.isArray(data.ids)?[...new Set<string>(data.ids)]:[];
          const items=ids.map(id=>c.pendingSteers.find(p=>p.id===id));
          if(!ids.length||items.some(p=>!p))throw Error("插话已送达或被撤回");
          editing=true;
          try{
            if(data.action==="steerEdit"){
              if(ids.length!==1)throw Error("请选择一条插话");
              const restored=splitQueuedSteerAttachments(await c.takeSteer(ids[0]));
              return {text:restored.text,attachments:restored.attachments.map(a=>stage(data.client,a.attachment,a.serialized))};
            }
            if(items.some(p=>p?.state==="blocked"))throw Error("这条插话暂时无法送达");
            if(ids.length===1&&c.port.sendInboxSteerNow)await c.port.sendInboxSteerNow(ids[0]);
            else if(c.port.sendInboxSteersNow)await c.port.sendInboxSteersNow(ids);
            else throw Error("此版本不支持立即插话");
            return {ok:true};
          }finally{editing=false;await c.refreshSteers().catch(()=>{});}
        }
        case "complete":{
          const line=String(data.line??"");
          if(line.length>8192)throw Error("输入内容太长");
          const cursor=Number.isFinite(data.cursor)?data.cursor:line.length;
          return c.port.complete(line,cursor);
        }
        case "submit":{
          if(sending)throw Error("上一条消息正在发送");
          sending=true;
          try{
            let text=String(data.text??"").trim();
            if (/^!/.test(text)) throw Error("请在桌面执行命令"); // "/" 斜杠命令交给 kernel，"!" shell 命令本端不支持
            if(data.handles?.length){
              if(!Array.isArray(data.handles))throw Error("附件列表无效");
              const refs=data.handles.map((id:string)=>lookup(data.client,id).serialized);
              text=[...refs,text].filter(Boolean).join(" ");
            }
            if(data.photo){
              if(!c.imageInputEnabled)throw Error("当前会话未开启图片输入");
              const bytes=Uint8Array.from(atob(data.photo),x=>x.charCodeAt(0));
              const file=await c.port.attach(new Blob([bytes],{type:"image/jpeg"}),"mobile.jpg");
              text=file.ref+" "+text;
            }
            if(!live||epoch!==key||!text||!await latest.current.submit(text))throw Error("未发送，请检查 PC 会话状态");
            for(const id of data.handles??[])staged.delete(id);
          }finally{sending=false;}
          break;
        }
        case "cancel":return c.port.cancel();
        case "continueResponse":return c.port.continueResponse();
        case "approve":
          if(row?.t==="approval"&&!row.verdict)return c.approve(row.id,row.a.id,data.allow?"once":"deny");
          break;
        case "answer":
          if(row?.t==="ask"&&!row.answered)return c.answer(row.id,row.ask.id,data.answers);
          break;
        case "browserNav":{
          if(!mirrorEnabled||!latest.current.port.browserTabs)throw Error("请先启用内置浏览器和镜像");
          await browserCommand(c.port,tabs,data.op,data.tab,data.url);
          await refreshTabs();
          return;
        }
        case "offer":{
          const tab=tabs.find(t=>t.id===data.tab);
          if(!tab)throw Error("标签页已关闭");
          mirror.stop();
          const fresh=new Mirror(mirrors,data.streamId);
          mirrors.set(data.client,fresh);
          const {iceServers}=await bridge.invoke("status");
          if(!live||epoch!==key||mirrors.get(data.client)!==fresh)throw Error("连接已关闭");
          try{return await fresh.offer(tab,data.sdp,iceServers??[],mirrorOptions(data.quality));}catch(err){fresh.stop();throw err;}
        }
        case "stop":if(!data.streamId||data.streamId===mirror.streamId)mirror.stop();return;
        case "input":
          if(!mirror.target||!tabs.some(t=>t.id===data.tab&&t.target===mirror.target))throw Error("请重新连接镜像");
          return bridge.invoke("input",{...data.input,target:mirror.target});
      }
      if(data.action!=="submit")throw Error("操作已过期");
    };
    const offCommand=bridge.listen("command",async ({epoch:key,id,data})=>{
      if(!live || key!==epoch || data.runtime!==ctx.runtime || isWorkspaceAction(data.action))return;
      try{await bridge.invoke("reply",{id,value:await run(data,key)});}
      catch(e){await bridge.invoke("reply",{id,error:e instanceof Error?e.message:String(e)});}
    });
    return ()=>{
      window.removeEventListener("rx-router",routeUpdate);
      live=false;offLeave();stopAll();clearInterval(meter);clearInterval(interval);clearTimeout(timer);offSync();offCommand();

      dirty.current=()=>{};reportRate.current=()=>{};
    };
  },[ctx.runtime]);
  useEffect(()=>reportRate.current(),[ctx.rateTrail,ctx.tps,ctx.ctx?.upstream,ctx.ctx?.routeHint?.name,ctx.ctx?.routeHint?.selected]);
  useEffect(()=>dirty.current(),[ctx.session,ctx.title,ctx.pendingSteers,ctx.imageInputEnabled,ctx.waitHintEnabled,ctx.status?.modelRef,ctx.status?.effort]);
}
