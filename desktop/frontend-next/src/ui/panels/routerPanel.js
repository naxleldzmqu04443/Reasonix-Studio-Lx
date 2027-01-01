import { providerIcon } from "./providerIcon"
import "./routerPanel.css"

const el=(tag,cls="",value)=>{
  const node=document.createElement(tag)
  node.className=cls
  if(value!=null)node.textContent=value
  return node
}
function btn(label,fn,cls="",title=""){
  const b=el("button",cls,label)
  b.type="button"
  b.onclick=fn
  if(title){b.title=title;b.setAttribute("aria-label",title)}
  return b
}
const known=x=>x!=null&&x!==""&&Number.isFinite(Number(x))&&Number(x)>=0
const num=(x,n=6)=>Number(x).toLocaleString("en-US",{maximumFractionDigits:n})
const price=(x,factor=1e6)=>!known(x)?"—":Number(x)===0?"免费":"$"+num(x*factor,9)
const pct=x=>known(x)?num(x,2)+"%":"—"
const precision=r=>!r.quantization||r.quantization==="unknown"?"unknown":r.quantization.toUpperCase()

// OpenRouter 官网的隐私徽章：training / retainsPrompts / safetyRetention / verifiedZdr 的组合
const POLICY={
  "trains-retains":["训练","negative","该供应商可能把提示词用于训练，并保留提示数据"],
  "trains-does-not-retain":["训练","negative","该供应商可能把提示词用于训练，但不保留提示数据"],
  "trains-unreported":["训练","negative","该供应商可能把提示词用于训练，未报告是否保留提示数据"],
  logs:["保留","warning","该供应商会保留提示词，但不用于训练"],
  unreported:["未报告","neutral","不用于训练，但未报告是否保留提示词"],
  unknown:["未知","neutral","临时供应商，训练和保留策略未知"],
  zdr:["ZDR","positive","不用于训练，也不保留提示数据"],
  "verified-zdr":["已验证 ZDR","positive","不用于训练、不保留提示数据，并经第三方验证"],
  "safety-retention":["ZDR · 安全保留","info","不用于训练；为防滥用可能保留提示与回复"],
  "verified-safety-retention":["已验证 ZDR · 安全保留","info","不用于训练；为防滥用可能保留提示与回复，并经第三方验证"]
}
function policyState(r){
  const p=r.privacy
  if(!p)return null
  if(r.provisional)return "unknown"
  const t=p.training===true,ret=p.retainsPrompts,s=p.safetyRetention===true,z=p.verifiedZdr===true
  if(ret==null)return t?"trains-unreported":"unreported"
  if(t)return ret?"trains-retains":"trains-does-not-retain"
  if(ret)return "logs"
  if(s)return z?"verified-safety-retention":"safety-retention"
  return z?"verified-zdr":"zdr"
}
const SHIELD='<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z"/>'
const MARK={positive:'<path d="m9 12 2 2 4-4"/>',info:'<path d="m9 12 2 2 4-4"/>',warning:'<path d="M12 8v4m0 4h.01"/>',negative:'<path d="M12 8v4m0 4h.01"/>',neutral:'<path d="M9.1 9a3 3 0 0 1 5.82 1c0 2-3 3-3 3M12 17h.01"/>'}
// 精度下面那排标识：隐私盾牌 + in-region 国旗；数据来自 PC 解析的模型页，旧版 PC 没有就不显示
function badges(r){
  const box=el("div","or-badges")
  const state=policyState(r)
  if(state){
    const [label,tone,desc]=POLICY[state]
    const icon=el("span","or-shield "+tone)
    icon.innerHTML=SHIELD+MARK[tone]+"</svg>"
    icon.title="隐私："+label+" · "+desc
    icon.setAttribute("aria-label","隐私："+label+" · "+desc)
    box.append(icon)
  }
  return box
}
function logo(r){
  const name=r.provider_name||r.tag
  const src=providerIcon(name)||providerIcon(r.tag)
  if(!src)return el("span","or-logo fallback",name.slice(0,1).toUpperCase())
  const img=el("img","or-logo")
  img.alt="";img.src=src
  return img
}
const tokenNum=(x,n=2)=>Number(x).toLocaleString("en-US",{useGrouping:false,maximumFractionDigits:n})
const tokenYi=x=>!known(x)?"—":x>0&&x<1e6?"<0.01 亿":tokenNum(x/1e8)+" 亿"
const rate=x=>known(x)?Number(x).toFixed(2)+"%":"—"
const status=x=>!known(x)?"missing":x>=99?"ok":x>=95?"mid":"low"
function availability(days){
  let sum=0,time=0
  for(const d of days||[])if(d.judgedMinutes>0&&known(d.uptime)){
    sum+=d.uptime*d.judgedMinutes;time+=d.judgedMinutes
  }
  return time?sum/time:null
}
const recent=r=>availability(r.days?.slice(-3))??r.uptime_last_1d
function cell(label,value){
  const tile=el("div","or-cell")
  tile.append(el("small","",label),el("strong","",value))
  return tile
}
function performanceGrid(r){
  const grid=el("div","or-perf")
  const speed=r.throughput_last_30m?.p50,latency=r.latency_last_30m?.p50
  const days=r.days?.slice(-3)||[],uptime=recent(r)
  const strip=el("span","or-mini")
  for(let i=days.length-3;i<days.length;i++){
    const d=days[i],v=d?.judgedMinutes>0?d.uptime:null
    const block=el("i",status(v))
    block.title=d?d.date.slice(0,10)+" · "+rate(v):"暂无当日统计"
    strip.append(block)
  }
  const healthy=cell(known(availability(days))?"正常运行时间":"24h 可用率",rate(uptime))
  healthy.lastChild.prepend(strip)
  grid.append(cell("延迟",known(latency)?num(latency,2)+" s":"—"),
    cell("吞吐量",known(speed)?num(speed,1)+" tok/s":"—"),healthy)
  return grid
}
function heading(label,value){
  const h=el("h4","",label)
  if(value!=null)h.append(el("b","",value))
  return h
}
function inspect(track,items,label,readout){
  let current=-1
  function choose(i){
    if(current>=0)track.children[current].classList.remove("active")
    current=Math.max(0,Math.min(items.length-1,i))
    track.children[current].classList.add("active")
    const [date,value]=label(items[current])
    readout.replaceChildren(el("span","",date),el("span","",value))
    track.setAttribute("aria-valuenow",String(current+1))
    track.setAttribute("aria-valuetext",date+" · "+value)
  }
  track.tabIndex=0;track.setAttribute("role","slider")
  track.setAttribute("aria-valuemin","1")
  track.setAttribute("aria-valuemax",String(items.length))
  track.onpointerdown=track.onpointermove=e=>{
    const box=track.getBoundingClientRect()
    choose(Math.floor((e.clientX-box.left)*items.length/box.width))
  }
  track.onkeydown=e=>{
    if(e.key!=="ArrowLeft"&&e.key!=="ArrowRight")return
    e.preventDefault();e.stopPropagation()
    choose(current+(e.key==="ArrowLeft"?-1:1))
  }
  choose(items.length-1)
}
function charts(r,data){
  const area=el("div","or-charts")
  const hours=data?.hours||[],days=data?.volumes||[]
  const stamp=d=>new Date(d.date.replace(" ","T")+"Z").toLocaleString("zh-CN",{
    month:"numeric",day:"numeric",hour:"2-digit",minute:"2-digit",hour12:false})
  if(hours.length){
    const bar=el("div","or-hours"),time=el("small","or-read")
    const label=d=>[stamp(d),d.judgedMinutes>0?rate(d.uptime):"暂无统计"]
    bar.setAttribute("aria-label","逐小时正常运行时间")
    for(const d of hours)bar.append(el("i",status(d.judgedMinutes>0?d.uptime:null)))
    inspect(bar,hours,label,time)
    const ticks=el("div","or-ticks")
    for(const k of [0,1,2,3]){
      const date=stamp(hours[Math.round((hours.length-1)*k/3)])
      ticks.append(el("small","",date.split(" ")[0]))
    }
    area.append(heading("近期正常运行时间",rate(availability(hours))),
      el("small","or-range",stamp(hours[0])+" – "+stamp(hours[hours.length-1])),bar,ticks,time)
  }else area.append(heading("近期正常运行时间"),el("small","","暂无每小时统计"))
  const total=r.summary?.totalTokens
  const title=heading("已处理 Token",tokenYi(total))
  if(known(total))title.title=tokenNum(total,0)+" Token"
  area.append(title,el("small","","下图为供应商每日用量（UTC），与端点汇总的统计范围可能不同。"))
  if(days.length){
    const plot=el("div","or-plot"),axis=el("div","or-axis"),bars=el("div","or-bars")
    const peak=Math.max(...days.map(d=>d.tokens),1)
    const unit=Math.pow(10,Math.floor(Math.log10(peak))-1)
    const max=Math.ceil(peak/(unit*4))*unit*4
    bars.setAttribute("aria-label","每日处理 Token")
    for(let i=4;i>=0;i--){
      const value=max*i/4
      axis.append(el("span","",!value?"0":value>=1e8?tokenNum(value/1e8)+"亿":value>=1e4?tokenNum(value/1e4)+"万":tokenNum(value,1)))
    }
    const point=el("small","or-read")
    for(const [i,d] of days.entries()){
      const col=el("div"),bar=el("i")
      bar.style.height=(100*d.tokens/max)+"%"
      col.append(bar)
      if(i%Math.ceil(days.length/6)===0)col.append(el("small","",d.date.slice(5,10).replace("-","/")))
      bars.append(col)
    }
    inspect(bars,days,d=>[d.date,tokenYi(d.tokens)],point)
    plot.append(axis,bars);area.append(plot,point)
  }else area.append(el("small","or-read","暂无每日用量"))
  return area
}
function details(r,history){
  const box=el("section","or-info"),chart=el("div","or-loading","正在获取运行状态和用量…")
  box.append(performanceGrid(r),el("small","or-note","延迟与吞吐量为近 30 分钟 P50"),chart)
  async function update(){
    try{
      const data=await history()
      if(!chart.isConnected)return
      chart.replaceWith(charts(r,data))
    }catch(e){
      chart.replaceChildren(el("span","",e.message||"暂无统计"),btn("重试",()=>{
        chart.textContent="正在获取统计…";update()
      }))
      if(known(r.summary?.totalTokens))chart.prepend(heading("已处理 Token",tokenYi(r.summary.totalTokens)))
    }
  }
  update()
  const s=r.summary
  const group=(title,items)=>{
    const grid=el("div","or-grid")
    for(const [key,value] of items)grid.append(cell(key,value))
    box.append(heading(title),grid)
  }
  group("定价 · 美元 / 百万 Token",[
    ["输入",price(r.pricing.prompt)],["输出",price(r.pricing.completion)],
    ["缓存读取",price(r.pricing.input_cache_read)],["缓存写入",price(r.pricing.input_cache_write)],
    ...(r.pricing.request?[["单次请求",price(r.pricing.request,1)]]:[]),
    ...(s?[["实际输入",price(s.effectiveInputPrice,1)],["实际输出",price(s.effectiveOutputPrice,1)],
      ["缓存命中",known(s.cacheHitRate)?pct(100*s.cacheHitRate):"—"]]:[])])
  const prov=r.provider||{},dcs=prov.datacenters||[]
  const place=prov.headquarters||dcs[0]||""
  group("端点规格",[...(place?[["集群信息",place]]:[]),["标识",r.tag],["精度",precision(r)],["上下文",r.context_length?num(r.context_length):"—"],
    ["最大输出",r.max_completion_tokens?num(r.max_completion_tokens):"—"]])
  group("可用率",[["5 分钟",rate(r.uptime_last_5m)],["30 分钟",rate(r.uptime_last_30m)],["24 小时",rate(r.uptime_last_1d)]])
  if(r.supported_parameters?.length){
    const params=el("div","or-params")
    for(const p of r.supported_parameters)params.append(el("span","",p))
    box.append(heading("支持的参数"),params)
  }
  return box
}
let active
export const routeBack=()=>active?.back()??false
export function closeRoutes(owner){
  if(!active||owner&&owner!==active.owner)return false
  active.close()
  return true
}
export function showRoutes({owner,load,save,page,history,current,mobile=false}){
  closeRoutes()
  const dialog=el("dialog","or-panel"+(mobile?" or-mobile":""))
  const head=el("div","or-head"),title=el("div"),sub=el("small","","正在从电脑获取端点…")
  title.append(el("strong","","OpenRouter 供应商"),sub)
  const refresh=btn("",()=>fetchList(true),"or-refresh","刷新")
  refresh.innerHTML='<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M20 8a8.5 8.5 0 1 0 .3 7M20 2.8V8h-5.2"/></svg>'
  const site=mobile?null:btn("官网 ↗",async()=>{
    try{await page(data)}catch(e){error(e)}
  })
  let closing=false
  function exit(node,done){
    node.classList.add("out")
    let timer
    const finish=e=>{
      if(e&&(e.target!==node||e.pseudoElement))return
      clearTimeout(timer)
      node.removeEventListener("animationend",finish)
      done()
    }
    node.addEventListener("animationend",finish)
    timer=setTimeout(finish,240)
  }
  const close=()=>{
    if(closing)return
    closing=true
    document.removeEventListener("keydown",key,true)
    window.removeEventListener("rx-router-version",checkVersion)
    window.removeEventListener("rx-router",sync)
    exit(dialog,()=>{dialog.close();dialog.remove()})
    if(active?.close===close)active=null
  }
  function back(){
    const layer=dialog.querySelector(".or-sheet")
    if(layer)closeDetails(layer);else close()
    return true
  }
  const key=e=>{
    if(e.key!=="Escape")return
    e.preventDefault();e.stopPropagation()
    back()
  }
  dialog.oncancel=e=>{e.preventDefault();back()}
  head.append(title,...(site?[site]:[]),refresh,btn("×",close,"or-close","关闭"))
  const tools=el("div","or-tools"),query=el("input")
  query.placeholder="搜索供应商或精度"
  query.setAttribute("aria-label",query.placeholder)
  query.type="search"
  const sorts=[["默认顺序"],["输入价 ↑","prompt"],["输出价 ↑","completion"],["缓存读 ↑","input_cache_read"],["缓存写 ↑","input_cache_write"],["可用率 ↓","uptime"],["延迟 ↑","latency"],["吞吐量 ↓","speed"]]
  let sortIndex=0
  const sort=btn(sorts[0][0],openSort,"or-sort","列表排序")
  sort.setAttribute("aria-haspopup","menu")
  sort.setAttribute("aria-expanded","false")
  function openSort(){
    const layer=el("div","or-sheet or-sort-layer"),menu=el("div","or-sheet-box or-menu")
    menu.setAttribute("role","menu")
    menu.setAttribute("aria-label","列表排序")
    sort.setAttribute("aria-expanded","true")
    const bar=el("div","or-sheet-head")
    bar.append(el("strong","","列表排序"),btn("×",()=>closeDetails(layer),"or-close","关闭排序"))
    menu.append(bar)
    const choices=el("div","or-options")
    sorts.forEach(([title],i)=>{
      const row=btn(title,()=>{
        sortIndex=i;sort.textContent=title
        draw();list.scrollTop=0;closeDetails(layer)
      })
      row.setAttribute("role","menuitemradio")
      row.setAttribute("aria-checked",String(i===sortIndex))
      choices.append(row)
    })
    menu.append(choices);layer.append(menu)
    layer.onclick=e=>{if(e.target===layer)closeDetails(layer)}
    layer.onkeydown=e=>{
      if(!["ArrowDown","ArrowUp"].includes(e.key))return
      e.preventDefault();e.stopPropagation()
      const i=Array.from(choices.children).indexOf(document.activeElement)
      choices.children[(i+sorts.length+(e.key==="ArrowDown"?1:-1))%sorts.length].focus()
    }
    openLayer(layer,choices.children[sortIndex])
  }
  tools.append(query,sort)
  const selected=el("div","or-selected"),list=el("div","or-list"),foot=el("footer"),message=el("div","or-message")
  const cache=new Map()
  let data,order=[],busy=false,dirty=false
  async function commit(scope){
    if(!save||!data||busy)return
    lock(true)
    try{await save(data.version,order,scope);close()}catch(e){error(e)}finally{lock(false)}
  }
  const local=btn("应用当前会话",()=>commit("session"),"or-local","仅应用于当前会话")
  const apply=btn("应用全局",()=>commit("model"),"or-apply","应用到此模型的所有会话")
  foot.append(message,local,apply)
  dialog.append(head,tools,selected,list,foot)
  document.body.append(dialog)
  active={owner,close,back}
  dialog.addEventListener("click",e=>{
    if(e.target===dialog){
      const b=dialog.getBoundingClientRect()
      if(e.clientX<b.left||e.clientX>b.right||e.clientY<b.top||e.clientY>b.bottom)close()
    }
  })
  document.addEventListener("keydown",key,true)
  window.addEventListener("rx-router",sync)
  window.addEventListener("rx-router-version",checkVersion)
  dialog.setAttribute("aria-label","OpenRouter 供应商")
  dialog.showModal()
  function lock(v){
    busy=v;if(site)site.disabled=!data||v||!save&&mobile
    apply.disabled=v||!save||!data
    local.disabled=apply.disabled||!data?.scope
    local.title=data&&!data.scope?"需先更新电脑端":"仅应用于当前会话"
    refresh.disabled=query.disabled=sort.disabled=v
    list.inert=selected.inert=v
  }
  function error(e){message.textContent=e.message||String(e);message.classList.add("or-error")}
  function checkVersion(e){
    if(!data||busy||e.detail===data.version)return
    if(dirty)error(Error("路由有更新，请刷新后重选"))
    else fetchList(false)
  }
  function sync(e){
    const other=e.detail?.catalog,same=e.detail?.port===owner
    if(!data||busy||!other||data.version===other.version)return
    if(!same&&(data.model!==other.model||data.modelVersion===other.modelVersion))return
    if(dirty)error(Error("路由已在另一端更新，请刷新后重选"))
    else if(same)accept(other)
    else fetchList(false)
  }
  function accept(result){
    if(!dialog.isConnected||closing)return
    cache.clear()
    const layer=dialog.querySelector(".or-sheet")
    if(layer)closeDetails(layer)
    data={...result,rows:result.rows||[]}
    order=[...(data.order||[])]
    dirty=false
    sub.textContent=data.model+(data.scope==="session"?" · 仅本会话":"")+(current?" · 当前 "+current:"")+" · "+new Date(data.at).toLocaleTimeString()
    render()
  }
  async function fetchList(force){
    lock(true);message.textContent="查询中…"
    try{accept(await load(force))}catch(e){error(e);if(!data)sub.textContent="暂时无法载入"}finally{lock(false)}
  }
  function render(){
    if(!data)return
    message.classList.remove("or-error")
    message.textContent=save?"":"只读 · 需要电脑授权对话权限"
    selected.replaceChildren()
    const auto=btn("Auto",()=>{order=[];dirty=true;render()},order.length?"":"or-on")
    auto.disabled=!save
    auto.setAttribute("aria-pressed",String(!order.length))
    selected.append(auto)
    order.forEach((tag,i)=>{
      const chip=el("div","or-chip")
      chip.append(el("span","",(i+1)+"  "+tag))
      const move=delta=>{
        const to=i+delta
        order.splice(to,0,...order.splice(i,1));dirty=true;render()
      }
      if(save&&i>0)chip.append(btn("↑",()=>move(-1),"","提高优先级"))
      if(save&&i+1<order.length)chip.append(btn("↓",()=>move(1),"","降低优先级"))
      if(save)chip.append(btn("×",()=>toggle(tag),"","移除 "+tag))
      selected.append(chip)
    })
    draw()
  }
  function toggle(tag){
    if(!save||busy)return
    if(order.includes(tag))order=order.filter(v=>v!==tag)
    else order.push(tag)
    dirty=true;render()
  }
  function draw(){
    const y=list.scrollTop
    const unit=el("div","or-unit","美元 / 百万 Token · — 表示暂无报价或数据")
    list.replaceChildren(unit)
    if(!data)return
    const q=query.value.trim().toLowerCase()
    const rows=data.rows.filter(r=>(r.provider_name+" "+r.tag+" "+precision(r)).toLowerCase().includes(q))
    const field=sorts[sortIndex]?.[1]
    if(field){
      const value=r=>{
        const x=field==="uptime"?recent(r):field==="latency"?r.latency_last_30m?.p50:field==="speed"?r.throughput_last_30m?.p50:r.pricing[field]
        return known(x)?(field==="uptime"||field==="speed"?-x:Number(x)):Infinity
      }
      rows.sort((a,b)=>value(a)-value(b))
    }
    if(!rows.length)list.append(el("div","or-unit",data.rows.length?"没有匹配的端点":"暂无网络数据，可切回 Auto 或刷新重试"))
    for(const [index,r] of rows.entries()){
      const tag=r.tag,idx=order.indexOf(tag)
      const box=el("section","or-row"+(idx>=0?" or-chosen":""))
      const line=el("div","or-line")
      const pick=el("div","or-pick")
      const name=el("div","or-title")
      name.append(el("b","or-name",r.provider_name||r.tag),el("small","or-precision",precision(r)))
      if(r.pricing.discount>0&&r.pricing.discount<=1)name.append(el("small","or-off","−"+pct(r.pricing.discount*100)))
      const chips=badges(r)
      const label=el("div"),slug=el("small","or-slug",tag)
      if(chips.childNodes.length){
        const row=el("div","or-slugrow")
        row.append(slug,chips)
        label.append(name,row)
      }else label.append(name,slug)
      pick.append(el("span","or-index",index+1),logo(r),label)
      const add=btn("",()=>toggle(tag),"or-add")
      const path=idx>=0?"M4.5 12.5 10 18 20 6.5":"M12 5v14M5 12h14"
      add.innerHTML='<svg viewBox="0 0 24 24" aria-hidden="true"><path d="'+path+'"/></svg>'
      add.setAttribute("aria-pressed",String(idx>=0))
      add.disabled=!save
      add.setAttribute("aria-label",(idx>=0?"移除 ":"添加 ")+tag)
      const show=btn("详情",()=>showDetails(r),"or-detail","查看 "+tag+" 详情")
      box.onclick=e=>{
        if(!e.target.closest("button")&&!window.getSelection()?.toString())show.click()
      }
      line.append(pick,show,add)
      const prices=el("div","or-prices")
      prices.append(cell("输入",price(r.pricing.prompt)),cell("输出",price(r.pricing.completion)),cell("缓存读取",price(r.pricing.input_cache_read)))
      box.append(line,prices,performanceGrid(r))
      list.append(box)
    }
    list.scrollTop=y
  }
  function showDetails(r){
    const layer=el("div","or-sheet")
    const panel=el("div","or-sheet-box")
    const bar=el("div","or-sheet-head")
    bar.append(logo(r),el("strong","",(r.provider_name||r.tag)+" · 详情"))
    bar.append(btn("×",()=>closeDetails(layer),"or-close","关闭"))
    const body=el("div","or-sheet-body")
    const version=data.version
    body.append(details(r,async()=>{
      if(cache.has(r.tag))return cache.get(r.tag)
      const detail=await history(version,r.tag)
      if(!detail?.hours?.length&&!detail?.volumes?.length)throw Error("暂无图表数据，请确认 PC 已更新")
      if(data.version===version)cache.set(r.tag,detail)
      return detail
    }))
    panel.append(bar,body)
    layer.append(panel)
    layer.onclick=e=>{if(e.target===layer)closeDetails(layer)}
    openLayer(layer,bar.querySelector("button"))
  }
  function openLayer(layer,focus){
    layer.restore=document.activeElement
    for(const item of dialog.children)item.inert=true
    dialog.append(layer)
    focus.focus({preventScroll:true})
  }
  function closeDetails(layer){
    if(!layer.isConnected||layer.classList.contains("out"))return
    exit(layer,()=>{
      layer.remove()
      for(const item of dialog.children)item.inert=false
      sort.setAttribute("aria-expanded","false")
      if(!closing)layer.restore?.focus({preventScroll:true})
    })
  }
  query.oninput=()=>{draw();list.scrollTop=0}
  fetchList(false)
}

