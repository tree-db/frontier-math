// Run against a built upstream example (A) and a second export (B) with
// the same key and value but different segment identities.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { readFileSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import http from "node:http";
import { chromium } from "playwright";

const [site, b] = process.argv.slice(2);
const a = join(site, "db");
const tmp = mkdtempSync(join(tmpdir(), "atlas-"));
const script = fileURLToPath(new URL("stage_retained.py", import.meta.url));
function stage(name, active, retained, budget = 1000000) {
  const out = join(tmp, name);
  execFileSync(
    "python3",
    [script, active, retained, out, "--budget", String(budget)],
    { stdio: "pipe" },
  );
  return out;
}
let active, resume, signal;
const blocked = new Promise((resolve) => {
  signal = resolve;
});
const wait = new Promise((resolve) => {
  resume = resolve;
});
let hold = true;
const server = http.createServer(async (req, res) => {
  res.setHeader("Cache-Control", "no-store");
  if (req.url === "/") return res.end("<title>Atlas</title>");
  if (req.url.includes("..")) return res.writeHead(400).end();
  try {
    if (hold && req.url.startsWith("/objects/")) {
      hold = false;
      signal();
      await wait;
    }
    const asset =
      /^\/(worker\.js|opfs\.js|cache\.js|wasm_exec\.js|app\.wasm)$/.test(
        req.url,
      );
    const data = readFileSync(join(asset ? site : active, req.url));
    if (asset)
      res.setHeader(
        "Content-Type",
        req.url.endsWith("wasm")
          ? "application/wasm"
          : "application/javascript",
      );
    if (!req.headers.range) return res.end(data);
    const [lo, hi] = req.headers.range.slice(6).split("-").map(Number);
    res.writeHead(206, {
      "Content-Range": `bytes ${lo}-${hi}/${data.length}`,
      "Content-Length": hi - lo + 1,
    });
    res.end(data.subarray(lo, hi + 1));
  } catch {
    res.writeHead(404).end();
  }
});
let browser;
try {
  active = stage("first", a, b);
  const next = stage("second", b, a);
  const rollback = stage("rollback", a, b);
  assert.throws(() => stage("overflow", a, b, 1), /available 1/);
  const manifest = (dir) =>
    JSON.parse(readFileSync(join(dir, "manifest.json")));
  assert.notEqual(manifest(active).snapshot_id, manifest(next).snapshot_id);
  assert.notDeepEqual(
    manifest(active).remote_segments.map((s) => s.object_key),
    manifest(next).remote_segments.map((s) => s.object_key),
  );
  assert.deepEqual(manifest(active), manifest(rollback));
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  browser = await chromium.launch({ executablePath: process.env.CHROME });
  async function query(store) {
    const page = await browser.newPage();
    await page.goto("http://127.0.0.1:" + server.address().port);
    const result = await page.evaluate(
      (store) =>
        new Promise((resolve, reject) => {
          const worker = new Worker("/worker.js");
          worker.onmessage = (e) => resolve(e.data);
          worker.onerror = (e) => reject(new Error(e.message));
          worker.postMessage({
            store,
            url: location.origin + "/manifest.json",
          });
          setTimeout(() => reject(new Error("worker stalled")), 15000);
        }),
      store,
    );
    assert.equal(result.size, 4096, JSON.stringify(result));
    console.log(store, result.size, result.bytes);
    await page.close();
  }
  const old = query("before");
  await Promise.race([
    blocked,
    old.then(() => assert.fail("no range request")),
  ]);
  active = next;
  await query("after");
  resume();
  await old;
  active = rollback;
  await query("rollback");
} finally {
  resume();
  await browser?.close();
  server.close();
  rmSync(tmp, { recursive: true, force: true });
}
