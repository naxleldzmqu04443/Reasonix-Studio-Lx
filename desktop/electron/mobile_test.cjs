"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const {Companion,addresses,pairingAddress} = require("./mobile.cjs");
const {EventEmitter} = require("node:events");

// Synchronous request doubles collect decoded frames. The transport test below
// exercises the production gzip stream with a real writable response.
class TestCompanion extends Companion {
  sse(res){res.writeHead(200);}
}
function request(url,token,body,headers={}) {
  const req = {
    url,method:body?"POST":"GET",
    headers:{authorization:"Bearer "+token,...headers},
    async *[Symbol.asyncIterator]() {yield Buffer.from(JSON.stringify(body));},
  };
  const res=Object.assign(new EventEmitter(),{
    socket:{setKeepAlive(){}}, frames:[],
    writeHead(status){this.status=status;this.headersSent=true;},
    write(raw){this.frames.push(JSON.parse(raw.slice(6)));},
    end(raw){if(raw)this.value=JSON.parse(raw);},
  });
  return {req,res};
}

test("pairing is single use and does not accept web origins",async()=>{
  const g=new TestCompanion(()=>{});
  g.ticket="ticket";g.expires=Date.now()+1000;
  for(const [token,headers,expected] of [
    ["ticket",{origin:"https://example.org"},403],["wrong",{},403],["ticket",{},200],["ticket",{},403]
  ]){
    const {req,res}=request("/pair",token,{},headers);
    await g.request(req,res);
    assert.equal(res.status,expected);
    if(expected===200)assert.equal(res.value.token,g.device);
  }
  g.stop();
});

test("permission checks, reconnect, stale events and revocation",async t=>{
  const g=new TestCompanion(()=>{},target=>target);
  t.after(()=>g.stop());
  g.device="paired";
  g.options={mirror:true,chat:false,control:false,approve:false};
  const open=async()=>{
    const {req,res}=request("/events","paired");
    await g.request(req,res);
    return res;
  };
  const a=await open(),epoch=g.epoch;
  assert.equal(a.frames[0].kind,"ready");
  for(const action of ["submit","approve","answer","input","cancel","newSession","openSession","addWorkspace","listDirectory","createDirectory","setModel","setEffort","routerSelect","routerPage","arbitrary"]){
    const {req,res}=request("/command","paired",{action});
    await g.request(req,res);
    assert.equal(res.status,403);
  }
  g.publish({epoch,targets:["visible"],patch:{kind:"state"}});
  assert.equal(g.source("visible"),"visible");
  assert.throws(()=>g.source("other"));
  const b=await open();
  assert.throws(()=>g.source("visible"));
  g.publish({epoch,patch:{kind:"stale"}});
  assert.equal(b.frames.length,1);
  g.stop();
  const {req,res}=request("/events","paired");
  await g.request(req,res);
  assert.equal(res.status,401);
});


test("all-interface binding advertises a concrete LAN address",()=>{
  const nic=address=>[{family:"IPv4",address,internal:false}];
  const local=addresses({
    Tunnel:nic("198.18.0.1"), "VMware VMnet8":nic("192.168.37.1"),
    docker0:nic("172.17.0.1"), "Wi-Fi":nic("192.168.1.9"),
    loopback:[{family:"IPv4",address:"127.0.0.1",internal:true}]
  });
  assert.equal(new Companion(()=>{}).status().host,"0.0.0.0");
  assert.equal(pairingAddress("0.0.0.0","",local),"192.168.1.9");
  assert.equal(pairingAddress("0.0.0.0","192.168.37.1",local),"192.168.37.1");
  assert.equal(pairingAddress("192.168.1.9","192.168.37.1",local),"192.168.1.9");
  assert.throws(()=>pairingAddress("0.0.0.0","",[]));
  assert.throws(()=>pairingAddress("0.0.0.0","0.0.0.0",local));
  assert.throws(()=>pairingAddress("0.0.0.0","203.0.113.1",local));
  assert.throws(()=>pairingAddress("203.0.113.1","",local));
});

