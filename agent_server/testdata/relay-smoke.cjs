// Run in Electron with AGENT_SERVER set to the candidate binary.
const {app,BrowserWindow}=require('electron')
const fs=require('node:fs'),os=require('node:os'),path=require('node:path')
const {execFileSync,spawn}=require('node:child_process')
const {once}=require('node:events')
const {Companion}=require('../../desktop/electron/mobile.cjs')
const dir=fs.mkdtempSync(path.join(os.tmpdir(),'rx-turn-test-'))
const bin=process.env.AGENT_SERVER
const g=new Companion(()=>{})
let child
const proxies=[]
async function verify(ice,transport){
 const cfg={iceTransportPolicy:'relay',iceServers:[{...ice,urls:ice.urls.filter(s=>s.endsWith('='+transport))}]}
 const a=new RTCPeerConnection(cfg),b=new RTCPeerConnection(cfg)
 let got='',frames=0,codec,route,rtt
 const dc=a.createDataChannel('controls')
 b.ondatachannel=e=>e.channel.onmessage=m=>{got=m.data;e.channel.send('cursor')}
 dc.onopen=()=>dc.send('key')
 dc.onmessage=e=>{got+='-'+e.data}
 const canvas=document.createElement('canvas')
 canvas.width=320;canvas.height=240
 const ctx=canvas.getContext('2d')
 const t=setInterval(()=>{ctx.fillStyle='hsl('+(Date.now()/10%360)+',60%,55%)';ctx.fillRect(0,0,320,240)},65)
 const track=canvas.captureStream(16).getVideoTracks()[0]
 b.addTrack(track)
 a.addTransceiver('video',{direction:'recvonly'})
 const v=document.createElement('video')
 v.muted=true;v.autoplay=true;document.body.append(v)
 a.ontrack=e=>v.srcObject=new MediaStream([e.track])
 async function gather(pc,offer){
   await pc.setLocalDescription(offer)
   for(let i=0;i<65&&pc.iceGatheringState!=='complete';i++)await new Promise(r=>setTimeout(r,50))
   if(!pc.localDescription.sdp.includes(' typ relay'))throw Error(transport+' missing relay candidate')
 }
 try{
  await gather(a,await a.createOffer())
  await b.setRemoteDescription(a.localDescription)
  await gather(b,await b.createAnswer())
  await a.setRemoteDescription(b.localDescription)
  for(let i=0;i<80;i++){
    await new Promise(r=>setTimeout(r,100))
    const stats=await a.getStats()
    stats.forEach(x=>{
      if(x.type==='inbound-rtp'){frames=x.framesDecoded;codec=stats.get(x.codecId)?.mimeType}
      if(x.type==='candidate-pair'&&x.nominated&&x.state==='succeeded'){
        const local=stats.get(x.localCandidateId)
        route=[local.candidateType,local.relayProtocol,stats.get(x.remoteCandidateId).candidateType]
        rtt=x.currentRoundTripTime
      }
    })
    if(frames>3&&got==='key-cursor'&&route?.[0]==='relay'&&route[2]==='relay')return {transport,frames,codec,got,route,rtt}
  }
  throw Error([transport,frames,got,a.connectionState,b.connectionState].join(' '))
 }finally{clearInterval(t);a.close();b.close();track.stop();v.remove()}
}
async function main(){
 const w=new BrowserWindow({show:false,webPreferences:{backgroundThrottling:false}})
 await w.loadURL('data:text/html,<body>TURN test</body>')
 const host=process.env.TEST_BIND||'127.0.0.1'
 const backend=process.env.TEST_PROXY?'127.0.0.1':host
 let advertised=host+':16458',turn=host+':16478'
 if(process.env.TEST_PROXY){
   const net=require('node:net'), dgram=require('node:dgram')
   async function forward(port){
     const proxy=net.createServer(client=>{
       const upstream=net.connect(port,backend)
       const stop=()=>{client.destroy();upstream.destroy()}
       for(const socket of [client,upstream]){socket.on('error',stop);socket.on('close',stop)}
       client.pipe(upstream);upstream.pipe(client)
     }).listen(0,host)
     await once(proxy,'listening')
     proxies.push(proxy)
     return proxy.address().port
   }
   advertised=host+':'+await forward(16458)
   const port=await forward(16478)
   turn=host+':'+port
   const flows=new Map(),udp=dgram.createSocket('udp4')
   udp.on('message',(buf,peer)=>{
     const key=peer.address+':'+peer.port
     let upstream=flows.get(key)
     if(!upstream){
       upstream=dgram.createSocket('udp4')
       upstream.on('message',data=>udp.send(data,peer.port,peer.address))
       flows.set(key,upstream)
       proxies.push(upstream)
     }
     upstream.send(buf,16478,backend)
   })
   udp.bind(port,host)
   await once(udp,'listening')
   proxies.push(udp)
 }
 const address=execFileSync(bin,['-port',backend+':16458','-turn-port',backend+':16478','-turn-public',turn,'-relay-range','0.0.0.0:34500-34549','-public',advertised],{cwd:dir}).toString().trim()
 child=spawn(bin,[],{cwd:dir})
 child.stderr.on('data',v=>console.log(String(v).trim().slice(0,190)))
 await once(child.stderr,'data')
 const state=await g.start({remote:true,address,account:'test-turn',password:'local-smoke-test'})
 const ice=state.iceServers.find(s=>s.username)
 if(!ice?.urls.includes('turn:'+turn+'?transport=udp'))throw Error('ICE endpoint mismatch')
 for(const t of ['udp','tcp']){
   const result=await w.webContents.executeJavaScript('('+verify.toString()+')('+JSON.stringify(ice)+',"'+t+'")')
   console.log(JSON.stringify(result))
 }
}
app.whenReady().then(main).then(()=>{console.log('TURN PASS');app.exitCode=0},e=>{console.error(e.message.slice(0,165));app.exitCode=1}).finally(()=>{
 g.stop();for(const proxy of proxies)proxy.close();child?.kill();fs.rmSync(dir,{recursive:true,force:true});app.exit(app.exitCode)
})
