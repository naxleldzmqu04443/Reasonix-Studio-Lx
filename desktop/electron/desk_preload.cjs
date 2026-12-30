const {contextBridge,ipcRenderer}=require("electron");
contextBridge.exposeInMainWorld("share",{
  send:(cmd,value)=>ipcRenderer.send("desk:control",cmd,value),
  on:(name,receive)=>ipcRenderer.on("desk:"+name,(_,data)=>receive(data))
});