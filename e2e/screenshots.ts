// Run vpx e2e/screenshots.ts <approved web build> <failure directory> after vp run web#build.
// Render both builds in the same browser so OS fonts and Chromium updates cannot skew the comparison.
import { mkdir, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { chromium, type Page } from "playwright";

const [, , approved, failures] = process.argv;
if (!approved || !failures) {
  throw new Error("Pass the approved web build and a directory for screenshots that differ.");
}

const owner = { sub: "lin", name: "林晓" };
const room = { name: "weekly", title: "技术周会", ownerName: owner.name, mine: true, record: true };

async function visit(page: Page, dist: string) {
  await page.route("**/*", (route) => {
    const { pathname } = new URL(route.request().url());
    switch (pathname) {
      case "/auth/me":
        return route.fulfill({ json: owner });
      case "/api/rooms":
        return route.fulfill({ json: [room] });
      case "/api/rooms/weekly":
        return route.fulfill({ json: room });
      case "/api/rooms/weekly/recordings":
        return route.fulfill({ json: [] });
      case "/":
      case "/r/weekly":
        return route.fulfill({ path: join(dist, "index.html") });
      default:
        return route.fulfill({ path: join(dist, pathname) });
    }
  });
  await page.routeWebSocket("**/ws", (socket) => {
    socket.onMessage((data) => {
      if ((JSON.parse(String(data)) as { type: string }).type === "join") {
        socket.send(
          JSON.stringify({
            type: "joined",
            room: room.name,
            id: owner.sub,
            self: { id: owner.sub, name: owner.name, moderator: true },
            recording: room.record,
            peers: [
              { id: "chen", name: "陈雨", cameraOff: true, micOff: true, hand: true },
              { id: "lee", name: "Lee", cameraOff: true, verified: true },
            ],
          }),
        );
      }
    });
  });
  await page.addInitScript(() => {
    localStorage.setItem("stoa.camera", "off");
    localStorage.setItem("stoa.mic", "off");
  });
  const capture = () => page.screenshot({ fullPage: true, animations: "disabled" });
  async function captureWithCamera() {
    await page.mouse.move(0, 0);
    // Chromium first shows a 2 × 2 placeholder on a muted camera. Its corners composite differently.
    await page.waitForFunction(() => {
      const video = document.querySelector("video");
      return video && video.videoWidth > 2 && document.getAnimations().length === 0;
    });
    return capture();
  }
  await page.goto("https://meet.example.test/");
  const link = page.getByRole("link", { name: /技术周会/ });
  await link.waitFor();
  const home = await capture();

  await link.click();
  await page.getByRole("combobox", { name: "摄像头" }).waitFor();
  const lobby = await captureWithCamera();

  await page.getByRole("button", { name: "加入会议" }).click();
  await page.getByRole("button", { name: "3 人" }).waitFor();
  const meeting = await captureWithCamera();
  return { home, lobby, meeting };
}

async function save(page: Page, path: string, screenshot: Buffer) {
  const data = await page.evaluate(async (png) => {
    const image = new Image();
    image.src = "data:image/png;base64," + png;
    await image.decode();
    const canvas = document.createElement("canvas");
    canvas.width = image.width;
    canvas.height = image.height;
    const ctx = canvas.getContext("2d");
    if (!ctx) {
      throw new Error("Cannot draw screenshot on a canvas.");
    }
    ctx.drawImage(image, 0, 0);
    return canvas.toDataURL("image/webp", 1).split(",")[1];
  }, screenshot.toString("base64"));
  await writeFile(path, Buffer.from(data, "base64"));
}

const browser = await chromium.launch({
  args: ["--use-fake-device-for-media-stream", "--use-fake-ui-for-media-stream"],
});
const changed: Array<string> = [];
try {
  for (const width of [390, 1280]) {
    for (const colorScheme of ["light", "dark"] as const) {
      const open = () =>
        browser.newPage({
          colorScheme,
          viewport: { width, height: width === 390 ? 844 : 720 },
          reducedMotion: "reduce",
        });
      const reference = await open();
      const expected = await visit(reference, approved);
      await reference.close();
      const page = await open();
      const actual = await visit(page, "apps/web/dist");
      for (const view of ["home", "lobby", "meeting"] as const) {
        const name = `${view}-${width}-${colorScheme}`;
        if (!expected[view].equals(actual[view])) {
          changed.push(name);
          await mkdir(failures, { recursive: true });
          await save(page, join(failures, `${name}-expected.webp`), expected[view]);
          await save(page, join(failures, `${name}-actual.webp`), actual[view]);
        }
      }
      await page.close();
    }
  }
} finally {
  await browser.close();
}
if (changed.length > 0) {
  throw new Error(
    `Screenshots changed in ${changed.join(", ")}. Compare the images in ${failures}.`,
  );
}
process.stdout.write("All 12 screenshots match the approved build.\n");
