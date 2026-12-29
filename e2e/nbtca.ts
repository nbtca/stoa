import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createHash, generateKeyPairSync, randomUUID, sign } from "node:crypto";
import { once } from "node:events";
import { mkdtempSync, rmSync } from "node:fs";
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { text } from "node:stream/consumers";
import { setTimeout as sleep } from "node:timers/promises";
import { chromium, type Browser, type Page } from "playwright";

const address = "localhost:18083";
const base = `http://${address}`;
const callback = `${base}/auth/callback`;
const issuerPort = 18_084;
const issuer = `http://localhost:${issuerPort}`;
const client = "test-client";
let code = "";
const { privateKey, publicKey } = generateKeyPairSync("rsa", { modulusLength: 2048 });
const key = { kid: "logto", alg: "RS256" };
let authorization = new URLSearchParams();
let signedOut = false;

function idToken() {
  const iat = Math.floor(Date.now() / 1000);
  const payload = {
    iss: `${issuer}/oidc`,
    aud: client,
    sub: "member-id",
    username: "Ada",
    iat,
    exp: iat + 120,
    nonce: authorization.get("nonce"),
  };
  const data = [key, payload]
    .map((part) => Buffer.from(JSON.stringify(part)).toString("base64url"))
    .join(".");
  return `${data}.${sign("sha256", Buffer.from(data), privateKey).toString("base64url")}`;
}

async function logto(req: IncomingMessage, res: ServerResponse) {
  const { pathname, searchParams: params } = new URL(req.url ?? "/", issuer);
  res.setHeader("Content-Type", "application/json");
  switch (pathname) {
    case "/oidc/auth": {
      assert.equal(params.get("client_id"), client);
      assert.equal(params.get("redirect_uri"), callback);
      assert.equal(params.get("response_type"), "code");
      assert.deepEqual(params.get("scope")?.split(" ").sort(), ["openid", "profile"]);
      assert.equal(params.get("code_challenge_method"), "S256");
      assert.ok(params.get("nonce"));
      const state = params.get("state");
      assert.ok(state);
      authorization = params;
      code = randomUUID();
      res
        .writeHead(302, {
          Location: `${callback}?${new URLSearchParams({ code, state, iss: `${issuer}/oidc` })}`,
        })
        .end();
      return;
    }
    case "/oidc/token": {
      assert.equal(req.method, "POST");
      const form = new URLSearchParams(await text(req));
      assert.ok(code);
      assert.equal(form.get("code"), code);
      code = "";
      assert.equal(form.has("client_secret"), false);
      assert.equal(form.get("client_id"), client);
      assert.equal(form.get("grant_type"), "authorization_code");
      assert.equal(form.get("redirect_uri"), callback);
      const verifier = form.get("code_verifier") ?? "";
      assert.match(verifier, /^[A-Za-z0-9._~-]{43,128}$/);
      assert.equal(
        createHash("sha256").update(verifier).digest("base64url"),
        authorization.get("code_challenge"),
      );
      res.end(
        JSON.stringify({ id_token: idToken(), token_type: "Bearer", access_token: "unused" }),
      );
      return;
    }
    case "/oidc/jwks":
      res.end(
        JSON.stringify({ keys: [{ ...publicKey.export({ format: "jwk" }), ...key, use: "sig" }] }),
      );
      return;
    case "/oidc/session/end":
      assert.equal(params.get("client_id"), client);
      assert.equal(params.get("post_logout_redirect_uri"), `${base}/`);
      signedOut = true;
      res.writeHead(302, { Location: `${base}/` }).end();
      return;
    default:
      res.writeHead(404).end();
  }
}

async function check(page: Page, browser: Browser) {
  await page.goto(base);
  const login = page.getByRole("button", { name: "用 NBTCA 账号登录" });
  await login.click();
  await page.getByText("已登录为 Ada").waitFor();
  await page.getByLabel("会议名称").fill("技术周会");
  await page.getByLabel("会议室地址").fill("weekly");
  await page.getByRole("button", { name: "创建会议室" }).click();
  await page.getByRole("region", { name: "会议室设置" }).waitFor();
  await page.getByRole("button", { name: "退出登录" }).click();
  await page.waitForURL(`${base}/`);
  await login.waitFor();
  assert.ok(signedOut);
  assert.equal((await page.request.get(`${base}/api/rooms`)).status(), 401);
  await page.goto(`${base}/r/weekly`);
  await login.click();
  await page.getByRole("region", { name: "会议室设置" }).waitFor();
  assert.equal(page.url(), `${base}/r/weekly`);
  const guest = await browser.newPage({ permissions: ["camera", "microphone"] });
  await guest.goto(`${base}/r/weekly`);
  await guest.getByLabel("你的名字").fill("访客");
  assert.equal(await guest.getByRole("region", { name: "会议室设置" }).count(), 0);
  await guest.getByRole("button", { name: "加入会议" }).click();
  await guest.locator(".meeting").waitFor();
}

const failure = Promise.withResolvers<never>();
const provider = createServer((req, res) => {
  logto(req, res).catch((error: unknown) => {
    res.destroy();
    failure.reject(error);
  });
});
await once(provider.listen(issuerPort, "localhost"), "listening");
const data = mkdtempSync(join(tmpdir(), "stoa-nbtca-"));
const server = spawn(
  "bin/stoa",
  [
    `-http=${address}`,
    `-origin=${base}`,
    "-static=apps/web/dist",
    `-data=${data}`,
    "-ice-port=0",
    `-issuer=${issuer}`,
    `-nbtca-client-id=${client}`,
  ],
  { stdio: "inherit" },
);
try {
  await once(server, "spawn");
  for (let i = 0; i < 50; i++) {
    assert.equal(server.exitCode, null, "Stoa exited during startup");
    try {
      await fetch(base, { method: "HEAD" });
      break;
    } catch (error) {
      if (i === 49) {
        throw error;
      }
      await sleep(100);
    }
  }
  const browser = await chromium.launch({ args: ["--use-fake-device-for-media-stream"] });
  try {
    const page = await browser.newPage({ permissions: ["camera", "microphone"] });
    await Promise.race([check(page, browser), failure.promise]);
    process.stderr.write("ok: NBTCA sign-in, room creation, sign-out and guest access\n");
  } finally {
    await browser.close();
  }
} finally {
  provider.close();
  server.kill();
  rmSync(data, { force: true, recursive: true });
}
