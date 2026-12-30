// All indices outside the visible slice stay absolute, including keyboard jumps.
export function railPage(length: number, height: number, anchor: number | null) {
  const minGap = 8, top = 12, bottom = 16;
  const room = Math.max(0, height - top - bottom);
  const pad = (length - 1) * minGap > room ? 30 : 0;
  const usable = Math.max(0, room - 2 * pad);
  const capacity = 1 + Math.floor(usable / minGap);
  const count = Math.max(1, Math.ceil(length / capacity));
  const page = Math.min(count - 1, Math.max(0, Math.floor((anchor ?? length - 1) / capacity)));
  const start = page * capacity, end = Math.min(length, start + capacity);
  const gap = Math.min(16, usable / Math.max(1, end - start - 1));
  const tops = Array.from({ length: height > 0 ? end - start : 0 }, (_, i) => top + pad + i * gap);
  return { page, count, start, end, capacity, tops, gap };
}
