import { render } from "preact";
import { afterEach, expect, it, vi } from "vite-plus/test";
import { load } from "../stores/room.ts";
import { Tile } from "../views/tile.tsx";
import { SignedIn } from "./account.tsx";

const root = document.createElement("div");
document.body.append(root);

afterEach(() => {
  render(null, root);
  vi.restoreAllMocks();
});

async function showGuest(headers: HeadersInit) {
  const request = vi.spyOn(window, "fetch").mockResolvedValue(Response.json(null, { headers }));
  await load();
  expect(request).toHaveBeenCalledTimes(1);
  render(
    <>
      <SignedIn />
      <Tile hand={false} label="林晓" muted stream={null} verified />
    </>,
    root,
  );
}

it("shows the NBTCA account button and identifies verified participants", async () => {
  await showGuest({ "Stoa-Auth-Provider": "nbtca" });
  expect(root.querySelector("button")?.textContent).toBe("用 NBTCA 账号登录");
  expect(root.querySelector(".badge")?.getAttribute("title")).toBe("已通过 NBTCA 账号登录");
});

it("keeps m1ngsama ID when the server sends no provider header", async () => {
  await showGuest({});
  expect(root.querySelector("button")?.textContent).toBe("用 m1ngsama ID 登录");
  expect(root.querySelector(".badge")?.getAttribute("title")).toBe("已通过 m1ngsama ID 登录");
});
