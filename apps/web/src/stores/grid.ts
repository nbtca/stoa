import { type ReadonlySignal, signal } from "@preact/signals";

// LiveKit and Meet show about this many tiles a page; more makes faces too small to read.
export const tilesPerPage = 9;
// Someone on another page with this much sound in the last 1.5 s moves onto the page being
// viewed. Coughs, typing, and other short sounds reorder nothing.
export const promoteMs = 1000;

const page = signal(0);
const order = signal<ReadonlyArray<string>>([]);
/** Milliseconds of sound from each remote person in the last 1.5 s, by peer id. */
const talked = new Map<string, number>();

/** The grid page being shown, from 0. */
export const gridPage: ReadonlySignal<number> = page;
/** Remote people in grid order, by id. People missing from it follow in joining order. */
export const peerOrder: ReadonlySignal<ReadonlyArray<string>> = order;

export function showPage(next: number) {
  page.value = next;
}

/** Records the milliseconds of sound from a remote person in the last 1.5 s; 0 forgets them. */
export function setTalked(id: string, ms: number) {
  if (ms > 0) {
    talked.set(id, ms);
  } else {
    talked.delete(id);
  }
}

/** ids in the order of order, followed by the ids that order lacks. */
export function arrange(order: ReadonlyArray<string>, ids: ReadonlyArray<string>): Array<string> {
  const present = new Set(ids);
  const kept = order.filter((id) => present.has(id));
  const known = new Set(kept);
  return [...kept, ...ids.filter((id) => !known.has(id))];
}

/**
 * The grid order after one person talking on another page trades places with the quietest
 * remote person on page, the last of equals, or null if nobody moves. first is the grid
 * index of ids[0].
 */
function promote(ids: ReadonlyArray<string>, first: number, page: number): Array<string> | null {
  const start = page * tilesPerPage;
  const end = start + tilesPerPage;
  const from = ids.findIndex((id, i) => {
    const at = first + i;
    return (talked.get(id) ?? 0) >= promoteMs && (at < start || at >= end);
  });
  const speaker = ids[from];
  if (speaker === undefined) {
    return null;
  }
  let to = -1;
  let least = promoteMs;
  for (let at = Math.min(end, first + ids.length) - 1; at >= Math.max(start, first); at--) {
    const ms = talked.get(ids[at - first] ?? "") ?? 0;
    if (ms < least) {
      least = ms;
      to = at - first;
    }
  }
  const quiet = ids[to];
  if (quiet === undefined) {
    return null;
  }
  const next = [...ids];
  next[to] = speaker;
  next[from] = quiet;
  return next;
}

/** Moves one person talking on another page onto the page being viewed, if anyone is. */
export function promoteSpeaker(ids: ReadonlyArray<string>, first: number, page: number) {
  const next = promote(ids, first, page);
  if (next) {
    order.value = next;
  }
}
