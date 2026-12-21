import assert from "node:assert/strict";
import worker from "./worker.js";

// Retired /release/manifest.json and /release/v1 redirect permanently to /release/v1/*.
for (const [from, location] of [
  ["/release/manifest.json", "/release/v1/manifest.json"],
  ["/release/v1", "/release/v1/"],
]) {
  const res = await worker.fetch(new Request("https://math.treedb.dev" + from), {});
  assert.equal(res.status, 301);
  assert.equal(res.headers.get("Location"), location);
}

// Other retired legacy /release/* paths return 404 no-store without touching R2 or fetch.
{
  let r2Calls = 0;
  let fetchCalls = 0;
  const SNAPSHOTS = {
    async get() { r2Calls += 1; return null; },
    async head() { r2Calls += 1; return null; },
  };
  global.fetch = async () => { fetchCalls += 1; return new Response("unexpected", { status: 200 }); };
  for (const path of [
    "/release",
    "/release/formal-papers-meta.tar.gz",
    "/release/SHA256SUMS",
    "/release/segments/leaf_vlog/value-l255-000004.log",
    "/release/segments/leaf_vlog/value-l255-000004.log?v=c39886b5850c",
  ]) {
    const res = await worker.fetch(new Request("https://math.treedb.dev" + path), { SNAPSHOTS });
    assert.equal(res.status, 404);
    assert.equal(res.headers.get("Cache-Control"), "no-store");
  }
  assert.equal(r2Calls, 0);
  assert.equal(fetchCalls, 0);
}

// Canonical /release/v1/* delegates to R2 SNAPSHOTS via remote_http.mjs.
{
  const body = new Uint8Array([1, 2, 3, 4, 5]);
  const SNAPSHOTS = {
    async get(key) {
      assert.equal(key, "manifest.json");
      return {
        size: body.byteLength,
        httpEtag: '"etag-m"',
        uploaded: new Date("2026-12-21T00:00:00Z"),
        body,
      };
    },
  };
  const res = await worker.fetch(
    new Request("https://math.treedb.dev/release/v1/manifest.json"),
    { SNAPSHOTS },
  );
  assert.equal(res.status, 200);
  assert.match(res.headers.get("Cache-Control"), /must-revalidate/);
  assert.equal(res.headers.get("Access-Control-Allow-Origin"), "*");
  assert.deepEqual(new Uint8Array(await res.arrayBuffer()), body);
}

// Non-release requests reject methods other than GET and HEAD.
{
  let assetsCalls = 0;
  const ASSETS = {
    async fetch() { assetsCalls += 1; return new Response("unexpected", { status: 200 }); },
  };
  const res = await worker.fetch(
    new Request("https://math.treedb.dev/", { method: "POST" }),
    { ASSETS },
  );
  assert.equal(res.status, 405);
  assert.equal(res.headers.get("Allow"), "GET, HEAD");
  assert.equal(assetsCalls, 0);
}

// Non-release requests delegate to env.ASSETS.fetch(request) when bound,
// and return 404 no-store when ASSETS is absent.
{
  const assetCalls = [];
  const ASSETS = {
    async fetch(req) {
      assetCalls.push([req.method, req.url]);
      return new Response(req.method === "HEAD" ? null : "from-assets", {
        status: 200,
        headers: {
          "Content-Type": "text/html; charset=utf-8",
          "Cache-Control": "public, max-age=0, must-revalidate",
        },
      });
    },
  };
  const getRes = await worker.fetch(
    new Request("https://math.treedb.dev/index.html?q=1"),
    { ASSETS },
  );
  assert.equal(getRes.status, 200);
  assert.equal(await getRes.text(), "from-assets");

  const headRes = await worker.fetch(
    new Request("https://math.treedb.dev/wasm/treedb.wasm", { method: "HEAD" }),
    { ASSETS },
  );
  assert.equal(headRes.status, 200);
  assert.equal(headRes.body, null);

  assert.deepEqual(assetCalls, [
    ["GET", "https://math.treedb.dev/index.html?q=1"],
    ["HEAD", "https://math.treedb.dev/wasm/treedb.wasm"],
  ]);

  const missingAssets = await worker.fetch(
    new Request("https://math.treedb.dev/missing.html"),
    {},
  );
  assert.equal(missingAssets.status, 404);
  assert.equal(missingAssets.headers.get("Cache-Control"), "no-store");
}
