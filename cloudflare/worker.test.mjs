import assert from "node:assert/strict";
import worker from "./worker.js";

const oldPath = "/release/segments/leaf_vlog/value-l255-000004.log";
let code = 404;
global.fetch = async (url, opts) => {
  assert.equal(
    new URL(url).pathname,
    "/frontier-math" + oldPath,
  );
  assert.equal(opts.headers.get("Range"), "bytes=5-9");
  return new Response("hello", {
    status: code,
    headers: { "Content-Range": "bytes 5-9/15", "Content-Length": "5" },
  });
};
for (code of [404, 206, 200]) {
  const r = await worker.fetch(
    new Request(
      "https://math.treedb.dev/release/segments/leaf_vlog/value-l255-000004.log?v=c39886b5850c",
      { headers: { Range: "bytes=5-9" } },
    ),
  );
  assert.equal(r.status, code === 200 ? 502 : code);
  assert.match(
    r.headers.get("Cache-Control"),
    code === 206 ? /must-revalidate/ : /no-store/,
  );
  console.log(code, r.status, r.headers.get("Cache-Control"));
}

// The legacy manifest and archives keep their original Pages URLs even
// when the canonical bucket is bound.
for (const path of ["manifest.json", "formal-papers-meta.tar.gz", oldPath.slice(9), oldPath.slice(9) + "?v=unrelated"]) {
  global.fetch = async url => {
    assert.equal(new URL(url).pathname + new URL(url).search, "/frontier-math/release/" + path);
    return new Response("old");
  };
  const response = await worker.fetch(
    new Request("https://math.treedb.dev/release/" + path),
    { SNAPSHOTS: {} },
  );
  assert.equal(await response.text(), "old");
}

// Non-release requests reject methods other than GET and HEAD.
{
  let assetsCalls = 0;
  let fetchCalls = 0;
  let r2Calls = 0;
  const ASSETS = {
    async fetch() {
      assetsCalls += 1;
      return new Response("unexpected", { status: 200 });
    },
  };
  const SNAPSHOTS = {
    async get() {
      r2Calls += 1;
      return null;
    },
    async head() {
      r2Calls += 1;
      return null;
    },
  };
  global.fetch = async () => {
    fetchCalls += 1;
    return new Response("unexpected", { status: 200 });
  };
  const res = await worker.fetch(
    new Request("https://math.treedb.dev/", { method: "POST" }),
    { ASSETS, SNAPSHOTS },
  );
  assert.equal(res.status, 405);
  assert.equal(res.headers.get("Allow"), "GET, HEAD");
  assert.equal(assetsCalls, 0);
  assert.equal(r2Calls, 0);
  assert.equal(fetchCalls, 0);
}

// Non-release requests delegate to env.ASSETS.fetch(request) when bound,
// without touching R2 or GitHub Pages.
{
  const assetCalls = [];
  let r2Calls = 0;
  let pagesCalls = 0;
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
  const SNAPSHOTS = {
    async get() {
      r2Calls += 1;
      return null;
    },
    async head() {
      r2Calls += 1;
      return null;
    },
  };
  global.fetch = async () => {
    pagesCalls += 1;
    return new Response("from-pages", { status: 200 });
  };

  const getRes = await worker.fetch(
    new Request("https://math.treedb.dev/index.html?q=1"),
    { ASSETS, SNAPSHOTS },
  );
  assert.equal(getRes.status, 200);
  assert.equal(getRes.headers.get("Content-Type"), "text/html; charset=utf-8");
  assert.equal(getRes.headers.get("Cache-Control"), "public, max-age=0, must-revalidate");
  assert.equal(await getRes.text(), "from-assets");

  const headRes = await worker.fetch(
    new Request("https://math.treedb.dev/wasm/treedb.wasm", { method: "HEAD" }),
    { ASSETS, SNAPSHOTS },
  );
  assert.equal(headRes.status, 200);
  assert.equal(headRes.body, null);

  assert.deepEqual(assetCalls, [
    ["GET", "https://math.treedb.dev/index.html?q=1"],
    ["HEAD", "https://math.treedb.dev/wasm/treedb.wasm"],
  ]);
  assert.equal(r2Calls, 0);
  assert.equal(pagesCalls, 0);
}

// When env.ASSETS is absent, non-release requests skip R2 and fall back to
// GitHub Pages with the original path and query.
{
  let r2Calls = 0;
  const pagesCalls = [];
  const SNAPSHOTS = {
    async get() {
      r2Calls += 1;
      return {
        size: 8,
        httpEtag: '"old-r2"',
        body: "from-r2!",
        writeHttpMetadata() {},
      };
    },
    async head() {
      r2Calls += 1;
      return null;
    },
  };
  global.fetch = async url => {
    const parsed = new URL(url);
    pagesCalls.push(parsed.pathname + parsed.search);
    return new Response("from-pages", { status: 200, headers: { "Content-Type": "text/html" } });
  };

  const fallbackRes = await worker.fetch(
    new Request("https://math.treedb.dev/missing.html?foo=bar"),
    { SNAPSHOTS },
  );
  assert.equal(fallbackRes.status, 200);
  assert.equal(fallbackRes.headers.get("Cache-Control"), "no-cache");
  assert.equal(fallbackRes.headers.get("Access-Control-Allow-Origin"), "*");
  assert.equal(await fallbackRes.text(), "from-pages");
  assert.equal(r2Calls, 0);
  assert.deepEqual(pagesCalls, ["/frontier-math/missing.html?foo=bar"]);
}
