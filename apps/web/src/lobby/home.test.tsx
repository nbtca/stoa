import { render } from "preact";
import { afterEach, expect, it, vi } from "vite-plus/test";
import { load, roomFromInvite } from "../stores/room.ts";
import { Home } from "./home.tsx";

const root = document.createElement("div");
document.body.append(root);

afterEach(() => {
  render(null, root);
  vi.restoreAllMocks();
});

it("opens a room preview from a local link, path or short address", () => {
  expect(roomFromInvite(` ${location.origin}/r/weekly-1?from=chat#top `)).toBe("weekly-1");
  expect(roomFromInvite("/r/weekly-1")).toBe("weekly-1");
  expect(roomFromInvite("weekly-1")).toBe("weekly-1");
});

it("rejects other sites and paths outside the room lobby", () => {
  expect(roomFromInvite("https://example.org/r/weekly")).toBeNull();
  expect(roomFromInvite("//example.org/r/weekly")).toBeNull();
  expect(roomFromInvite("/auth/start")).toBeNull();
  expect(roomFromInvite("/r/a/b")).toBeNull();
  expect(roomFromInvite("a".repeat(64))).toBeNull();
  expect(roomFromInvite("http://[")).toBeNull();
});

it("lets guests correct an invalid invitation without signing in", async () => {
  const request = vi.spyOn(window, "fetch").mockResolvedValue(Response.json(null));
  await load();
  render(<Home />, root);
  const input = root.querySelector("input");
  if (!input?.form) {
    throw new Error("Missing invitation form");
  }
  input.value = "https://example.org/r/weekly";
  input.form.requestSubmit();
  await vi.waitFor(() =>
    expect(root.querySelector('[role="alert"]')?.textContent).toContain(location.host),
  );
  expect(request).toHaveBeenCalledTimes(1);
  input.value = "weekly";
  input.dispatchEvent(new Event("input", { bubbles: true }));
  await vi.waitFor(() => expect(root.querySelector('[role="alert"]')).toBeNull());
});

it("keeps a full-length room address inside a narrow room list", async () => {
  const name = "a".repeat(63);
  vi.spyOn(window, "fetch")
    .mockResolvedValueOnce(Response.json({ sub: "owner", name: "林晓" }))
    .mockResolvedValueOnce(Response.json([{ name, title: "技术周会", record: true }]));
  await load();
  render(<Home />, root);
  const list = root.querySelector<HTMLElement>('section[aria-label="我的会议室"]');
  if (!list) {
    throw new Error("Missing room list");
  }
  list.style.width = "18rem";
  expect(list.querySelector("a")?.getAttribute("href")).toBe(`/r/${name}`);
  expect(list.scrollWidth).toBeLessThanOrEqual(list.clientWidth);
});
