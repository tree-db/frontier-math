// Run with the staged SDK adapter and two independently exported snapshots.
import { spawn } from "node:child_process";
import { once } from "node:events";
import { fileURLToPath } from "node:url";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { createHash } from "node:crypto";
import { build } from "esbuild";
import { Miniflare } from "miniflare";
import aliases from "./legacy.mjs";

const [a, b] = process.argv.slice(2);
assert(a && b, "expected two export directories");
const built = await build({
  entryPoints: [fileURLToPath(new URL("./worker.js", import.meta.url))],
  bundle: true, format: "esm", write: false,
});
const mf = new Miniflare({
  // Fail if a missing alias would otherwise be fetched from live Pages.
  outboundService: () => new Response(null, { status: 502 }),
  modules: true, script: built.outputFiles[0].text,
  compatibilityDate: "2026-07-01", r2Buckets: ["SNAPSHOTS"],
});
const sha = data => createHash("sha256").update(Buffer.from(data)).digest("hex");
const get = (path, headers = {}, method = "GET") =>
  mf.dispatchFetch("https://example.test/release/" + (path.startsWith("segments/") ? "" : "v1/") + path, { method, headers });

try {
  const bucket = await mf.getR2Bucket("SNAPSHOTS");
  const stored = new Map();
  async function stage(root) {
    const raw = await readFile(root + "/manifest.json");
    const manifest = JSON.parse(raw);
    for (const [key, hash] of [
      [manifest.meta_file, manifest.meta_sha256],
      ["snapshots/" + manifest.snapshot_id + "/manifest.json", sha(raw)],
      ...manifest.remote_segments.map(row => [row.object_key, row.sha256]),
    ]) {
      const bytes = await readFile(root + "/" + key);
      assert.equal(sha(bytes), hash);
      if (stored.has(key)) assert.equal(stored.get(key), hash);
      else {
        await bucket.put(key, bytes);
        stored.set(key, hash);
      }
    }
    return { raw, manifest };
  }
  async function publish({ raw, manifest }) {
    await bucket.put("manifest.json", raw);
    const active = await get("manifest.json");
    assert.match(active.headers.get("Cache-Control"), /must-revalidate/);
    assert.equal(sha(await active.arrayBuffer()), sha(raw));
    return manifest;
  }
  const missing = await get("segments/leaf_vlog/value-l255-000004.log?v=c39886b5850c");
  assert.equal(missing.status, 404);
  assert.equal(missing.headers.get("Cache-Control"), "no-store");
  const first = await stage(a);
  const second = await stage(b);
  const old = await publish(first);
  const path = old.remote_segments[0].object_key;
  const pending = await get(path, { Range: "bytes=0-131071" });
  const reader = pending.body.getReader();
  const chunks = [(await reader.read()).value];
  const current = await publish(second);
  for (;;) {
    const { value, done } = await reader.read();
    if (done) break;
    chunks.push(value);
  }
  assert.notEqual(old.snapshot_id, current.snapshot_id);
  assert.equal(pending.status, 206);
  assert.match(pending.headers.get("Cache-Control"), /immutable/);
  assert.equal(sha(Buffer.concat(chunks)), sha((await readFile(a + "/" + path)).subarray(0, 131072)));
  const routes = Object.entries(aliases);
  assert.equal(routes.length, 29);
  for (const [url, key] of routes) {
    const start = url.endsWith("leaf_vlog/value-l255-000004.log") ? 21626880 : 0;
    const content = await readFile(a + key.slice("/release".length));
    const end = Math.min(content.length, start + 131072);
    const res = await get(url.slice("/release/".length) + "?v=" + sha(content).slice(0, 12),
      { Range: "bytes=" + start + "-" + (end - 1) });
    assert.equal(res.status, 206);
    assert.equal(res.headers.get("Content-Range"), `bytes ${start}-${end-1}/${content.length}`);
    assert.equal(sha(await res.arrayBuffer()), sha(content.subarray(start, end)));
    assert.match(res.headers.get("Cache-Control"), /must-revalidate/);
  }
  assert.equal((await publish(first)).snapshot_id, old.snapshot_id);
  const meta = await get(current.meta_file);
  assert.equal(sha(await meta.arrayBuffer()), current.meta_sha256);
  const head = await get(path, {}, "HEAD");
  assert.equal(head.status, 200);
  assert.equal((await get(path, { "If-None-Match": head.headers.get("ETag") })).status, 304);
  assert.equal((await get(path, { Range: "bytes=9999999999-" })).status, 416);
  if (process.argv[4]) {
    const runner = fileURLToPath(new URL("../web/test/e2e.mjs", import.meta.url));
    const child = spawn(process.execPath, [runner, "--dist", process.argv[4], "--query", "algebra"], {
      stdio: "inherit", env: { ...process.env, TEST_R2_PORT: (await mf.ready).port },
    });
    assert.equal((await once(child, "exit"))[0], 0);
  }
  console.log(old.snapshot_id, current.snapshot_id, old.snapshot_id, routes.length, "aliases verified");
} finally {
  await mf.dispose();
}
