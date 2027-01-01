// Tests of the front door: node --test worker/
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { after, before, test } from "node:test";
import { readFile } from "node:fs/promises";

// The file has no package.json next to it, so node would not take it for a
// module.
const source = await readFile(new URL("./worker.js", import.meta.url), "utf8");
const { default: door } = await import("data:text/javascript;base64," + Buffer.from(source).toString("base64"));

const LOGIN = { "Cf-Access-Jwt-Assertion": "made-up" };
let mac, env, seen;

before(async () => {
  mac = createServer(async (req, res) => {
    const chunks = [];
    for await (const c of req) chunks.push(c);
    seen = { method: req.method, url: req.url, headers: req.headers, body: Buffer.concat(chunks) };
    if (req.url === "/moved") {
      res.writeHead(302, { Location: "https://elsewhere.example.com/" }).end();
      return;
    }
    if (req.url === "/stream") {
      res.writeHead(200, { "Content-Type": "text/event-stream" });
      res.write("data: 1\n\n");
      req.socket.once("go-on", () => res.end("data: 2\n\n"));
      mac.stream = req.socket;
      return;
    }
    res.writeHead(401, { "X-Bear-Bridge-Version": "1", "X-Robots-Tag": "all", "Set-Cookie": ["a=1", "b=2"] }).end("no\0\xff");
  });
  await new Promise((ready) => mac.listen(0, "127.0.0.1", ready));
  const { port } = mac.address();
  // A VPC service takes the path of the address and nothing else.
  env = {
    MAC: {
      fetch(request, init) {
        const url = new URL(request.url);
        url.port = port;
        return fetch(new Request(url, request), init);
      },
    },
  };
});
after(() => mac.close());

test("refuses a request that did not come through the login", async () => {
  seen = undefined;
  for (const headers of [{}, { "Cf-Access-Jwt-Assertion": "" }, { Authorization: "Bearer x", "Cf-Access-Authenticated-User-Email": "owner@example.com" }]) {
    const res = await door.fetch(new Request("https://bear.example.com/mcp", { headers }), env);
    assert.equal(res.status, 403);
    assert.equal(res.headers.get("X-Robots-Tag"), "noindex, nofollow");
  }
  assert.equal(seen, undefined, "the request reached the Mac");
});

test("passes requests and answers on unchanged", async () => {
  const body = new Uint8Array([0, 1, 255, 10]);
  const res = await door.fetch(
    new Request("https://bear.example.com/mcp?a=%2F&b=1", { method: "POST", headers: { ...LOGIN, "Mcp-Session-Id": "s", "Content-Type": "application/json" }, body }),
    env,
  );
  assert.equal(seen.method, "POST");
  assert.equal(seen.url, "/mcp?a=%2F&b=1");
  assert.equal(seen.headers["cf-access-jwt-assertion"], "made-up");
  assert.equal(seen.headers["mcp-session-id"], "s");
  assert.equal(seen.headers["content-type"], "application/json");
  assert.deepEqual(new Uint8Array(seen.body), body);
  assert.equal(res.status, 401);
  assert.equal(res.headers.get("X-Bear-Bridge-Version"), "1");
  assert.equal(res.headers.get("X-Robots-Tag"), "noindex, nofollow");
  assert.deepEqual(res.headers.getSetCookie(), ["a=1", "b=2"]);
});

test("lets an answer through while it is still being written", { timeout: 5000 }, async () => {
  const res = await door.fetch(new Request("https://bear.example.com/stream", { headers: LOGIN }), env);
  assert.equal(res.headers.get("Content-Type"), "text/event-stream");
  const reader = res.body.getReader();
  const text = async () => new TextDecoder().decode((await reader.read()).value);
  assert.equal(await text(), "data: 1\n\n");
  mac.stream.emit("go-on"); // only now the Mac writes the rest
  assert.equal(await text(), "data: 2\n\n");
});

test("does not follow where the Mac sends somebody", async () => {
  const res = await door.fetch(new Request("https://bear.example.com/moved", { headers: LOGIN }), env);
  assert.equal(res.status, 302);
  assert.equal(res.headers.get("Location"), "https://elsewhere.example.com/");
});

test("says so when the Mac does not answer, without details", async () => {
  const broken = { MAC: { fetch: () => Promise.reject(new Error("secret detail")) } };
  const res = await door.fetch(new Request("https://bear.example.com/mcp", { headers: LOGIN }), broken);
  assert.equal(res.status, 502);
  assert.equal(res.headers.get("X-Robots-Tag"), "noindex, nofollow");
  assert.doesNotMatch(await res.text(), /secret/);
});
