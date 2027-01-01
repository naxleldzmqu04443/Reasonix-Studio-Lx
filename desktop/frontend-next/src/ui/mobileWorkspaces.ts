import { useEffect, useRef } from "react";
import type { HubPort, RuntimeView, TreeWorkspace } from "../port/hub";
import { reason } from "../i18n/kernel";
import { draftRuntimesForWorkspace } from "./Workspaces";

type WindowState = {
  hub: HubPort; active: string; tree: TreeWorkspace[]; runtimes: RuntimeView[];
  liveIds?(ids:string[]):string[];
  reloadPanes(): Promise<void>;
  reloadTree(): Promise<void>;
  unfold(root: string): void;
};
type Request = { action: string; runtime?: string; root?: string; path?: string; title?: string;
  updatedAt?: number; runtimeId?: string; query?: string; content?: boolean; caseSensitive?: boolean; searchId?: number };

const actions = new Set(["sessions", "searchSessions", "openSession", "deleteSession", "renameSession", "newSession", "addWorkspace", "closeTab"]);
export const isWorkspaceAction = (action: string) => actions.has(action);

export function workspaceSnapshot(state: WindowState, tree = state.tree, searching = false) {
  const {active, runtimes, hub} = state;
  const activePath = runtimes.find(r => r.id === active)?.sessionPath || "";
  const workspaces = tree.map(w => {
    const drafts = searching ? [] : draftRuntimesForWorkspace(w.root, runtimes, w.sessions);
    return {
      root: w.root, name: w.name, missing: w.missing, isolated: w.isolated,
      sessions: [
        ...drafts.map(r => ({runtimeId:r.id, path:"", title:"新会话", draft:true, active:r.id===active})),
        ...w.sessions.map(s => ({path:s.path, title:s.title || s.name, turns:s.turns ?? 0, runtimeId:s.runtimeId,
          updatedAt:s.updatedAt, active:s.runtimeId ? s.runtimeId===active : !!activePath && s.path===activePath})),
      ],
    };
  });
  return {kind:"sessions", workspaceActions:true, workspaces, active:activePath, activeRuntime:active,
    paneCount:runtimes.length, maxPanes:hub.maxPanes()};
}

export async function openMobileSession(state: WindowState, data: Request) {
  const w = state.tree.find(w => data.root ? w.root === data.root :
    data.action === "openSession" && !!data.path && w.sessions.some(s => s.path===data.path));
  if (!w) throw Error("工作区列表已变化，请重新选择");
  const open=async(sessionPath?:string)=>{
    const rt=await state.hub.open({root:w.root,sessionPath});
    await state.reloadPanes();
    return {select:rt.id};
  };
  if (data.action==="openSession") {
    if (!data.path) {
      const draft = draftRuntimesForWorkspace(w.root,state.runtimes,w.sessions).find(r=>r.id===data.runtimeId);
      if (!draft) throw Error("会话已变化，请重新选择");
      return {select:draft.id};
    }
    const session = w.sessions.find(s=>s.path===data.path);
    if (!session) throw Error("会话不存在，请刷新后重试");
    if (session.runtimeId) return {select:session.runtimeId};
    if (w.missing) throw Error("工作区目录不存在");
    return open(session.path);
  }
  if (w.missing) throw Error("工作区目录不存在");
  const draft = draftRuntimesForWorkspace(w.root,state.runtimes,w.sessions)[0];
  if (draft) return {select:draft.id};
  if (state.runtimes.length >= state.hub.maxPanes()) throw Error("已达会话上限，请先在 PC 关闭一个标签页");
  return open();
}

