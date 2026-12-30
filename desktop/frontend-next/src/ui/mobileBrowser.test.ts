import {it,expect,vi} from "vitest";
import {mirrorOptions,captureSize,browserCommand,webAddress,preferCodec} from "./mobileBrowser";
import type {AgentPort,BrowserTab} from "../port/port";

it("defaults to 500 kbps and silent playback and bounds incoming settings",()=>{
 expect(mirrorOptions({kbps:999999,height:10000,codec:"BAD",fps:100})).toEqual({kbps:500,audio:false,height:0,codec:"auto",fps:18});
 expect(mirrorOptions({kbps:6500,audio:true,height:1440,fps:30,codec:"vp9"})).toEqual({kbps:6500,audio:true,height:1440,fps:30,codec:"VP9"});
 expect(mirrorOptions({audio:"true",kbps:300})).toMatchObject({audio:false,kbps:300});
 expect(captureSize(3840,2160,720)).toEqual({maxWidth:1280,maxHeight:720});
 expect(captureSize(2160,3840,1080)).toEqual({maxWidth:1080,maxHeight:1920});
 expect(captureSize(800,600,-1)).toEqual({maxWidth:800,maxHeight:600});
 expect(captureSize(1920,1080,0)).toEqual({maxWidth:1600,maxHeight:900});
});
it("prefers matching profiles without losing alternatives",()=>{
 const list=["VP8","H264","H264","rtx"].map(codec=>({mimeType:"video/"+codec}));
 vi.stubGlobal("RTCRtpSender",{getCapabilities:()=>({codecs:list})});
 const setCodecPreferences=vi.fn();
 preferCodec({setCodecPreferences} as unknown as RTCRtpTransceiver,"H264");
 expect(setCodecPreferences).toHaveBeenCalledWith([list[1],list[2],list[0],list[3]]);
 vi.unstubAllGlobals();
});
it("accepts ordinary URLs, blocks active and file schemes",()=>{
 expect(webAddress("baidu.com")).toBe("https://baidu.com/");
 expect(webAddress("127.0.0.1:7459")).toBe("http://127.0.0.1:7459/");
 for(const address of ["file:///tmp/test","javascript:alert(1)","data:text/html,x","chrome://settings","https://user:pass@host/"])expect(()=>webAddress(address)).toThrow();
});
it("opens a first page, navigates the selected tab and rejects stale IDs",async()=>{
 const bridge={activate:vi.fn(),back:vi.fn(),forward:vi.fn(),reload:vi.fn()};
 vi.stubGlobal("window",{reasonixElectron:{browser:bridge}});
 const tab={id:"1",target:"t"} as BrowserTab;
 const port={browserOpen:vi.fn(async()=>tab),browserClose:vi.fn(),browserActivate:vi.fn(async()=>tab),browserInput:vi.fn()} as unknown as AgentPort;
 await browserCommand(port,[],"open","","example.org");
 expect(port.browserOpen).toHaveBeenCalledWith("https://example.org/","",true);
 for(const op of ["open","back","forward","reload","reset_viewport","activate","close","new"])await browserCommand(port,[tab],op,"1","example.org");
 expect(port.browserOpen).toHaveBeenCalledWith("https://example.org/","1",false);
 expect(port.browserOpen).toHaveBeenCalledWith("about:blank","",true);
 expect(port.browserClose).toHaveBeenCalledWith("1");
 expect(port.browserInput).toHaveBeenCalledWith({tab:"1",action:"reset_viewport"});
 for(const op of ["back","forward","reload"] as const)expect(bridge[op]).toHaveBeenCalledWith("t");
 await expect(browserCommand(port,[tab],"reload","2","")).rejects.toThrow();
 vi.unstubAllGlobals();
});
