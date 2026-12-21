import type { Attachment } from "../port/port";

const leadingRef = /^@((?:\.reasonix[\\/]attachments[\\/])(?:\\[ \t]|[^\s"'<>，。；！？、)\]}])+)(?=\s|$)/i;
const leadingImageMarker = /^[ \t]+(\[(?:user_image|referenced_image)\b[^\]\r\n]*\])(?=\s|$)/;
const imageExtension = /\.(?:png|jpe?g|gif|webp|bmp|avif|svg)$/i;

export interface QueuedAttachment {
  attachment: Attachment;
  serialized: string;
}

export function splitQueuedSteerAttachments(message: string): { text: string; attachments: QueuedAttachment[] } {
  let text = message.trimStart();
  const attachments: QueuedAttachment[] = [];
  for (let match = text.match(leadingRef); match; match = text.match(leadingRef)) {
    const [ref, escapedPath] = match;
    const path = escapedPath.replace(/\\([ \t])/g, "$1");
    const rest = text.slice(ref.length);
    const marker = rest.match(leadingImageMarker);
    const serialized = ref + (marker?.[0] ?? "");
    const name = marker?.[1].match(/\bname="([^"]+)"/)?.[1] || path.split(/[\\/]/).pop();
    attachments.push({ attachment: { path, ref, name, image: !!marker || imageExtension.test(path) }, serialized });
    text = text.slice(serialized.length).trimStart();
  }
  return { text, attachments };
}