// Session selection belongs to the window. A command must survive the old
// pane losing focus, and the workspace list must work even with no open panes.
export function useMobileWorkspaces(state: WindowState) {
  const latest = useRef(state);
  latest.current = state;
  const refresh = useRef<() => void>(()=>{});
  useEffect(()=>{
    const bridge = window.companion;
    if (!bridge) return;
    let epoch: string|null=null, previous="", busy=false;
    const publish=(patch:unknown)=>bridge.invoke("publish",{epoch,patch});
    const sync=()=>{
      if(!epoch)return;
      const view=workspaceSnapshot(latest.current);
      const json=JSON.stringify(view);
      if(json!==previous){previous=json;void publish(view);}
    };
    refresh.current=sync;
    const offSync=bridge.listen("sync",key=>{epoch=key;previous="";sync();});
    const run=async(data:Request,key:string)=>{
      const current=latest.current, {hub}=current;
      if(data.action==="sessions")return workspaceSnapshot(current);
      if(data.action==="searchSessions"){
        const req={query:String(data.query??""),caseSensitive:!!data.caseSensitive,content:!!data.content};
        const q=req.caseSensitive?req.query:req.query.toLowerCase();
        const result=hub.searchSessions ? await hub.searchSessions(req,progress=>{
          if(epoch===key)void publish({kind:"searchProgress",searchId:data.searchId,progress});
        }) : current.tree.map(w=>({...w,sessions:w.sessions.filter(s=>{
          const title=s.title||s.name||"";
          return (req.caseSensitive?title:title.toLowerCase()).includes(q);
        })})).filter(w=>w.sessions.length);
        return workspaceSnapshot(latest.current,result,true);
      }
      if (busy) throw Error("正在处理上一个工作区操作");
      busy=true;
      try {
        if(data.action==="deleteSession"){
          const w=current.tree.find(w=>w.root===data.root);
          if(!w||epoch!==key)throw Error("工作区已变化");
          const session=data.path?w.sessions.find(s=>s.path===data.path):undefined;
          const rt=session?current.runtimes.find(r=>r.sessionPath===session.path||r.id===session.runtimeId):
            draftRuntimesForWorkspace(w.root,current.runtimes,w.sessions).find(r=>r.id===data.runtimeId);
          if(data.path?(!session||session.updatedAt!==data.updatedAt):(!rt||rt.sessionPath))throw Error("会话已变化，请刷新后重试");
          const id=rt?.id||session?.runtimeId;
          if(id&&current.liveIds?.([id]).length)throw Error("请先停止正在运行的任务");
          try{
            if(id)await hub.close(id);
            if(session)await hub.removeSession(session.path);
          }finally{await current.reloadPanes();}
          return {ok:true};
        }
        if(data.action==="closeTab"){
          const id=String(data.runtimeId??"");
          if(!current.runtimes.some(r=>r.id===id))throw Error("这条会话已在电脑上关闭");
          await hub.close(id);
          await current.reloadPanes();
          return {ok:true};
        }
        if(data.action==="renameSession"){
          const w=current.tree.find(w=>w.root===data.root);
          if(!w||epoch!==key)throw Error("工作区已变化");
          const session=data.path?w.sessions.find(s=>s.path===data.path):undefined;
          if(!session)throw Error("会话已变化，请刷新后重试");
          const title=String(data.title??"").trim();
          if(!title)throw Error("标题不能为空");
          await hub.renameSession(session.path, title);
          await current.reloadTree();
          return {ok:true};
        }
        if(data.action==="addWorkspace"){
          if(!data.path||epoch!==key)throw Error("请重新选择工作区");
          const path=data.path;
          const added=await hub.addWorkspace(path);
          current.unfold(added.root);
          await current.reloadTree();
          return {root:added.root,name:added.name};
        }
        return await openMobileSession(current,data);
      } finally {busy=false;}
    };
    const offCommand=bridge.listen("command",async({epoch:key,id,data})=>{
      if(!epoch||key!==epoch||!isWorkspaceAction(data.action))return;
      try{await bridge.invoke("reply",{id,value:await run(data,key)});}
      catch(e){await bridge.invoke("reply",{id,error:reason(e)});}
    });
    return ()=>{epoch=null;refresh.current=()=>{};offCommand();offSync();};
  },[]);
  useEffect(()=>refresh.current(),[state.tree,state.runtimes,state.active]);
}
