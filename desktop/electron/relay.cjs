"use strict";
const net=require("node:net"),tls=require("node:tls"),crypto=require("node:crypto");
const {promisify}=require("node:util");
const scrypt=promisify(crypto.scrypt);
const hex=()=>crypto.randomBytes(24).toString("hex");
const hash=s=>crypto.createHash("sha256").update(s).digest("hex");
function endpoint(address){
  const match=/^rxs:\/\/([A-Za-z0-9.-]{1,253}):(\d{1,5})\/([a-f0-9]{64})\/([a-f0-9]{48})$/.exec(address.trim());
  if(!match||+match[2]<1||+match[2]>65535)throw Error("请粘贴 agent_server 生成的 rxs:// 服务器地址");
  return {host:match[1],port:+match[2],pin:match[3],key:match[4]};
}
// Pin the exact server certificate from setup before transmitting credentials.
function dial(ep,data){
  return new Promise((resolve,reject)=>{
    const socket=tls.connect({host:ep.host,port:ep.port,minVersion:"TLSv1.3",rejectUnauthorized:false});
    socket.setTimeout(7500,()=>socket.destroy());
    socket.on("error",()=>reject(Error("连接服务器失败")));
    socket.once("close",()=>reject(Error("服务器不可用或地址凭据已失效")));
    socket.once("secureConnect",()=>{
      if(hash(socket.getPeerCertificate().raw)!==ep.pin){
        reject(Error("服务器指纹不匹配"));socket.destroy();return;
      }
      socket.write(JSON.stringify({...data,key:ep.key})+"\n");
      resolve(socket);
    });
  });
}
function lines(socket,receive){
  let rest="";
  socket.setEncoding("utf8");
  socket.on("data",chunk=>{
    rest+=chunk;
    if(rest.length>16384)return socket.destroy();
    let at;
    while((at=rest.indexOf("\n"))>=0){
      const line=rest.slice(0,at);rest=rest.slice(at+1);
      try{receive(JSON.parse(line));}catch{socket.destroy();return;}
    }
  });
}
async function check(address){
  const ep=endpoint(address),c=await dial(ep,{op:"health"});
  return new Promise((resolve,reject)=>{
    c.once("close",()=>reject(Error("服务器检查失败，请确认地址和版本")));
    lines(c,m=>{if(m.protocol==="reasonix/2")resolve(true);c.destroy();});
  });
}
// Exercise exactly the phone path including the certificate forwarded by the relay.
function probe(ep,route,pin){
  return new Promise((resolve,reject)=>{
    const raw=net.connect(ep.port,ep.host);
    const timer=setTimeout(()=>raw.destroy(),8500);
    raw.on("error",()=>raw.destroy());
    raw.once("close",()=>{clearTimeout(timer);reject(Error("转发测试失败，请确认服务器端口可达"));});
    raw.once("connect",()=>{
      raw.write("RX2 "+route+"\n");
      const session=tls.connect({socket:raw,rejectUnauthorized:false});
      session.on("error",()=>raw.destroy());
      session.once("secureConnect",()=>{
        if(hash(session.getPeerCertificate().raw)===pin)resolve(true);
        session.destroy();
      });
    });
  });
}
class Relay {
  constructor(address,localPort,pin,update){
    this.address=address;this.ep=endpoint(address);this.localPort=localPort;this.pin=pin;this.update=update;
    this.route=hex();this.sockets=new Set();
    this.base="rx2://"+this.ep.host+":"+this.ep.port+"/"+this.route+"/"+pin;
  }
  async open(account,password){
    if(!/^[a-zA-Z0-9_.@-]{3,64}$/.test(account)||typeof password!=="string"||password.length<10||password.length>128)
      throw Error("账号需 3–64 位英文、数字或 _.@-，密码需 10–128 位");
    await check(this.address);
    this.account=account;
    this.auth={op:"host",route:this.route,account:hash(account),
      proof:(await scrypt(password,"rx2:"+this.ep.pin+":"+account,32)).toString("hex")};
    await this.connect();
  }
  async connect(){
    if(this.stopped)throw Error("服务已关闭");
    const c=await dial(this.ep,this.auth);
    if(this.stopped){c.destroy();throw Error("服务已关闭");}
    this.control=c;
    await new Promise((resolve,reject)=>{
      let ready=false;
      c.once("close",()=>{
        clearInterval(this.ping);
        for(const s of this.sockets)s.destroy();
        if(!ready)return reject(Error("服务器未响应"));
        if(!this.stopped&&this.active)this.retry();
      });
      lines(c,m=>{
        if(m.error){
          reject(Error(m.error==="online"?"此账号已在另一台 PC 开启远程访问":"账号已存在，密码错误"));c.destroy();return;
        }
        if(m.ready&&!ready){
          ready=true;this.ice=Array.isArray(m.ice)?m.ice:[];
          c.setTimeout(41000);this.ping=setInterval(()=>c.write("ping\n"),12000);
          resolve();
        }
        if(ready&&/^[a-f0-9]{48}$/.test(m.accept))void this.accept(c,m.accept);
      });
    });
    await probe(this.ep,this.route,this.pin);
    if(c.destroyed||this.stopped)throw Error("服务器已断开");
    this.active=true;this.online=true;this.delay=0;
  }
  retry(){
    if(this.stopped||this.timer)return;
    this.online=false;this.update();
    this.delay=Math.min(20000,(this.delay||1000)*2);
    this.timer=setTimeout(async()=>{
      this.timer=null;
      try{await this.connect();this.update();}
      catch{this.control?.destroy();this.retry();}
    },this.delay);
  }
  async accept(c,id){
    let a;
    try{a=await dial(this.ep,{op:"accept",route:this.route,id});}catch{return;}
    if(c.destroyed||c!==this.control||this.stopped){a.destroy();return;}
    a.setTimeout(0);
    // Sole destination is the app's private, ephemeral HTTPS listener.
    const b=net.connect(this.localPort,"127.0.0.1");
    this.sockets.add(a);
    const close=()=>{this.sockets.delete(a);a.destroy();b.destroy();};
    for(const s of [a,b]){s.on("error",close);s.once("close",close);}
    a.pipe(b);b.pipe(a);
  }
  stop(){
    this.stopped=true;this.online=false;clearTimeout(this.timer);clearInterval(this.ping);
    this.control?.destroy();
    for(const s of this.sockets)s.destroy();
  }
}
module.exports={Relay,check,endpoint};
