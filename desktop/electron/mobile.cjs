"use strict";
const {Relay, check,endpoint:relayEndpoint}=require("./relay.cjs");
const https = require("node:https");
const os = require("node:os");
const crypto=require("node:crypto");
const zlib=require("node:zlib");
const { randomBytes, X509Certificate } = require("node:crypto");
const QR = require("qrcode");
const selfsigned = require("selfsigned");

const fs = require("node:fs/promises");
const path = require("node:path");

// Directory selection exposes names and types only. Never serve file contents.
async function localDirectory(raw) {
  if (typeof raw !== "string" || !path.isAbsolute(raw) || raw.includes("\0") ||
    (process.platform==="win32" && !/^[A-Za-z]:[\\/]/.test(raw))) throw Error("请输入电脑上的本地绝对路径");
  const dir = await fs.realpath(raw);
  if (process.platform==="win32" && !/^[A-Za-z]:[\\/]/.test(dir)) throw Error("请选择本地磁盘");
  if (!(await fs.stat(dir)).isDirectory()) throw Error("请选择文件夹");
  return dir;
}

async function workspaceDirectory(data,connected) {
  if(data.action==="listDirectory" && !data.path){
    let roots=["/"];
    if(process.platform==="win32"){
      const candidates=Array.from({length:26},(_,i)=>String.fromCharCode(65+i)+":\\");
      roots=(await Promise.all(candidates.map(async p=>{
        try{return (await fs.stat(p)).isDirectory()?p:null;}catch{return null;}
      }))).filter(Boolean);
    }
    const home=os.homedir();
    return {path:"",entries:[{name:"个人文件夹",path:home,dir:true},...roots.map(p=>({name:p,path:p,dir:true}))]};
  }
  const dir=await localDirectory(data.path);
  if(data.action==="createDirectory"){
    const name=String(data.name??"").trim();
    if(!name||name.length>255||/[<>:"/\\|?*\x00-\x1f]/.test(name)||/[. ]$/.test(name)||
       /^(con|prn|aux|nul|com\d|lpt\d)(\.|$)/i.test(name))throw Error("请输入有效的文件夹名称");
    if(!connected())throw Error("连接已变化");
    const child=path.join(dir,name);
    await fs.mkdir(child,{recursive:false});
    return {path:child};
  }
  const query=String(data.filter??"").trim().toLowerCase();
  const all=(await fs.readdir(dir,{withFileTypes:true})).filter(d=>
    (d.isFile()||d.isDirectory()) && (data.hidden||!d.name.startsWith(".")) && d.name.toLowerCase().includes(query));
  const collate=new Intl.Collator("zh-CN",{numeric:true});
  all.sort((a,b)=>Number(b.isDirectory())-Number(a.isDirectory())||collate.compare(a.name,b.name));
  const start=Number.isSafeInteger(data.offset)&&data.offset>0?data.offset:0;
  const entries=all.slice(start,start+150).map(d=>({name:d.name,dir:d.isDirectory(),path:path.join(dir,d.name)}));
  const parent=path.dirname(dir);
  return {path:dir,parent:parent===dir?"":parent,entries,total:all.length};
}

const folderErrors={ENOENT:"目录不存在",EACCES:"没有权限访问这个目录",EPERM:"没有权限操作这个目录",
  EEXIST:"同名文件或文件夹已存在",ENOTDIR:"请选择文件夹",EROFS:"该目录只读"};

const secret = () => randomBytes(24).toString("hex");
const ANY_IPV4 = "0.0.0.0";
function addresses(interfaces = os.networkInterfaces()) {
  const rows = [];
  for (const [name, entries] of Object.entries(interfaces)) {
    const virtual = /docker|veth|vmnet|vmware|vbox|virtual|vethernet|wsl|tun\d*|tap\d*|vpn|tailscale|wireguard|^br-/i.test(name);
    for (const entry of entries ?? []) {
      if (entry.family !== "IPv4" || entry.internal || entry.address === ANY_IPV4) continue;
      const ip = entry.address;
      const lan = /^(192\.168\.|10\.|172\.(1[6-9]|2\d|3[01])\.)/.test(ip);
      const special = /^(169\.254\.|198\.1[89]\.)/.test(ip);
      rows.push({ip, rank: (virtual ? 2 : 0) + (special ? 4 : lan ? 0 : 1)});
    }
  }
  return [...new Set(rows.sort((a,b)=>a.rank-b.rank).map(row=>row.ip))];
}

// A wildcard is valid for listen(), never as the phone's TLS endpoint.
function pairingAddress(host, preferred, local) {
  const ip = host === ANY_IPV4 ? (preferred || local[0]) : host;
  if (!ip || ip === ANY_IPV4 || !local.includes(ip))
    throw Error("请选择本机可用的配对地址");
  return ip;
}
const respond = (res, status, value) => {
  if (res.destroyed || res.headersSent) return;
  res.writeHead(status, {"Content-Type":"application/json","Cache-Control":"no-store"});
  res.end(JSON.stringify(value));
};

function seal(key,aad,data){
  const iv=randomBytes(12),cipher=crypto.createCipheriv("aes-256-gcm",key,iv);
  cipher.setAAD(Buffer.from(aad));
  return Buffer.concat([iv,cipher.update(JSON.stringify(data)),cipher.final(),cipher.getAuthTag()]).toString("base64url");
}
function unseal(key,aad,text){
  const data=Buffer.from(text,"base64url");
  const cipher=crypto.createDecipheriv("aes-256-gcm",key,data.subarray(0,12));
  cipher.setAAD(Buffer.from(aad));cipher.setAuthTag(data.subarray(-16));
  return JSON.parse(Buffer.concat([cipher.update(data.subarray(12,-16)),cipher.final()]).toString());
}
const digest=value=>crypto.createHash("sha256").update(JSON.stringify(value)).digest();
const equal=(a,b)=>crypto.timingSafeEqual(digest(a),digest(b));
function validate(cfg){
  if(!cfg.remote&&!cfg.account&&!cfg.password)return;
  if(typeof cfg.account!=="string"||!/^[a-zA-Z0-9_.@-]{3,64}$/.test(cfg.account)||typeof cfg.password!=="string"||cfg.password.length<10||cfg.password.length>128)
    throw Error("账号需 3–64 位英文、数字或 _.@-，密码需 10–128 位");
}
// Persist only the identity, never a device session or login password, after explicit Stop.
// A password-protected record works even when desktop keyring services are unavailable.
async function identity(dir,cfg){
  validate(cfg);
  if(!cfg.account)return;
  const id=digest([cfg.remote?relayEndpoint(cfg.address).pin:"local",cfg.account]).toString("hex");
  const file=path.join(dir,"mobile-"+id+".sealed");
  let data;
  try{data=JSON.parse(await fs.readFile(file,"utf8"));}catch(e){if(e.code!=="ENOENT")throw e;}
  const salt=data?.salt??secret();
  const key=await require("node:util").promisify(crypto.scrypt)(cfg.password,salt,32);
  let saved={};
  if(data)try{saved=unseal(key,id,data.box);}catch{throw Error("访问密码不匹配，请检查密码或使用新账号");}
  return {saved,write:value=>{
    const disk=require("node:fs");
    disk.writeFileSync(file+".tmp",JSON.stringify({salt,box:seal(key,id,value)}),{mode:0o600});
    disk.renameSync(file+".tmp",file);
  }};
}
// One quick pairing or multiple account logins share the desktop renderer. Never expose the sidecar,
// its bearer token, arbitrary file reads, or the DevTools endpoint to the LAN.
class Companion {
  constructor(send, capture) {
    this.send = send;
    this.capture = capture;
    this.pending = new Map();
    this.peers=new Map();this.watchers=new Map();this.rooms=new Map();
    this.devices=new Map();
    this.last=new Map();
    this.failures=[];
    this.disposed = false;
  }
  status() {
    const relay=this.relay;
    return {startupError:this.startupError,restoring:!!this.restoring,endpoint:relay?.ep.host+":"+relay?.ep.port,remote:!!relay,online:!!relay?.online,account:this.profile?.account,loginAddress:this.profile?.base??"",
      count:new Set([...this.peers.keys(),...this.watchers.keys()]).size,iceServers:relay?.ice??[],addresses: addresses(), host:this.host ?? ANY_IPV4, pairHost:this.pairHost, port:this.port, enabled:!!this.server,
      qr:this.ticket&&(!relay||relay.online) ? this.qr : "", code:this.ticket&&(!relay||relay.online) ? this.code : "", expires:this.expires,
      paired:!!this.device||!!this.devices.size, device:this.profile?[...this.peers.keys()].map(t=>this.devices.get(t)?.name).join("、"):this.name, connected:!!this.stream||!!this.watchers.size, ...this.options};
  }
  notify() { this.send("status",this.status()); }
  identityData(profile=this.profile){
    return {keys:this.keys,route:this.relay?.route,accessToken:profile.accessToken};
  }
  async issue(profile,rotate=false){
    const {base,account,password,accessToken}=profile;
    const derive=label=>crypto.createHmac("sha256",Buffer.from(accessToken,"hex")).update(label+base).digest();
    const ticket=derive("invite:").toString("hex"), key=derive("unlock:");
    const box=seal(key,base,{account,password,accessToken});
    const code="rx3://"+Buffer.from(JSON.stringify({base,grant:ticket,box})).toString("base64url");
    const server=this.server,previous=this.profile;
    const qr=await QR.toDataURL(code,{scale:6,margin:4});
    if(!server||server!==this.server||previous!==this.profile)throw Error("连接已变化");
    if(rotate){
      this.storeIdentity?.(this.identityData(profile));
      this.devices.clear();
      for(const s of this.watchers.values())s.end();
      this.watchers.clear();
      this.desktop?.drop();
      this.detach();
    }
    Object.assign(this,{profile:{...profile,key},qr,ticket,code,expires:null});
    if(rotate)this.save?.();
    this.notify();return this.status();
  }
  async renew(){
    if(!this.profile||this.starting)throw Error("请先开启账号访问");
    return this.issue({...this.profile,accessToken:randomBytes(32).toString("hex")},true);
  }
  async start({host=ANY_IPV4,pairHost,port,remote,address,account,password},saved={}) {
    if (this.server || this.starting) throw Error("请先关闭已有连接");
    validate({remote,account,password});
    if(remote){host="127.0.0.1";port=0;}
    const endpoint = remote?host:pairingAddress(host, pairHost, addresses());
    if (!Number.isInteger(port) || !remote&&port<1024 || port>65535)
      throw Error("请选择网卡和有效端口");
    const certHost=remote?relayEndpoint(address).host:endpoint;
    this.starting = true;
    try {
      const keys = saved.keys??await selfsigned.generate([{name:"commonName",value:"Reasonix Companion"}],
        {keySize:2048,algorithm:"sha256",extensions:[{name:"subjectAltName",altNames:require("node:net").isIP(certHost)?[{type:7,ip:certHost}]:[{type:2,value:certHost}]}]});
      if (this.disposed) throw Error("窗口已关闭");
      this.keys={cert:keys.cert,private:keys.private};
      const fingerprint = new X509Certificate(keys.cert).fingerprint256.replaceAll(":","").toLowerCase();
      const ticket = secret();
      const code = "rx1://"+endpoint+":"+port+"/"+fingerprint+"/"+ticket;
      const qr = account?"":await QR.toDataURL(code,{width:320,margin:3});
      const server = https.createServer({key:keys.private,cert:keys.cert,minVersion:"TLSv1.2"},(req,res)=>{
        this.request(req,res).catch(()=>respond(res,400,{error:"请求格式有误"}));
      });
      server.requestTimeout = 30000;
      server.maxConnections = remote?80:24;
      // SSE 是长连接，而 Node 默认 5s 的空闲 keep-alive 超时会把它掐断，
      // 心跳又是 6s 一次 —— 空闲超时必须抬到心跳之上，否则手机每 5 秒断一次。
      server.keepAliveTimeout = 120000;
      server.headersTimeout = 125000;
      await new Promise((resolve,reject)=>{
        server.once("error",reject);
        server.listen(port,host,resolve);
      });
      if (this.disposed) {server.close(); throw Error("窗口已关闭");}
      Object.assign(this,{host,pairHost:endpoint,port,server,code,qr,ticket:remote?null:ticket,expires:Date.now()+300000,
        options:{chat:true,approve:true,mirror:true,control:true}});
      if(account){
        this.ticket=null;this.qr=this.code="";
        try{
          let base=code.slice(0,code.lastIndexOf("/"));
          if(remote){
            const relay=this.relay=new Relay(address,server.address().port,fingerprint,()=>this.notify());
            if(saved.route)relay.route=saved.route;
            base=relay.base="rx2://"+relay.ep.host+":"+relay.ep.port+"/"+relay.route+"/"+fingerprint;
            await relay.open(account,password);
          }
          this.devices=new Map(saved.accessToken?saved.devices??[]:[]);
          return await this.issue({base,account,password,accessToken:saved.accessToken??randomBytes(32).toString("hex")});
        }catch(e){if(this.server===server)this.stop();throw e;}
      }
      if(saved.device){this.device=saved.device;this.name=saved.name;this.ticket=null;}
      this.expiry = setTimeout(()=>{this.ticket=null; this.notify();},300000);
      this.notify();
      return this.status();
    } finally { this.starting=false; }
  }
  detach() {
    clearTimeout(this.idle);
    clearInterval(this.beat);
    const previous=[...this.peers.values()];
    this.stream=null;this.peers.clear();this.last.clear();this.snapshot=null;
    for(const stream of previous)stream.end();
    this.epoch=null;
    this.allowed=new Set();
    for(const [id] of this.pending) this.reply({id,error:"连接已断开"});
    this.targets=[];this.bind();
    this.send("sync",null);
    this.notify();
  }
  stop() {
    this.desktop?.drop();
    clearTimeout(this.expiry);
    this.profile=null;this.storeIdentity=null;this.relay?.stop();this.relay=null;
    for(const s of this.watchers.values())s.end();this.watchers.clear();
    this.devices.clear();this.failures=[];
    this.server?.close();
    this.server?.closeAllConnections();
    this.server=null;
    this.device=this.name=this.ticket=this.qr=this.code=null;
    this.detach();
    return this.status();
  }
  // Desktop focus seeds a new connection once. Each phone then owns its selection.
  // Transient event: snapshots on reconnect must never trigger another alert.
  routeChange({runtime,from,to}){
    const tab=this.rosterData?.tabs.find(t=>t.id===runtime);
    if(!tab||!from||!to||from===to)return;
    const event={kind:"routeChange",runtime,title:tab.title,from,to};
    this.emit(event);
    for(const res of this.watchers.values())this.write(res,event);
  }
  roster({active,tabs}){
    const prev=this.rosterData?.tabs??[];
    this.rosterData={kind:"roster",active,tabs};
    for(const res of this.watchers.values())this.write(res,this.rosterData);
    for(const [token,res] of this.peers){
      this.write(res,this.rosterData);
      if(!res.runtime||(!tabs.some(t=>t.id===res.runtime)&&prev.some(t=>t.id===res.runtime))){
        this.select(token,this.initial(res.wanted));
      }
    }
  }
  initial(wanted){
    const {tabs=[],active=""}=this.rosterData||{};
    return [wanted,active].find(id=>tabs.some(t=>t.id===id))||tabs[0]?.id||"";
  }
  bind(){
    const used=new Set([...this.peers.values()].map(r=>r.runtime).filter(Boolean));
    for(const id of this.rooms.keys())if(!used.has(id))this.rooms.delete(id);
    for(const id of used)if(!this.rooms.has(id))this.rooms.set(id,{key:secret(),last:new Map()});
    this.allowed=new Set([...this.rooms.values()].flatMap(r=>r.targets??[]));
    this.send("bindings",Object.fromEntries([...this.rooms].map(([k,v])=>[k,v.key])));
  }
  select(token,id){
    const res=this.peers.get(token);
    if(!res||res.runtime===id)return;
    if(res.runtime)this.send("leave",this.devices.get(token)?.id??"local");
    res.runtime=id;
    res.wanted="";
    this.write(res,{kind:"selected",runtime:id});
    this.bind();
    if(!id){this.write(res,{kind:"inactive"});return;}
    const room=this.rooms.get(id);
    if(room.snapshot)this.write(res,room.snapshot);
    for(const patch of room.last.values())this.write(res,patch);
  }
  watch(token,res){
    const old=this.watchers.get(token);
    this.watchers.set(token,res);old?.end();
    this.sse(res);
    const timer=setInterval(()=>this.write(res,{kind:"ping"}),10000);
    res.on("close",()=>{
      clearInterval(timer);
      if(this.watchers.get(token)===res){this.watchers.delete(token);this.notify();}
    });
    this.write(res,this.rosterData??{kind:"ping"});
    this.notify();
  }
  leave(token,res){
    if(this.peers.get(token)!==res)return;
    this.peers.delete(token);
    if(!this.peers.size){
      // 手机切后台会短暂断开同步连接，远程桌面别跟着断；留一段时间等它回来。
      this.stream=null;
      clearTimeout(this.idle);
      this.idle=setTimeout(()=>{if(!this.peers.size)this.detach();},180000);
      this.notify();
      return;
    }
    this.stream=this.peers.values().next().value;
    this.send("leave",this.devices.get(token)?.id??"local");
    this.bind();
    this.notify();
  }
  // SSE 长连接用流式 gzip：每帧写完立刻 flush，帧的到达时机不变，
  // 但长会话几 MB 的 state 能压到几百 KB。
  sse(res){
    res.writeHead(200,{"Content-Type":"text/event-stream","Cache-Control":"no-store","Content-Encoding":"gzip"});
    const gz=zlib.createGzip({flush:zlib.constants.Z_SYNC_FLUSH});
    gz.pipe(res);
    res.gz=gz;
  }
  write(res,data){
    const out=res.gz||res;
    if(out.destroyed||out.writableEnded)return;
    if(out.writableLength>64_000_000){out.destroy();return;}
    if(data.kind==="state")data={...data,serverNow:Date.now()};
    // Keep absolute row indices. Queue all frames in one turn so live
    // appends cannot overtake their base row. Z_SYNC_FLUSH runs per write.
    const send=frame=>out.write("data: "+frame+"\n\n");
    const rows=data.changes;
    if(!res.tailFirst||data.kind!=="state"||!data.reset||!Array.isArray(rows)||rows.length<=24){
      send(JSON.stringify(data));
      return;
    }
    let end=rows.length;
    const take=limit=>{
      const batch=[];
      let size=0;
      while(end && batch.length<limit){
        const entry=JSON.stringify(rows[end-1]);
        if(batch.length && size+entry.length>96000)break;
        batch.push(entry);
        size+=entry.length;
        end--;
      }
      return batch.reverse().join(",");
    };
    const frame=(meta,body)=>send(JSON.stringify(meta).slice(0,-1)+',"changes":['+body+']}');
    const tail=take(20);
    frame({...data,changes:undefined,historyStart:end},tail);
    while(end){
      if(out.writableLength>64_000_000){out.destroy();return;}
      const body=take(128);
      frame({kind:"history",runtime:data.runtime,historyStart:end},body);
    }
  }
  emit(data,only){
    for(const res of this.peers.values())if(!only||res===only)this.write(res,data);
  }
  publish({epoch,targets,patch,runtime}){
    if(!this.stream)return;
    const room=runtime?this.rooms.get(runtime):this;
    if(!room||!epoch||epoch!==(runtime?room.key:this.epoch))return;
    if(targets){
      room.targets=this.options.mirror?targets:[];
      this.allowed=new Set([...(this.targets??[]),...[...this.rooms.values()].flatMap(r=>r.targets??[])]);
    }
    if(!patch)return;
    // Track only confirmed tool results in the selected runtime. Never use
    // a client-supplied filesystem path or look for file IDs in chat text.
    if(patch.kind==="state"){
      if(patch.reset||!room.files)room.files=new Map();
      for(const i of room.files.keys())if(i>=patch.count)room.files.delete(i);
      for(const {i,row} of patch.changes??[]){
        room.files.delete(i);
        if(row?.t!=="tool"&&row?.t!=="reads")continue;
        const ids=new Set();
        for(const tool of row.tools??[row.tool,...(row.children??[])]){
          if(!tool||tool.err||(tool.resolvedName||tool.name)!=="show_file")continue;
          try{
            const result=JSON.parse(tool.output);
            if(result.kind==="show_file")for(const file of result.files)ids.add(file.id);
          }catch{/* Partial output cannot authorize downloads. */}
        }
        if(ids.size)room.files.set(i,ids);
      }
    }
    if(patch.kind==="state"&&this.profile){
      const rows=patch.reset?[]:room.snapshot?.changes??[];
      for(const change of patch.changes){
        const {i,append}=change,old=rows[i]?.row;
        rows[i]=append?{i,row:{...append,text:(old?.text??"")+append.text,
          reasoning:(old?.reasoning??"")+(append.reasoning??"")}}:change;
      }
      rows.length=patch.count;
      room.snapshot={...patch,reset:true,changes:rows};
    }else if(["sessions","metrics","tabs"].includes(patch.kind))room.last.set(patch.kind,patch);
    for(const res of this.peers.values())if(!runtime||res.runtime===runtime)this.write(res,patch);
  }
  source(target) {
    if(!this.stream || !this.allowed.has(target)) throw Error("标签页未共享");
    return this.capture(target);
  }
  reply({id,value,error}) {
    const job=this.pending.get(id);
    if(!job) return;
    clearTimeout(job.timer);
    this.pending.delete(id);
    if(!error&&value?.select&&job.peer===this.peers.get(job.token)){
      this.select(job.token,value.select);
    }
    respond(job.res,error?409:200,error?{error}:value||{ok:true});
  }
  async request(req,res) {
    if(req.headers.origin || req.headers["sec-fetch-site"]) return respond(res,403,{});
    const auth=req.headers.authorization;
    const token=auth?.startsWith("Bearer ")?auth.slice(7):"";
    const relay=this.relay;
    if(req.method==="POST" && (req.url==="/pair"||req.url==="/unlock")){
      const name=(req.headers["x-device"]||"Android").slice(0,60);
      const profile=this.profile;
      if(relay&&!relay.online)return respond(res,409,{error:"远程访问未就绪"});
      if(profile){
        this.failures=this.failures.filter(t=>Date.now()-t<60000);
        if(this.failures.length>=12)return respond(res,429,{error:"尝试过于频繁，请稍后再试"});
        const deny=()=>{this.failures.push(Date.now());return respond(res,403,{error:"邀请无效或账号、密码、令牌不匹配"});};
        if(req.url==="/unlock"){
          if(!equal(token,this.ticket))return deny();
          return respond(res,200,{key:profile.key.toString("base64url")});
        }
        const raw=[];
        let size=0;
        for await(const chunk of req){
          size+=chunk.length;
          if(size>2048)return respond(res,413,{});
          raw.push(chunk);
        }
        const {account,password,accessToken}=JSON.parse(Buffer.concat(raw).toString());
        if(this.profile!==profile||!equal([account,password,accessToken],[profile.account,profile.password,profile.accessToken]))return deny();
        if(this.devices.size>=64)return respond(res,429,{error:"请在 PC 重启远程访问以清理设备"});
        const next=secret();
        this.devices.set(next,{name,id:secret()});this.save?.();this.notify();
        return respond(res,200,{token:next});
      }
      if(req.url!=="/pair" || !this.ticket || Date.now()>this.expires || auth!=="Bearer "+this.ticket)
        return respond(res,403,{error:"配对码已过期或已使用"});
      this.ticket=null;this.name=name;this.device=secret();this.save?.();this.notify();
      return respond(res,200,{token:this.device});
    }
    if(this.profile?!this.devices.has(token):!this.device||auth!=="Bearer "+this.device)
      return respond(res,401,{error:"请重新配对"});
    if(req.method==="POST"&&req.url==="/ping")return respond(res,200,{name:os.hostname()});
    if(req.method==="GET"&&req.url.startsWith("/download/")){
      const id=req.url.slice(10),runtime=this.peers.get(token)?.runtime;
      const files=this.rooms.get(runtime)?.files;
      if(!runtime||!files||!/^[0-9a-f]{64}$/.test(id)||![...files.values()].some(ids=>ids.has(id)))
        return respond(res,404,{error:"该文件不在当前会话中"});
      return this.download(runtime,id,res);
    }
    if(req.method==="GET"&&req.url==="/watch")return this.watch(token,res);
    if(req.method==="GET" && req.url==="/events"){
      if(!this.profile)this.detach();
      const first=!this.peers.size,old=this.peers.get(token);
      this.peers.set(token,res);
      this.stream=res;
      old?.end();
      res.socket.setKeepAlive(true,10000);
      res.socket?.setNoDelay?.(true);
      res.tailFirst=req.headers["x-reasonix-history"]==="tail-v1";
      this.sse(res);
      this.emit({kind:"ready",permissions:this.options,iceServers:relay?.ice??[]},res);
      res.on("close",()=>this.leave(token,res));
      if(first){
        clearInterval(this.beat);
        this.epoch=secret();
        this.beat=setInterval(()=>this.emit({kind:"ping"}),3000);
        this.send("sync",this.epoch);
      }else{
        if(this.snapshot)this.emit(this.snapshot,res);
        for(const msg of this.last.values())this.emit(msg,res);
      }
      if(this.rosterData)this.write(res,this.rosterData);
      res.wanted=req.headers["x-session"];
      if(this.rosterData)this.select(token,this.initial(res.wanted));
      this.notify();
      return;
    }
    if(req.method!=="POST" || req.url!=="/command" || !this.peers.has(token))
      return respond(res,409,{error:"请等待同步连接"});
    const epoch=this.epoch,peer=this.peers.get(token),selected=peer.runtime;
    let size=0;
    const chunks=[];
    for await(const chunk of req) {
      size+=chunk.length;
      if(size>12582912) return respond(res,413,{error:"图片太大"});
      chunks.push(chunk);
    }
    if(this.epoch!==epoch || this.pending.size>=16) return respond(res,409,{error:"请稍后再试"});
    const data=JSON.parse(Buffer.concat(chunks).toString());
    if(this.peers.get(token)!==peer||selected!==peer.runtime)return respond(res,409,{error:"连接已断开"});
    data.client=this.devices.get(token)?.id??"local";
    if(["deskStart","deskStop","deskOffer","deskRetune"].includes(data.action)){
      if(!this.desktop||!this.options.mirror||!this.options.control)return respond(res,403,{error:"桌面控制不可用"});
      try{
        const name=this.devices.get(token)?.name??this.name;
        return respond(res,200,await this.desktop.command(peer,name,data));
      }catch(error){return respond(res,409,{error:error.message});}
    }
    const permission = new Map([["memories","read"],["saveMemory","chat"],["deleteMemory","chat"],["stageImage","chat"],["stageFile","chat"],["stageFileChunk","chat"],["stageFileCommit","chat"],["steerNow","chat"],["steerEdit","chat"],["steerPreview","read"],["submit","chat"],["cancel","chat"],["continueResponse","chat"],["answer","chat"],
      ["approve","approve"],["offer","mirror"],["browserNav","control"],["input","control"],["stop","mirror"],["image","read"],
      ["readTab","read"],["selectTab","chat"],["closeTab","chat"],["routerList","read"],["routerHistory","read"],["routerSelect","chat"],["routerPage","chat"],["models","read"],["setModel","chat"],["setEffort","chat"],["sessions","read"],["addWorkspace","chat"],["listDirectory","chat"],["createDirectory","chat"],["openSession","chat"],["deleteSession","chat"],["renameSession","chat"],["newSession","chat"],["searchSessions","read"]]).get(data.action);
    if(!permission || (permission!=="read" && !this.options[permission])) return respond(res,403,{error:"PC 未授权此操作"});
    if(data.action==="readTab"){
      const tab=this.rosterData?.tabs.find(t=>t.id===peer.runtime);
      if(tab?.unread&&tab.id===data.runtime&&tab.completed===data.completed)
        this.send("read",{runtime:tab.id,completed:tab.completed});
      return respond(res,200,{ok:true});
    }
    if(data.action==="selectTab"){
      if(!this.rosterData?.tabs.some(t=>t.id===data.runtimeId))return respond(res,409,{error:"该会话已关闭"});
      this.select(token,data.runtimeId);return respond(res,200,{ok:true});
    }
    const globalAction=["sessions","searchSessions","deleteSession","renameSession","openSession","newSession","addWorkspace","listDirectory","createDirectory","closeTab"].includes(data.action);
    const binding=this.rooms.get(peer.runtime);
    if(!globalAction&&(!binding||peer.runtime!==data.runtime))return respond(res,409,{error:"会话已变化，请重新确认"});
    if(["listDirectory","createDirectory","addWorkspace"].includes(data.action)){
      const connected=()=>this.epoch===epoch && !!this.stream;
      try{
        if(data.action!=="addWorkspace"){
          const value=await workspaceDirectory(data,connected);
          if(!connected())return respond(res,409,{error:"连接已变化"});
          return respond(res,200,value);
        }
        data.path=await localDirectory(data.path);
        if(!connected())return respond(res,409,{error:"连接已变化"});
      }catch(e){return respond(res,400,{error:folderErrors[e.code]||e.message||"目录操作失败"});}
    }
    const id=secret();
    const timer=setTimeout(()=>this.reply({id,error:"桌面未响应，请确认执行状态"}),22000);
    this.pending.set(id,{res,timer,token,peer});
    this.send("command",{epoch:globalAction?epoch:binding.key,id,data});
  }
}

function registerMobile(ipc, window, manager) {
  const wc=window.webContents;
  const gateway=new Companion((name,data)=>{
    if(name==="sync" && !data && manager.mirrorTarget) manager.setMirror("");
    if(!wc.isDestroyed() && !wc.isCrashed()) wc.send("mobile:"+name,data);
  }, target=>{
    const view=manager.require(target).view;
    manager.setMirror(target);
    let {width,height}=view.getBounds();
    if(!width || !height){
      width=1280; height=900;
      view.setBounds({x:0,y:0,width,height});
    }
    const {BrowserWindow,screen}=require("electron");
    const owner=BrowserWindow.fromWebContents(view.webContents)||window;
    const scale=screen.getDisplayMatching(owner.getBounds()).scaleFactor;
    return {source:view.webContents.getMediaSourceId(wc),width,height,scale};
  });
  gateway.desktop=require("./desk.cjs").bindDesktop(gateway,ipc);
  gateway.download=(runtime,id,res)=>{
    const url=new URL("/rt/"+encodeURIComponent(runtime)+"/attachments/shown?id="+id,manager.hubURL);
    const upstream=require("node:http").get(url,{headers:{cookie:"reasonix_token="+manager.hubToken}},response=>{
      if(response.statusCode!==200||response.headers["content-type"]!=="application/octet-stream"){
        response.resume();
        return respond(res,response.statusCode===409?409:404,{error:"文件已更改或不可用"});
      }
      const headers={"Content-Type":"application/octet-stream","Cache-Control":"no-store"};
      if(response.headers["content-length"])headers["Content-Length"]=response.headers["content-length"];
      res.writeHead(200,headers);
      require("node:stream").pipeline(response,res,()=>{});
    });
    upstream.on("error",()=>{
      if(!res.headersSent&&!res.destroyed)respond(res,502,{error:"文件传输失败"});
      else res.destroy();
    });
    res.once("close",()=>upstream.destroy());
  };
  const input = async ({target,action,x,y,text,dx,dy,aspect}) => {
    if(!gateway.options?.control || !gateway.stream || !gateway.allowed.has(target)) throw Error("未授权操作");
    const view=manager.require(target).view;
    const wc=view.webContents;
    const b=view.getBounds();
    // Undo padding inside the encoded frame when the desktop pane resizes.
    if(action==="click" || action==="middle" || action==="scroll"){
      const ratio=b.width/b.height;
      if(aspect>ratio)x=(x-0.5)*aspect/ratio+0.5;
      else if(aspect>0)y=(y-0.5)*ratio/aspect+0.5;
      if(!(x>=0 && x<=1 && y>=0 && y<=1))return;
    }
    const px=(n,max)=>Math.min(max-1,Math.max(0,Math.round(n*max)));
    const pos={x:px(x,b.width),y:px(y,b.height)};
    if(action==="type") return wc.insertText(String(text).slice(0,4096));
    if(action==="enter" || action==="backspace") {
      for(const type of ["keyDown","keyUp"]) wc.sendInputEvent({type,keyCode:action==="enter"?"Enter":"Backspace"});
    } else if(action==="click"||action==="middle"){
      const button=action==="middle"?"middle":"left";
      for(const type of ["mouseDown","mouseUp"]) wc.sendInputEvent({type,...pos,button,clickCount:1});
      if(button==="middle")return {editable:false};
      await new Promise(resolve=>setTimeout(resolve,60));
      if(wc.isDestroyed())return {editable:false};
      const frame=wc.focusedFrame || wc.mainFrame;
      const editable=await frame.executeJavaScript(`(() => {
        let el=document.activeElement;
        while(el?.shadowRoot?.activeElement)el=el.shadowRoot.activeElement;
        if(!el || el.disabled || el.readOnly)return false;
        return el.isContentEditable || el.tagName==="TEXTAREA" ||
          (el.tagName==="INPUT" && ["text","email","number","password","search","tel","url"].includes(el.type));
      })()`).catch(()=>false);
      return {editable:editable===true};
    } else if(action==="scroll") wc.sendInputEvent({type:"mouseWheel",...pos,
      deltaX:Math.round(dx||0),deltaY:Math.round(dy||0),canScroll:true});
  };
  // Only explicit Stop revokes saved credentials. Window shutdown just closes sockets.
  const {app,safeStorage}=require("electron");
  const disk=require("node:fs"),file=path.join(app.getPath("userData"),"mobile-channel.json");
  let config,retry,changing=false;
  const directory=app.getPath("userData");
  const snapshot=()=>({config,keys:gateway.keys,device:gateway.device,name:gateway.name,
     route:gateway.relay?.route,accessToken:gateway.profile?.accessToken,devices:[...gateway.devices]});
  const activate=async(cfg,saved,record)=>{
    if(record?.saved.accessToken&&saved.accessToken!==record.saved.accessToken)saved.devices=[];
    await gateway.start(cfg,{...saved,...record?.saved});
    try{
      if(record){
        record.write(gateway.identityData());
        gateway.storeIdentity=record.write;
      }
      config=cfg;
      gateway.save();gateway.notify();
    }catch(e){gateway.stop();throw e;}
  };
  const secure=()=>safeStorage.isEncryptionAvailable()&&safeStorage.getSelectedStorageBackend?.()!=="basic_text";
  // Unclaimed tokens belong to the setup form. Once assigned, the encrypted
  // per-account identity is authoritative, even while its channel is stopped.
  const drafts=new Map();
  const tokenFile=remote=>path.join(directory,remote?"mobile-remote.draft":"mobile-local.draft");
  const draft=(remote,rotate=false)=>{
    const file=tokenFile(remote);
    if(!rotate&&!drafts.has(remote)&&secure()&&disk.existsSync(file)){
      try{
        const value=safeStorage.decryptString(disk.readFileSync(file));
        if(/^[0-9a-f]{64}$/.test(value))drafts.set(remote,value);
      }catch{}
    }
    if(rotate||!drafts.has(remote)){
      const value=randomBytes(32).toString("hex");
      if(secure())disk.writeFileSync(file,safeStorage.encryptString(value),{mode:0o600});
      drafts.set(remote,value);
    }
    return drafts.get(remote);
  };
  const credentials=async cfg=>{
    const remote=!!cfg.remote;
    if(changing||gateway.starting||gateway.restoring)throw Error("正在切换通道");
    if(gateway.server&&!!gateway.relay===remote&&gateway.profile){
      if(cfg.rotate)await gateway.renew();
      return {token:gateway.profile.accessToken,password:gateway.profile.password,address:remote?config?.address:undefined,bound:true};
    }
    let record;
    if(cfg.account&&cfg.password?.length>=10&&(!remote||cfg.address)){
      try{record=await identity(directory,cfg);}
      catch(e){if(cfg.rotate||e.message.includes("密码不匹配"))throw e;}
    }
    if(changing||gateway.starting||gateway.restoring)throw Error("正在切换通道");
    if(record?.saved.accessToken){
      if(cfg.rotate){
        if(gateway.server&&!!gateway.relay===remote)throw Error("通道已变化，请重新确认");
        record.saved.accessToken=randomBytes(32).toString("hex");
        record.write(record.saved);
      }
      return {token:record.saved.accessToken,bound:true};
    }
    return {token:draft(remote,!!cfg.rotate),bound:false};
  };
  gateway.save=()=>{
    if(!config||!gateway.server)return;
    try{
      let data;
      if(secure()){
        const value=snapshot();
        data={sealed:safeStorage.encryptString(JSON.stringify(value)).toString("base64")};
      }else{
        if(config.remote||config.account){
          disk.rmSync(file,{force:true});
          gateway.startupError="系统密钥库不可用，账号访问无法自动恢复";
          return;
        }
        data={config:{host:config.host,port:config.port,pairHost:config.pairHost}};
      }
      disk.writeFileSync(file+".tmp",JSON.stringify(data),{mode:0o600});
      disk.renameSync(file+".tmp",file);
    }catch{gateway.startupError="无法保存连接设置，请检查系统密钥库和配置目录";}
  };
  const restore=async()=>{
    if(changing||gateway.disposed||gateway.server||gateway.starting||!disk.existsSync(file))return;
    gateway.restoring=true;
    try{
      const data=JSON.parse(disk.readFileSync(file,"utf8"));
      const saved=data.sealed?JSON.parse(safeStorage.decryptString(Buffer.from(data.sealed,"base64"))):data;
      config=saved.config;
      if(!config.remote&&config.host===ANY_IPV4&&!addresses().includes(config.pairHost)){
        config.pairHost=addresses()[0];
        delete saved.keys;delete saved.device;
      }
      gateway.startupError="";
      await activate(config,saved,await identity(directory,config));
    }catch(e){
      gateway.startupError="自动恢复失败，稍后重试 · "+e.message;
      if(!gateway.disposed)retry=setTimeout(restore,20000);
    }finally{gateway.restoring=false;gateway.notify();}
  };
  // The sidecar bootstrap can navigate again after its first load. Restore
  // only once the final main document has settled, and again after reload.
  wc.on("did-finish-load",()=>{
    clearTimeout(retry);
    retry=setTimeout(restore,650);
  });
  const start=async cfg=>{
    if(changing||gateway.starting||gateway.restoring)throw Error("正在切换通道");
    clearTimeout(retry);changing=true;
    try{
      const record=await identity(directory,cfg);
      const fresh=record&&!record.saved.accessToken;
      if(fresh)record.saved.accessToken=draft(!!cfg.remote);
      if(record&&cfg.expectedToken&&!equal(record.saved.accessToken,cfg.expectedToken))throw Error("令牌已变化，请重新确认");
      delete cfg.expectedToken;
      if(cfg.remote)await check(cfg.address);
      const previous=gateway.server?snapshot():null;
      if(previous)gateway.stop();
      gateway.startupError="";
      try{
        await activate(cfg,{},record);
        if(fresh){
          drafts.delete(!!cfg.remote);
          try{disk.rmSync(tokenFile(!!cfg.remote),{force:true});}catch{}
        }
      }
      catch(e){
        if(previous&&!gateway.disposed)await activate(previous.config,previous,await identity(directory,previous.config));
        throw e;
      }
      return gateway.status();
    } finally {changing=false;if(!gateway.server&&disk.existsSync(file))retry=setTimeout(restore,20000);}
  };
  const stop=()=>{
    if(changing)throw Error("正在切换通道");
    clearTimeout(retry);config=null;gateway.startupError="";
    const result=gateway.stop();
    disk.rmSync(file,{force:true});
    return result;
  };
  const methods={credentials,accessToken:()=>gateway.profile?.accessToken,roster:v=>gateway.roster(v),routeChange:v=>gateway.routeChange(v),check,renew:()=>gateway.renew(),input,release:t=>{if(manager.mirrorTarget===t)manager.setMirror("")},status:()=>gateway.status(),start,stop,
    publish:data=>gateway.publish(data),reply:data=>gateway.reply(data),source:t=>gateway.source(t)};
  for(const [name,fn] of Object.entries(methods)){
    ipc.handle("mobile:"+name,(e,arg)=>{
      if(e.sender!==wc || e.senderFrame!==wc.mainFrame) throw Error("Invalid renderer");
      return fn(arg);
    });
  }
  wc.on("did-start-navigation",(_e,_url,same,main)=>{
    if(main&&!same){clearTimeout(retry);if(gateway.server)gateway.stop();}
  });
  wc.on("render-process-gone",()=>gateway.stop());
  wc.once("destroyed",()=>{
    clearTimeout(retry);gateway.disposed=true;
    gateway.stop();
    gateway.desktop.dispose();
    for(const name of Object.keys(methods)) ipc.removeHandler("mobile:"+name);
  });
}
module.exports={registerMobile,Companion,addresses,pairingAddress};
