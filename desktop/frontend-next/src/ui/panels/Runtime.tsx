import { useEffect } from "react";
import type { AgentPort, ContextBreakdown } from "../../port/port";
import { showRoutes, closeRoutes } from "./routerPanel";
import { providerIcon } from "./providerIcon";
import { t } from "../../i18n";

export function runtimeClock(milliseconds: number): string {
  const total = Math.max(0, Math.floor(milliseconds / 1000));
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const seconds = total % 60;
  return [hours, minutes, seconds].map((part) => String(part).padStart(2, "0")).join(":");
}

export function Runtime({ port, enabled, upstream, hint, milliseconds, requests }: { port: AgentPort; enabled?: boolean; upstream?: string; hint?: ContextBreakdown["routeHint"]; milliseconds: number; requests: number }) {
  const display = upstream || hint?.name;
  const icon = providerIcon(display);
  useEffect(() => () => { closeRoutes(port); }, [port, enabled]);
  const active = enabled && !!port.routerList;
  const show = () => showRoutes({
    owner: port, current: upstream,
    history: (version,tag) => port.routerHistory!(version,tag),
    load: refresh => port.routerList!(refresh),
    save: (version,order,scope) => port.routerSelect!(version,order,scope),
    page: data => port.openExternal("https://openrouter.ai/"+data.model+"#providers"),
  });
  return (
    <div className="block runtime-stat" data-b="runtime">
      <div className="lbl upstream" {...(active ? {
        role: "button", tabIndex: 0, title: "OpenRouter · 价格与路由", onClick: show,
        onKeyDown: (e: React.KeyboardEvent) => { if(e.key==="Enter"||e.key===" "){ e.preventDefault();show(); } }
      } : {})}>
        {t("供应商")}
        <span className="c" title={display}>
          {icon && <img src={icon} alt="" width={16} height={16} />}
          {display || "—"}{active && <svg className="chev" viewBox="0 0 24 24" aria-hidden="true"><path d="m9 6 6 6-6 6"/></svg>}
        </span>
      </div>
      <div className="lbl">
        {t("运行时间")}
        <span className="c">{runtimeClock(milliseconds)}</span>
      </div>
      <div className="lbl">
        {t("会话请求次数")}
        <span className="c">{requests || 0}</span>
      </div>
    </div>
  );
}
