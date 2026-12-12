// Calls to Stoa's HTTP API for sign-in and rooms.

export type Me = { sub: string; name: string };

export type RoomInfo = { name: string; title: string; ownerName: string };

/** The error message the server sent, or a general one when it sent none. */
export function errorMessage(error: unknown, fallback: string): string {
  return error instanceof Error && error.name === "ApiError" ? error.message : fallback;
}

async function call<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, { ...init, credentials: "same-origin" });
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

export const me = () => call<Me | null>("/auth/me");

export const room = (name: string) => call<RoomInfo>(`/api/rooms/${encodeURIComponent(name)}`);

export const myRooms = () => call<Array<RoomInfo>>("/api/rooms");

export const createRoom = (name: string, title: string) =>
  call<RoomInfo>("/api/rooms", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ name, title }),
  });

export const deleteRoom = (name: string) =>
  call<undefined>(`/api/rooms/${encodeURIComponent(name)}`, { method: "DELETE" });

export function signIn(returnTo: string) {
  location.href = `/auth/start?return=${encodeURIComponent(returnTo)}`;
}

export async function signOut() {
  const { redirect } = await call<{ redirect: string }>("/auth/sign-out", { method: "POST" });
  location.href = redirect;
}