test("directory picker lists names, requires permission and only creates a new child",async t=>{
  const fs=require("node:fs/promises"),path=require("node:path"),os=require("node:os");
  const root=await fs.mkdtemp(path.join(os.tmpdir(),"rx-dir-"));
  const g=new TestCompanion(()=>{});
  t.after(async()=>{g.stop();await fs.rm(root,{recursive:true,force:true})});
  g.options={chat:false};g.device="paired";
  const stream=request("/events","paired");
  await g.request(stream.req,stream.res);
  const call=async(action,extra={})=>{
    const {req,res}=request("/command","paired",{action,path:root,...extra});
    await g.request(req,res);
    return res;
  };
  await fs.writeFile(path.join(root,"note.txt"),"not in reply");
  assert.equal((await call("listDirectory")).status,403);
  assert.equal((await call("addWorkspace")).status,403);
  g.options.chat=true;
  assert.equal((await call("createDirectory",{name:"../escape"})).status,400);
  assert.equal((await call("createDirectory",{name:"新项目"})).status,200);
  assert.equal((await call("createDirectory",{name:"新项目"})).status,400);
  const {value}=await call("listDirectory");
  assert.deepEqual(value.entries.map(e=>[e.name,e.dir]),[["新项目",true],["note.txt",false]]);
  assert.equal(JSON.stringify(value).includes("not in reply"),false);
  assert.equal((await call("listDirectory",{path:path.join(root,"note.txt")})).status,400);
  assert.equal((await call("listDirectory",{filter:"NOTE"})).value.entries.length,1);
});


test("two phones select separate tabs and acknowledge only the visible completion",async t=>{
  const sent=[];
  const g=new TestCompanion((name,data)=>sent.push({name,data}));
  g.profile={};
  g.relay={online:true,ep:{host:"localhost",port:7458},stop(){}};
  g.options={chat:true,mirror:true};
  t.after(()=>g.stop());
  const tabs=[{id:"pc",title:"one"},{id:"second",title:"two",unread:true,completed:"v2"}];
  g.roster({active:"pc",tabs});
  const call=async(token,body)=>{
    const {req,res}=request(body?"/command":"/events",token,body);
    await g.request(req,res);
    return res;
  };
  for(const id of ["a","b"])g.devices.set(id,{id});
  const a=await call("a"),b=await call("b");
  assert.equal(a.runtime,"pc");
  await call("a",{action:"selectTab",runtimeId:"second"});
  assert.equal(a.runtime,"second");
  assert.equal(b.runtime,"pc");
  const epoch=g.rooms.get("second").key;
  g.publish({epoch,runtime:"second",patch:{kind:"state",runtime:"second",reset:true,count:1,changes:[{i:0,row:{text:"only here"}}]}});
  assert.equal(a.frames.at(-1).kind,"state");
  assert.ok(!b.frames.some(f=>f.kind==="state"));
  assert.equal((await call("b",{runtime:"second",action:"submit",text:"wrong"})).status,409);
  const commands=sent.filter(m=>m.name==="command");
  assert.equal(commands.length,0);
  await call("a",{runtime:"second",action:"readTab",completed:"v1"});
  await call("b",{runtime:"second",action:"readTab",completed:"v2"});
  assert.equal(sent.filter(m=>m.name==="read").length,0);
  await call("a",{runtime:"second",action:"readTab",completed:"v2"});
  assert.deepEqual(sent.filter(m=>m.name==="read").map(m=>m.data),[{runtime:"second",completed:"v2"}]);
  g.roster({active:"second",tabs});
  assert.equal(b.runtime,"pc");
  g.roster({active:"pc",tabs:tabs.slice(0,1)});
  assert.equal(a.runtime,"pc");
  assert.ok(!g.rooms.has("second"));
});

test("local account invitations, device probe and rotation",async t=>{
  const g=new TestCompanion(()=>{});
  const crypto=require("node:crypto");
  g.server={close(){},closeAllConnections(){}};
  t.after(()=>g.stop());
  const accessToken=crypto.randomBytes(32).toString("hex");
  const auth={account:"demo",password:"temp-user-1234",accessToken};
  const status=await g.issue({base:"rx1://127.0.0.1:7459/"+("a".repeat(64)),...auth});
  const {base,grant,box}=JSON.parse(Buffer.from(status.code.slice(6),"base64url"));
  const post=async(path,token,body={})=>{
    const {req,res}=request(path,token,body);
    await g.request(req,res);
    return res;
  };
  assert.equal((await post("/pair",grant)).status,403);
  assert.equal((await post("/unlock","invalid")).status,403);
  const key=(await post("/unlock",grant)).value.key;
  const data=Buffer.from(box,"base64url");
  const cipher=crypto.createDecipheriv("aes-256-gcm",Buffer.from(key,"base64url"),data.subarray(0,12));
  cipher.setAAD(Buffer.from(base));cipher.setAuthTag(data.subarray(-16));
  const decrypted=JSON.parse(Buffer.concat([cipher.update(data.subarray(12,-16)),cipher.final()]).toString());
  assert.deepEqual(decrypted,auth);
  const paired=await post("/pair","manual",decrypted);
  const token=paired.value.token;
  assert.equal((await post("/ping",token)).status,200);
  await g.renew();
  assert.equal((await post("/ping",token)).status,401);
  assert.equal((await post("/pair","manual",decrypted)).status,403);
  assert.equal((await post("/unlock",grant)).status,403);
});

