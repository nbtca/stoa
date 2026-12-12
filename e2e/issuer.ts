// A stand-in for m1ngsama ID: GET /oidc/jwks serves one Ed25519 key, and GET /sso/start
// signs in the person named by the "who" cookie at once and posts an ID token back, the
// way the real hand-off page does. Tests set that cookie on the issuer's origin.
import { generateKeyPairSync, sign } from "node:crypto";
import { createServer, type Server } from "node:http";

const { privateKey, publicKey } = generateKeyPairSync("ed25519");
const kid = "e2e";

const b64url = (data: string | Buffer) => Buffer.from(data).toString("base64url");

type Claims = { sub: string; name: string; nonce: string | null };

function idToken(issuer: string, claims: Claims): string {
  const header = b64url(JSON.stringify({ alg: "EdDSA", kid, typ: "JWT" }));
  const now = Math.floor(Date.now() / 1000);
  const payload = b64url(
    JSON.stringify({ iss: issuer, aud: "stoa", iat: now, exp: now + 120, ...claims }),
  );
  const signature = sign(null, Buffer.from(`${header}.${payload}`), privateKey);
  return `${header}.${payload}.${b64url(signature)}`;
}

const escape = (s: string) =>
  s.replaceAll("&", "&amp;").replaceAll('"', "&quot;").replaceAll("<", "&lt;");

/** Starts the issuer on addr ("host:port") and resolves once it listens. */
export function startIssuer(addr: string): Promise<Server> {
  const issuer = `http://${addr}`;
  const server = createServer((req, res) => {
    const url = new URL(req.url ?? "/", issuer);
    if (url.pathname === "/oidc/jwks") {
      res.setHeader("Content-Type", "application/json");
      res.end(
        JSON.stringify({
          keys: [{ ...publicKey.export({ format: "jwk" }), kid, alg: "EdDSA", use: "sig" }],
        }),
      );
      return;
    }
    if (url.pathname === "/sso/start") {
      const who = decodeURIComponent(
        /(?:^|; )who=([^;]+)/.exec(req.headers.cookie ?? "")?.[1] ?? "owner",
      );
      const token = idToken(issuer, {
        sub: `sub-${who}`,
        name: who,
        nonce: url.searchParams.get("nonce"),
      });
      const action = url.searchParams.get("redirect_uri") ?? "";
      res.setHeader("Content-Type", "text/html");
      res.end(`<form method="post" action="${escape(action)}">
<input type="hidden" name="id_token" value="${escape(token)}">
<input type="hidden" name="state" value="${escape(url.searchParams.get("state") ?? "")}">
</form><script>document.forms[0].submit()</script>`);
      return;
    }
    res.statusCode = 404;
    res.end();
  });
  const [host, port] = addr.split(":");
  return new Promise((resolve) => server.listen(Number(port), host, () => resolve(server)));
}
