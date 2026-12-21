import { expect, it } from "vitest";
import { splitQueuedSteerAttachments } from "./queued_steer_attachments";

it("restores queued images with their original attachment tokens and image identifiers", () => {
  const screenshot = '@.reasonix/attachments/shot.png [user_image img_index="7" image_id="img_a" name="界面.png"]';
  const quoted = '@.reasonix\\attachments\\other.webp [referenced_image img_index="8" ref_index="3" image_id="img_b" name="other.webp"]';
  const result = splitQueuedSteerAttachments(screenshot + " " + quoted + "  帮我看一下\n第二行");
  expect(result.text).toBe("帮我看一下\n第二行");
  expect(result.attachments.map((item) => item.serialized)).toEqual([screenshot, quoted]);
  expect(result.attachments.map((item) => item.attachment)).toMatchObject([
    { path: ".reasonix/attachments/shot.png", image: true, name: "界面.png" },
    { path: ".reasonix\\attachments\\other.webp", image: true, name: "other.webp" },
  ]);
});

it("keeps a queued upload as a file and leaves inline references in the message text", () => {
  const file = "@.reasonix/attachments/build\\ log.txt";
  const text = "查看 @src/settings.ts 和 @.reasonix/attachments/shot.png";
  const result = splitQueuedSteerAttachments(file + " " + text);
  expect(result.text).toBe(text);
  expect(result.attachments[0]).toEqual({
    attachment: { path: ".reasonix/attachments/build log.txt", ref: file, name: "build log.txt", image: false },
    serialized: file,
  });
});
