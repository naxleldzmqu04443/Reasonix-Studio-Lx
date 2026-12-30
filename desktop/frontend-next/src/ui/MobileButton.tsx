import {t} from "../i18n";
import {useEffect,useMemo,useState} from "react";
import {createPortal} from "react-dom";
import "./mobile.css";

const ANY_IPV4 = "0.0.0.0";

export function MobileButton({open,show}:{open:boolean;show:(next:boolean)=>void}){
  const b=window.companion;
  const [state,set]=useState<any>({});
  const [cfg,edit]=useState({host:ANY_IPV4,pairHost:"",port:7459});
  const [remote,tab]=useState(false);
  const [address,setAddress]=useState("");
  const [account,setAccount]=useState("");
  const [password,setPassword]=useState("");
  const [localLogin,localMode]=useState(false);
  const [localUser,setLocalUser]=useState("");
  const [localPass,setLocalPass]=useState("");
  const [confirm,ask]=useState("");
  const [token,setToken]=useState("");
  const [bound,setBound]=useState(false);

  const [visible,reveal]=useState(false);
  const [busy,wait]=useState(false);
  const [error,fail]=useState("");
  useEffect(()=>{if(!open){reveal(false);ask("");}else if(state.enabled){tab(!!state.remote);fail("");}},[open]);
  useEffect(()=>{
    if(state.enabled){
      tab(!!state.remote);
      if(state.remote){setAccount(state.account||"");}
      else {localMode(!!state.account);setLocalUser(state.account||"");edit({host:state.host,pairHost:state.pairHost,port:state.port});}
    }
  },[state.enabled,state.remote]);

  useEffect(()=>{
    if(!b)return;
    void b.invoke("status").then(set);
    return b.listen("status",set);
  },[b]);
  const here=state.enabled&&!!state.remote===remote;
  const login=remote||localLogin;
  const user=remote?account:localUser,pass=remote?password:localPass;
  const changeUser=remote?setAccount:setLocalUser,changePass=remote?setPassword:setLocalPass;
  // Only a complete login can identify a saved token. Until then use the
  // same draft, even as the user types. Never blank the field during lookup.
  const lookup=!here&&!!user.trim()&&pass.length>=10&&(!remote||!!address.trim());
  const lookupAddress=lookup&&remote?address.trim():"";
  const lookupUser=lookup?user.trim():"";
  const lookupPass=lookup?pass:"";
  const credentialRequest=useMemo(()=>({
    remote,address:lookupAddress,account:lookupUser,password:lookupPass,
  }),[remote,lookupAddress,lookupUser,lookupPass,here,state.account]);
  const [resolved,resolve]=useState<typeof credentialRequest|null>(null);
  const ready=!!token&&resolved===credentialRequest;
  useEffect(()=>{
    if(!open||!b||!login||state.restoring)return;
    let stale=false;
    fail("");ask("");
    const timer=setTimeout(()=>{
      b.invoke("credentials",credentialRequest).then(data=>{
        if(stale)return;
        setToken(data.token);setBound(data.bound);resolve(credentialRequest);
        if(here&&data.password)changePass(data.password);
        if(here&&remote&&data.address)setAddress(data.address);
      }).catch(e=>{if(!stale){resolve(null);fail(String(e).replace(/^.*Error: /,""));}});
    },lookup?200:0);
    return ()=>{stale=true;clearTimeout(timer);};
  },[open,b,here,remote,login,credentialRequest,lookup,state.restoring]);
  useEffect(()=>{
    setToken("");resolve(null);reveal(false);
  },[open,remote,login]);
  if(!b)return null;
  const addresses: string[] = state.addresses ?? [];
  const host = state.enabled&&!state.remote ? state.host : cfg.host;
  const pairHost = state.enabled&&!state.remote ? state.pairHost : host === ANY_IPV4
    ? (addresses.includes(cfg.pairHost) ? cfg.pairHost : addresses[0] ?? "") : host;
  const run=async(fn:()=>Promise<void>)=>{
    wait(true);fail("");
    try{await fn();}
    catch(err){fail(String(err).replace(/^.*Error: /,""));}
    finally{wait(false);}
  };
  const random=(n:number)=>Array.from(crypto.getRandomValues(new Uint8Array(n)),x=>x.toString(16).padStart(2,"0")).join("");
  const copy=(text:string)=>void navigator.clipboard.writeText(text).then(()=>fail(t("已复制"))).catch(()=>fail(t("复制失败")));
  const rotate=()=>run(async()=>{
    const data=await b.invoke("credentials",{...credentialRequest,rotate:true});
    setToken(data.token);setBound(data.bound);ask("");
    if(here)set(await b.invoke("status"));
  });
  const eye=(on:boolean,fn:(value:boolean)=>void,label:string)=><button type="button" aria-label={label} aria-pressed={on} onClick={()=>fn(!on)}>
    <svg viewBox="0 0 24 24"><path d="M2 12s3.6-7 10-7 10 7 10 7-3.6 7-10 7-10-7-10-7Z"/><circle cx="12" cy="12" r="3"/>{on&&<path d="M3 3l18 18"/>}</svg>
  </button>;
  const toggle=()=>run(async()=>{
    if(state.enabled&&!here&&confirm!=="switch"){ask("switch");return;}
    ask("");
    if(here){set(await b.invoke("stop"));return;}
    const auth=login?{account:user.trim(),password:pass,expectedToken:token}:{};
    set(await b.invoke("start",remote?{remote,address:address.trim(),...auth}:{...cfg,host,pairHost,...auth}));
    reveal(false);
  });
  const status=state.enabled&&!here?(state.remote?t("远程访问"):t("本地连接"))+" · "+(state.connected?t("● 已连接"):t("等待重连")):state.remote&&!state.online?t("服务器重连中"):state.connected?(state.remote?state.count+" "+t("人在线"):t("● 已连接")):state.paired?t("等待重连"):state.enabled?t("等待配对"):t("未开启");
  const disabled=busy||state.restoring||(!here&&((remote?!address.trim():!pairHost)||(login&&(!user.trim()||!pass||!ready))));
  return <>
    <button aria-haspopup="dialog" aria-expanded={open} aria-label={t("移动工作台")} data-tip={t("移动工作台")} className={state.connected?"rx-linked":state.enabled?"rx-listening":"rx-off"}
      onClick={()=>{void b.invoke("status").then(set);show(!open);}}>
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <rect x="3.75" y="1.5" width="8.5" height="13" rx="1.8"/>
        <path d="M7 12h2"/>
      </svg>
    </button>
    {open&&createPortal(<div className="rx-back" onClick={()=>show(false)} onKeyDown={e=>{if(e.key==="Escape")show(false);e.stopPropagation();}}>
      <section role="dialog" aria-modal="true" aria-label={t("移动工作台")} onClick={e=>e.stopPropagation()}>
        <header><b>{t("移动工作台")}</b><span>{status}</span>
          <button autoFocus className="rx-close" aria-label={t("关闭")} onClick={()=>show(false)}>
            <svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
              <path d="M4 4l8 8M12 4l-8 8" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round"/>
            </svg>
          </button></header>
        <nav className="rx-tabs" aria-label={t("连接方式")}>
          {[false,true].map((value,i)=><button key={i} disabled={busy} aria-pressed={remote===value}
            onClick={()=>{tab(value);ask("");fail("");reveal(false);}}>{value?t("远程访问"):t("本地连接")}</button>)}
        </nav>
        <fieldset disabled={busy||(!remote&&here)||!!confirm}>
        {remote?<label>{t("服务器地址")}
          <textarea className="rx-address" rows={1} readOnly={here} aria-label={t("服务器地址")}
            autoComplete="off" autoCapitalize="off" spellCheck={false} placeholder="rxs://…"
            value={address} onChange={e=>{setAddress(e.target.value.replace(/\s/g,""));fail("");ask("");}}/>
        </label>:<>
          <label>{t("监听地址")}<select value={host} onChange={e=>edit({...cfg,host:e.target.value})}>
            <option value={ANY_IPV4}>{ANY_IPV4}</option>
            {addresses.map(ip=><option key={ip}>{ip}</option>)}</select></label>
          {host===ANY_IPV4&&<label>{t("配对地址")}<select value={pairHost} onChange={e=>edit({...cfg,pairHost:e.target.value})}>
            {addresses.map(ip=><option key={ip}>{ip}</option>)}</select></label>}
          <label>{t("端口")}<input type="number" value={cfg.port} onChange={e=>edit({...cfg,port:Number(e.target.value)})}/></label>
          <label>{t("登录方式")}<select value={login?"user":"quick"} onChange={e=>localMode(e.target.value==="user")}>
            <option value="quick">{t("一次性配对")}</option><option value="user">{t("账号访问")}</option></select></label>
        </>}
        </fieldset>
        {login&&<fieldset disabled={busy||!!confirm} className="rx-credentials">
          <label>{t("访问令牌")}<span className="rx-secret rx-token">
            <textarea aria-label={t("访问令牌")} rows={1} readOnly value={token} spellCheck={false}/>
            <button title={t("复制访问令牌")} aria-label={t("复制访问令牌")} disabled={!ready} onClick={()=>copy(token)}>
              <svg viewBox="0 0 24 24"><rect x="8" y="8" width="12" height="13" rx="2"/><path d="M15 5V4a1 1 0 0 0-1-1H5a2 2 0 0 0-2 2v10a1 1 0 0 0 1 1h1"/></svg>
            </button>
            <button title={t("刷新访问令牌")} aria-label={t("刷新访问令牌")} disabled={!ready} onClick={()=>bound?ask("refresh"):rotate()}>
              <svg viewBox="0 0 24 24"><path d="M20 5v6h-6M4 19v-6h6M20 11a8 8 0 0 0-15-3m-1 5a8 8 0 0 0 15 3"/></svg>
            </button>
          </span></label>
          <label>{t("访问账号")}<input autoComplete="off" readOnly={here} maxLength={64} value={here?state.account:user} onChange={e=>{changeUser(e.target.value);fail("");}}/></label>
          <label>{t("访问密码")}<span className="rx-secret">
            <input autoComplete="new-password" readOnly={here} type={visible?"text":"password"} maxLength={128} placeholder={t("至少 10 位")} value={pass} onChange={e=>{changePass(e.target.value);fail("");}}/>
            {eye(visible,reveal,visible?t("隐藏密码"):t("显示密码"))}
          </span></label>
          {!here&&<div className="rx-verified"><button onClick={()=>{changeUser("rx_"+random(5));changePass(random(12));}}>{t("自动生成账号密码")}</button></div>}
        </fieldset>}
        {login&&!here&&<p>{t("访问令牌长期有效，手动刷新后旧令牌失效。")}</p>}
        {login&&here&&<div className="rx-actions">
          <button onClick={()=>copy(state.loginAddress)}>{t("复制登录地址")}</button>
          {pass&&<button onClick={()=>copy(pass)}>{t("复制密码")}</button>}
        </div>}
        {confirm&&<div className="rx-confirm"><p>{confirm==="refresh"?t("刷新后旧二维码和令牌失效，所有设备需重新登录。"):t("开启此通道会断开当前通道，继续吗？")}</p>
          <button disabled={busy} onClick={()=>ask("")}>{t("取消")}</button>
          <button disabled={busy} onClick={confirm==="refresh"?rotate:toggle}>{t("确认")}</button></div>}
        {here&&state.qr&&<article><img alt={t("配对二维码")} src={state.qr}/>
          <p>{login?t("扫码即可登录，请妥善保管二维码和邀请链接。"):t("打开 MobileReasonix 扫码，五分钟内有效")}</p>
          <button onClick={()=>copy(state.code)}>{login?t("复制邀请链接"):t("复制一次性配对串")}</button></article>}
        {here&&state.paired&&state.device&&<p>{t("已配对")} · {state.device}</p>}
        {here&&!login&&!state.paired&&!state.qr&&<p>{t("二维码已过期，关闭后重新开启即可刷新。")}</p>}
        {(error||state.startupError)&&<p role="alert">{error||state.startupError}</p>}
          <button disabled={disabled||!!confirm} className="rx-toggle" onClick={toggle}>{busy?t("处理中…"):here?t("关闭服务并撤销配对"):remote?t("开启远程访问"):t("开启并生成二维码")}</button>
      </section>
    </div>,document.body)}
  </>;
}
