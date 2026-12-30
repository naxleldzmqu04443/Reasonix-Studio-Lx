export interface RouterCatalog {
  version: string;
  modelVersion?: string;
  scope?: "model" | "session";
  model: string;
  order: string[] | null;
  at: number;
  rows: Array<{tag:string; provider_name:string; quantization:string}>;
}
export function showRoutes(options:{
  current?: string;
  owner: object;
  load: (refresh:boolean)=>Promise<RouterCatalog>;
  history?: (version:string, tag:string)=>Promise<unknown>;
  save?: (version:string, order:string[], scope:"model"|"session")=>Promise<RouterCatalog>;
  page: (catalog:RouterCatalog)=>Promise<unknown>;
  mobile?: boolean;
}):void;
export function closeRoutes(owner?:object):boolean;