test("download requires a paired peer and a live show_file result in its own tab",async()=>{
  const g=new TestCompanion(()=>{});
  const id="a".repeat(64), url="/download/"+id;
  g.device="alice";
  g.stream={runtime:"r1",write(){}};
  g.peers.set("alice",g.stream);
  g.bind();
  const room=g.rooms.get("r1");
  const update=row=>g.publish({runtime:"r1",epoch:room.key,patch:{kind:"state",changes:[{i:0,row}],count:1}});
  const download=async(token)=>{
    const {req,res}=request(url,token);
    await g.request(req,res);
    return res.status;
  };
  g.download=(runtime,key,res)=>{assert.equal(runtime,"r1");assert.equal(key,id);res.writeHead(200);};
  const output=JSON.stringify({kind:"show_file",files:[{id}]});
  update({t:"tool",tool:{name:"bash",output}});
  assert.equal(await download("alice"),404);
  update({t:"tool",tool:{name:"show_file",output}});
  assert.equal(await download("none"),401);
  assert.equal(await download("alice"),200);
  g.stream.runtime="r2";
  assert.equal(await download("alice"),404);
  g.stream.runtime="r1";
  update({t:"say",text:output});
  assert.equal(await download("alice"),404);
});

test("route changes reach both phone and background watcher once, never on snapshot",()=>{
  const g=new TestCompanion(()=>{});
  const phone=request("/events","test").res, watcher=request("/watch","test").res;
  phone.runtime="r";
  g.peers.set("test",phone);
  g.watchers.set("test",watcher);
  const snapshot={active:"r",tabs:[{id:"r",title:"Session"}]};
  g.roster(snapshot);
  for(const from of ["","Beta","Alpha"])g.routeChange({runtime:"r",from,to:"Beta"});
  g.roster(snapshot);
  for(const res of [phone,watcher]){
    assert.deepEqual(res.frames.map(f=>f.kind),["roster","routeChange","roster"]);
    assert.equal(res.frames[1].from,"Alpha");
    assert.equal(res.frames[1].to,"Beta");
  }
});

test("tail-first history over gzip, ordered before live patches, legacy clients still receive full snapshots",async()=>{
  const {PassThrough}=require("node:stream");
  const {createGunzip}=require("node:zlib");
  const gateway=Companion.prototype;
  const changes=Array.from({length:3000},(_,i)=>({i,row:{id:String(i),text:"中文".repeat(i===2995?54000:60)}}));
  const reset={kind:"state",runtime:"tab",reset:true,count:changes.length,changes};
  for(const tailFirst of [true,false]){
    const res=Object.assign(new PassThrough(),{tailFirst,writeHead(){}});
    const reader=res.pipe(createGunzip()).setEncoding("utf8");
    gateway.sse(res);
    gateway.write(res,reset);
    gateway.write(res,{kind:"state",reset:false,changes:[{i:2999,append:{text:"!"}}]});
    res.gz.end();
    let text="";
    for await(const chunk of reader)text+=chunk;
    const events=text.trim().split("\n\n").map(line=>JSON.parse(line.slice(6)));
    assert.equal(events.pop().changes[0].append.text,"!");
    assert.equal(events[0].kind,"state");
    if(!tailFirst)assert.equal(events.length,1);
    else assert.equal(events[0].changes.length,4);
    let next=changes.length;
    for(const event of events){
      if(next!==changes.length)assert.equal(event.kind,"history");
      next-=event.changes.length;
      assert.equal(event.historyStart??0,next);
      assert.deepEqual(event.changes,changes.slice(next,next+event.changes.length));
    }
    assert.equal(next,0);
  }
});
