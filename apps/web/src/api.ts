// Calls to Stoa's HTTP API for sign-in and rooms.

type Me = { sub: string; name: string };

export type AuthInfo = { person: Me | null; provider: string | null };

export type RoomInfo = {
  name: string;
  title: string;
  ownerName: string;
  record: boolean;
  /** The signed-in person owns this room. */
  mine: boolean;
};

export type RecordedFile = {
  name: string;
  person: string;
  source: "microphone" | "screen-audio";
  start: string;
  size: number;
};

export type RecordedMeeting = { id: string; start: string; files: Array<RecordedFile> };

/** The error message the server sent, or a general one when it sent none. */
export function errorMessage(error: unknown, fallback: string): string {
  return error instanceof Error && error.name === "ApiError" ? error.message : fallback;
}

async function read<T>(res: Response): Promise<T> {
  if (res.status === 204) {
    return undefined as T;
  }
  const body: unknown = await res.json().catch(() => null);
  if (!res.ok) {
    const message =
      body && typeof body === "object" && "error" in body && typeof body.error === "string"
        ? body.error
        : "请求失败，请稍后再试";
    const error = new Error(message);
    error.name = "ApiError";
    throw error;
  }
  return body as T;
}

async function call<T>(path: string, init?: RequestInit): Promise<T> {
  return read<T>(await fetch(path, { ...init, credentials: "same-origin" }));
}

export async function me(): Promise<AuthInfo> {
  const res = await fetch("/auth/me", { credentials: "same-origin" });
  return { person: await read<Me | null>(res), provider: res.headers.get("Stoa-Auth-Provider") };
}

export const room = (name: string) => call<RoomInfo>(`/api/rooms/${encodeURIComponent(name)}`);

export const myRooms = () => call<Array<RoomInfo>>("/api/rooms");

export const createRoom = (name: string, title: string, record: boolean) =>
  call<RoomInfo>("/api/rooms", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ name, title, record }),
  });

export const setRecord = (name: string, record: boolean) =>
  call<undefined>(`/api/rooms/${encodeURIComponent(name)}/record`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ record }),
  });

export const recordings = (name: string) =>
  call<Array<RecordedMeeting>>(`/api/rooms/${encodeURIComponent(name)}/recordings`);

export const recordingURL = (room: string, meeting: string, file: string) =>
  `/api/rooms/${encodeURIComponent(room)}/recordings/${encodeURIComponent(meeting)}/${encodeURIComponent(file)}`;

export const deleteRecording = (room: string, meeting: string) =>
  call<undefined>(
    `/api/rooms/${encodeURIComponent(room)}/recordings/${encodeURIComponent(meeting)}`,
    { method: "DELETE" },
  );

export const deleteRoom = (name: string) =>
  call<undefined>(`/api/rooms/${encodeURIComponent(name)}`, { method: "DELETE" });

export function signIn(returnTo: string) {
  location.href = `/auth/start?return=${encodeURIComponent(returnTo)}`;
}

export async function signOut() {
  const { redirect } = await call<{ redirect: string }>("/auth/sign-out", { method: "POST" });
  location.href = redirect;
}
