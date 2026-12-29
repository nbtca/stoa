import { computed, type ReadonlySignal, signal } from "@preact/signals";
import {
  type AuthInfo,
  createRoom,
  deleteRecording,
  errorMessage,
  me as fetchMe,
  myRooms as fetchMyRooms,
  type RecordedMeeting,
  recordings as fetchRecordings,
  room as fetchRoom,
  type RoomInfo,
  setRecord,
} from "../api.ts";

const auth = signal<AuthInfo>();
const room = signal<RoomInfo | null | undefined>(undefined);
const rooms = signal<ReadonlyArray<RoomInfo>>([]);
const recordings = signal<ReadonlyArray<RecordedMeeting>>([]);
const ownerProblem = signal<string | null>(null);
const createProblem = signal<string | null>(null);

/** undefined while loading, null for a guest. */
export const me = computed(() => auth.value?.person);
export const signInMethod = computed(() =>
  auth.value?.provider === "nbtca" ? "NBTCA 账号登录" : "m1ngsama ID 登录",
);
/** The room at /r/<name>: undefined while loading, null if it does not exist. */
export const currentRoom: ReadonlySignal<RoomInfo | null | undefined> = room;
export const myRooms: ReadonlySignal<ReadonlyArray<RoomInfo>> = rooms;
/** The current room's recordings, loaded only for its owner. */
export const roomRecordings: ReadonlySignal<ReadonlyArray<RecordedMeeting>> = recordings;
export const ownerError: ReadonlySignal<string | null> = ownerProblem;
export const createError: ReadonlySignal<string | null> = createProblem;

export function roomLink(): string {
  return location.origin + location.pathname;
}

export function roomFromPath(path = location.pathname): string | null {
  const match = /^\/r\/([a-z0-9][a-z0-9-]{0,62})$/.exec(path);
  return match?.[1] ?? null;
}

/** Accept only rooms on this installation, never an arbitrary redirect URL. */
export function roomFromInvite(invite: string): string | null {
  const text = invite.trim();
  if (!text.includes("/")) {
    return roomFromPath(`/r/${text}`);
  }
  const url = URL.parse(text, location.origin);
  return url?.origin === location.origin ? roomFromPath(url.pathname) : null;
}

/** Loads who is signed in, then the room at the address or, on the home page, their rooms. */
export async function load() {
  auth.value = await fetchMe().catch(() => ({ person: null, provider: null }));
  const name = roomFromPath();
  if (name) {
    room.value = await fetchRoom(name).catch(() => null);
    await loadRecordings();
  } else if (me.value) {
    rooms.value = await fetchMyRooms().catch(() => []);
  }
}

export async function loadRecordings() {
  const current = room.value;
  if (!current?.mine) {
    return;
  }
  try {
    recordings.value = await fetchRecordings(current.name);
  } catch (error) {
    ownerProblem.value = errorMessage(error, "暂时无法读取录音列表");
  }
}

/** Creates a room and opens its page. */
export function create(name: string, title: string, record: boolean) {
  createProblem.value = null;
  createRoom(name, title, record)
    .then(() => {
      location.href = `/r/${name}`;
    })
    .catch((error: unknown) => {
      createProblem.value = errorMessage(error, "暂时无法创建会议室");
    });
}

export function toggleRecord(current: RoomInfo) {
  ownerProblem.value = null;
  setRecord(current.name, !current.record)
    .then(() => {
      room.value = { ...current, record: !current.record };
    })
    .catch((error: unknown) => {
      ownerProblem.value = errorMessage(error, "暂时无法修改录制设置");
    });
}

export function removeRecording(current: RoomInfo, meeting: RecordedMeeting) {
  ownerProblem.value = null;
  deleteRecording(current.name, meeting.id)
    .then(() => {
      recordings.value = recordings.value.filter((m) => m.id !== meeting.id);
    })
    .catch((error: unknown) => {
      ownerProblem.value = errorMessage(error, "暂时无法删除录音");
    });
}
