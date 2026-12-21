import { useRef, useState } from "react";
import { t } from "../i18n";
import type { AgentPort, PendingSteer } from "../port/port";
import { ImageThumbnail } from "./ImagePreview";
import { splitQueuedSteerAttachments } from "./queued_steer_attachments";

interface Props {
  items: PendingSteer[];
  port: Pick<AgentPort, "sendInboxSteerNow" | "sendInboxSteersNow">;
  refresh: () => Promise<void>;
  onError: (error: unknown) => void;
  onWithdraw: (id: string) => Promise<void>;
}

export function PendingSteers({ items, port, refresh, onError, onWithdraw }: Props) {
  const [busy, setBusy] = useState(false);
  const actionLock = useRef(false);
  const [sending, setSending] = useState<Set<string>>(new Set());
  const sendable = items.filter((item) => item.state !== "blocked").map((item) => item.id);
  const clearSending = (ids: string[]) => setSending((current) => {
    const next = new Set(current);
    ids.forEach((id) => next.delete(id));
    return next;
  });

  const runAction = async (action: () => Promise<void>) => {
    if (actionLock.current) return;
    actionLock.current = true;
    setBusy(true);
    try {
      await action();
    } catch (error) {
      onError(error);
    } finally {
      actionLock.current = false;
      setBusy(false);
      void refresh();
    }
  };

  const edit = (id: string) => runAction(async () => {
    await onWithdraw(id);
    clearSending([id]);
  });

  const sendNow = (ids: string[], send: () => Promise<void> | undefined) => runAction(async () => {
    const started = ids.filter((id) => !sending.has(id));
    setSending((current) => new Set([...current, ...started]));
    try {
      await send();
    } catch (error) {
      clearSending(started);
      throw error;
    }
  });

  if (items.length === 0) return null;
  return (
    <section className="pending-steers" aria-label={t("插话待送达")}>
      <header>
        <span>{t("插话待送达")} <b>{items.length}</b></span>
        {sendable.length > 1 && port.sendInboxSteersNow && (
          <button type="button" className="pending-steer-send-all"
            disabled={busy || sendable.every((id) => sending.has(id))}
            onClick={() => void sendNow(sendable, () => port.sendInboxSteersNow?.(sendable))}>
            {t("一键插话")}
          </button>
        )}
      </header>
      <ul className="pending-steers-list">
        {items.map((item) => {
          const { text, attachments } = splitQueuedSteerAttachments(item.preview);
          const image = attachments.find(({ attachment }) => attachment.image)?.attachment;
          const summary = text.replace(/^\[(?:user_image|referenced_image)\b[^\]]*$/, "").trim() ||
            attachments.map(({ attachment }) => attachment.name).filter(Boolean).join(" · ");
          return (
            <li key={item.id}>
              {image && <ImageThumbnail key={image.path} path={image.path} name={image.name} previewOnly />}
              <span className="pending-steer-text" title={item.blockReason || summary}>{summary}</span>
              {sending.has(item.id) && <span className="pending-steer-status" role="status">{t("正在优先送达…")}</span>}
              <button type="button" className="pending-steer-action" aria-label={t("修改插话")} title={t("修改插话")}
                disabled={busy} onClick={() => void edit(item.id)}>
                <svg viewBox="0 0 16 16" aria-hidden="true"><path d="m3 11.8.6-2.7 6.2-6.2 2.3 2.3-6.2 6.2zM8.9 3.9l2.3 2.3" /></svg>
              </button>
              <button type="button" className="pending-steer-action" aria-label={t("立即发送并中断当前操作")} title={t("立即发送并中断当前操作")}
                disabled={busy || sending.has(item.id) || item.state === "blocked"}
                onClick={() => void sendNow([item.id], () => port.sendInboxSteerNow?.(item.id))}>
                <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M8 12.5v-9m-3.5 3.5L8 3.5 11.5 7" /></svg>
              </button>
            </li>
          );
        })}
      </ul>
    </section>
  );
}
