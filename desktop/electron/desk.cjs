"use strict";
const path=require("node:path");
const {spawn}=require("node:child_process");
const {createInterface}=require("node:readline");
const {randomUUID}=require("node:crypto");

function bindDesktop(gateway,ipc){
  const {app,BrowserWindow,screen,powerMonitor,desktopCapturer,clipboard}=require("electron");
  const exe=path.join(app.isPackaged?process.resourcesPath:__dirname,app.isPackaged?"bin":"bin/win-x64","reasonix-desk-input.exe");
  // 折叠成角落小圆点 / 展开成控制条，两种形态共用同一个透明无边框窗口。
  const ICON=46,BAR_W=348,BAR_H=58;
  let live=null;
  function finish(s,reason){
    if(!s||live!==s)return;
    live=null;
    clearTimeout(s.timer);clearInterval(s.keep);clearInterval(s.clipTimer);
    s.pending?.reject(Error(reason));
    s.child?.stdin.end();
    if(!s.win.isDestroyed())s.win.destroy();
    gateway.write(s.peer,{kind:"deskEnded",sid:s.sid,reason});
  }
  function timeout(s,ms){
    clearTimeout(s.timer);
    s.timer=setTimeout(()=>finish(s,"远程桌面连接超时"),ms);
  }
  function setup(peer,name,sid){
    const win=new BrowserWindow({width:BAR_W,height:BAR_H,useContentSize:true,title:"Reasonix · 远程桌面",autoHideMenuBar:true,
      alwaysOnTop:true,minimizable:false,maximizable:false,resizable:false,fullscreenable:false,
      frame:false,transparent:true,hasShadow:false,show:false,
      webPreferences:{partition:"desk-"+randomUUID(),backgroundThrottling:false,contextIsolation:true,
        nodeIntegration:false,sandbox:true,preload:path.join(__dirname,"desk_preload.cjs")}});
    win.setMenu(null);
    win.setMenuBarVisibility(false);
    const wc=win.webContents;
    wc.setWindowOpenHandler(()=>({action:"deny"}));
    wc.on("will-navigate",e=>e.preventDefault());
    const s=live={peer,sid,win,wc,name,approved:false,serial:0,collapsed:true,iconPos:null,startedAt:0};
    timeout(s,60000);
    win.on("closed",()=>finish(s,"电脑已关闭远程桌面"));
    wc.on("render-process-gone",()=>finish(s,"桌面共享已中断"));
    win.loadFile(path.join(__dirname,"desk.html")).catch(()=>finish(s,"共享窗口加载失败"));
  }
  function startInput(s,d){
    const bounds=screen.dipToScreenRect(null,d.bounds);
    const child=s.child=spawn(exe,[],{stdio:["pipe","pipe","ignore"],windowsHide:true});
    const fail=()=>finish(s,"Windows 输入服务已停止，请检查窗口权限");
    child.once("error",fail);child.once("exit",fail);child.stdin.on("error",fail);
    child.stdin.write(JSON.stringify({op:"area",icon:s.win.getNativeWindowHandle().readUInt32LE(0),...bounds,left:bounds.x,top:bounds.y})+"\n");
    createInterface({input:child.stdout}).on("line",line=>{
      if(s===live&&!s.wc.isDestroyed())s.wc.send("desk:cursor",line);
    });
    s.keep=setInterval(()=>{if(child.stdin.writable)child.stdin.write('{"op":"ping"}\n')},1500);
    return bounds;
  }
  function collapse(s,corner){
    s.collapsed=true;
    if(s.win.isDestroyed())return;
    s.win.setContentSize(ICON,ICON);
    if(corner){
      const b=screen.getPrimaryDisplay().workArea;
      s.iconPos=[b.x+b.width-ICON-16,b.y+b.height-ICON-16];
    }
    if(s.iconPos)s.win.setPosition(s.iconPos[0],s.iconPos[1]);
    s.wc.send("desk:mode",{mode:"collapsed"});
  }
  function expand(s){
    if(!s.collapsed||s.win.isDestroyed())return;
    s.iconPos=s.win.getPosition();
    s.collapsed=false;
    const b=screen.getDisplayNearestPoint(screen.getCursorScreenPoint()).workArea;
    s.win.setContentSize(BAR_W,BAR_H);
    s.win.setPosition(b.x+Math.max(0,Math.floor((b.width-BAR_W)/2)),b.y+8);
    s.wc.send("desk:mode",{mode:"expanded"});
  }
  async function approve(s,index,codecs){
    if(s.approved||s.busy||!Number.isInteger(index))return;
    const d=s.displays?.[index];
    if(!d)return;
    s.busy=true;
    const sources=await desktopCapturer.getSources({types:["screen"],thumbnailSize:{width:0,height:0}});
    if(live!==s)return;
    const source=sources.find(src=>src.display_id===String(d.id))||(sources.length===1&&s.displays.length===1?sources[0]:null);
    if(!source)throw Error("无法匹配所选显示器");
    s.approved=true;
    s.source=source.id;
    s.bounds=startInput(s,d);
    s.startedAt=Date.now();
    // 电脑侧剪贴板变了就推给手机（轮询，Electron 没有剪贴板事件）
    s.clipTimer=setInterval(()=>{
      if(!s.approved||s.win.isDestroyed())return;
      const text=clipboard.readText();
      if(text&&text!==s.clipText){s.clipText=text;s.wc.send("desk:clipboard",text)}
    },700);
    s.win.setAlwaysOnTop(true,"floating");
    collapse(s,true);
    s.win.showInactive();
    timeout(s,15000);
    gateway.write(s.peer,{kind:"deskApproved",sid:s.sid,codecs,audioSupported:true});
  }
  const listener=(e,cmd,v)=>{
    const s=live;
    if(!s||e.sender!==s.wc||e.senderFrame!==s.wc.mainFrame)return;
    if(cmd==="stop")return finish(s,"电脑已结束共享");
    if(cmd==="clipboard"){if(typeof v==="string"&&v)clipboard.writeText(v);return;}
    if(cmd==="collapse")return collapse(s,false);
    if(cmd==="expand")return expand(s);
    if(cmd==="drag"){
      if(!s.collapsed||!s.child?.stdin.writable||![v?.x,v?.y].every(n=>Number.isFinite(n)&&n>=0&&n<=1))return;
      s.child.stdin.write("@"+JSON.stringify({x:v.x,y:v.y})+"\n");
      return;
    }
    if(cmd==="ready"&&!s.displays){
      const first=screen.getPrimaryDisplay();
      s.displays=[first,...screen.getAllDisplays().filter(d=>d.id!==first.id)];
      s.codecs=Array.isArray(v?.codecs)?v.codecs:[];
      // 请求远程桌面默认直接同意（主显示器），不再弹确认框。
      void approve(s,0,s.codecs).catch(err=>finish(s,err.message));
      return;
    }
    if(cmd==="approve")return void approve(s,v.index,v.codecs).catch(err=>finish(s,err.message));
    if(!s.approved||v?.serial!==s.serial)return;
    if(cmd==="answer"&&s.pending){
      if(v.error)s.pending.reject(Error(v.error));
      else s.pending.resolve({sdp:v.sdp,audio:v.audio===true});
      s.pending=null;
      return;
    }
    if(cmd==="end")return finish(s,"远程桌面已断开");
    if(cmd==="event"&&s.child?.stdin.writable){
      if(s.child.stdin.writableLength>65536)return finish(s,"输入队列已满");
      const input=v.input;
      if(!input||typeof input.op!=="string")return;
      // 手机切后台时 WebView 会节流定时器，ping 间隔可能到一分钟；别急着判超时。
      if(input.op==="ping")timeout(s,120000);
      s.child.stdin.write(JSON.stringify(input)+"\n");
    }
  };
  ipc.on("desk:control",listener);
  const revoke=()=>finish(live,"电脑锁定或显示器发生变化，已停止共享");
  const hooks=[[powerMonitor,"lock-screen"],[powerMonitor,"suspend"],[screen,"display-removed"],[screen,"display-added"],[screen,"display-metrics-changed"]];
  for(const [target,event] of hooks)target.on(event,revoke);
  return {
    dispose(){revoke();ipc.off("desk:control",listener);for(const [target,event] of hooks)target.off(event,revoke)},
    drop(peer){if(!peer||peer===live?.peer)finish(live,"手机已断开")},
    async command(peer,name,data){
      if(process.platform!=="win32")throw Error("请使用 Windows 版工作台");
      const {action,sid}=data;
      if(typeof sid!=="string"||!/^[a-zA-Z0-9-]{8,80}$/.test(sid))throw Error("桌面会话无效");
      const s=live;
      if(action==="deskStart"){
        // 旧会话（手机重启/重装后遗留）直接结束，别卡住新连接
        if(s)finish(s,"已被新的连接替换");
        setup(peer,String(name||"已配对设备").slice(0,60),sid);
        return {ok:true};
      }
      if(!s||peer!==s.peer||s.sid!==sid)throw Error("共享已结束");
      if(action==="deskStop"){finish(s,"手机已结束共享");return {ok:true}}
      if(action==="deskRetune"&&s.approved&&!s.pending){
        ++s.serial;
        s.child.stdin.write('{"op":"release"}\n');
        timeout(s,15000);
        return {ok:true};
      }
      if(action!=="deskOffer"||!s.approved||s.pending||typeof data.sdp!=="string"||data.sdp.length>65536)throw Error("无效的共享请求");
      s.child.stdin.write('{"op":"release"}\n');
      timeout(s,15000);
      return new Promise((resolve,reject)=>{
        s.pending={resolve,reject};
        const {width,height}=s.bounds;
        s.wc.send("desk:offer",{serial:++s.serial,source:s.source,width,height,sdp:data.sdp,
          quality:data.quality,iceServers:gateway.relay?.ice??[],startedAt:s.startedAt});
      });
    }
  };
}
module.exports={bindDesktop};
