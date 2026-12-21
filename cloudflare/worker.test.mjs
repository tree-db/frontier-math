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

// Non-release frontend assets are served from R2 `_site/` when present,
// falling back to GitHub Pages only on a miss.
{
  const objects = new Map([
    ["_site/index.html", {
      body: "<!doctype html><title>frontier</title>",
      contentType: "text/html; charset=utf-8",
      cacheControl: "public, max-age=0, must-revalidate",
      httpEtag: '"etag-index"',
    }],
    ["_site/wasm/treedb.wasm", {
      body: "wasm-bytes",
      contentType: "application/wasm",
      cacheControl: "public, max-age=3600",
      httpEtag: '"etag-wasm"',
    }],
    ["_site/no-cc.txt", {
      body: "plain",
      contentType: "text/plain; charset=utf-8",
      cacheControl: "",
      httpEtag: '"etag-plain"',
    }],
  ]);
  const r2Calls = [];
  const makeObj = (entry, includeBody) => ({
    size: Buffer.byteLength(entry.body),
    httpEtag: entry.httpEtag,
    body: includeBody ? entry.body : undefined,
    writeHttpMetadata(headers) {
      headers.set("Content-Type", entry.contentType);
      if (entry.cacheControl) headers.set("Cache-Control", entry.cacheControl);
    },
  });
  const SNAPSHOTS = {
    async get(key) {
      r2Calls.push(["get", key]);
      const entry = objects.get(key);
      return entry ? makeObj(entry, true) : null;
    },
    async head(key) {
      r2Calls.push(["head", key]);
      const entry = objects.get(key);
      return entry ? makeObj(entry, false) : null;
    },
  };
  let pagesCalls = [];
  global.fetch = async url => {
    const parsed = new URL(url);
    pagesCalls.push(parsed.pathname + parsed.search);
    return new Response("from-pages", { status: 200, headers: { "Content-Type": "text/html" } });
  };

  // GET / maps to _site/index.html without calling Pages.
  const indexRes = await worker.fetch(new Request("https://math.treedb.dev/"), { SNAPSHOTS });
  assert.equal(indexRes.status, 200);
  assert.equal(indexRes.headers.get("Content-Type"), "text/html; charset=utf-8");
  assert.equal(indexRes.headers.get("Cache-Control"), "public, max-age=0, must-revalidate");
  assert.equal(indexRes.headers.get("ETag"), '"etag-index"');
  assert.equal(indexRes.headers.get("Content-Length"), String(Buffer.byteLength(objects.get("_site/index.html").body)));
  assert.equal(indexRes.headers.get("Access-Control-Allow-Origin"), "*");
  assert.equal(await indexRes.text(), objects.get("_site/index.html").body);
  assert.deepEqual(r2Calls, [["get", "_site/index.html"]]);
  assert.deepEqual(pagesCalls, []);

  // GET /wasm/treedb.wasm preserves MIME type and Cache-Control without calling Pages.
  const wasmRes = await worker.fetch(new Request("https://math.treedb.dev/wasm/treedb.wasm"), { SNAPSHOTS });
  assert.equal(wasmRes.status, 200);
  assert.equal(wasmRes.headers.get("Content-Type"), "application/wasm");
  assert.equal(wasmRes.headers.get("Cache-Control"), "public, max-age=3600");
  assert.equal(wasmRes.headers.get("ETag"), '"etag-wasm"');
  assert.equal(wasmRes.headers.get("Content-Length"), String(Buffer.byteLength("wasm-bytes")));
  assert.equal(wasmRes.headers.get("Access-Control-Allow-Origin"), "*");
  assert.equal(await wasmRes.text(), "wasm-bytes");
  assert.deepEqual(r2Calls.at(-1), ["get", "_site/wasm/treedb.wasm"]);
  assert.deepEqual(pagesCalls, []);

  // HEAD uses SNAPSHOTS.head and returns metadata with no body.
  const headRes = await worker.fetch(
    new Request("https://math.treedb.dev/wasm/treedb.wasm", { method: "HEAD" }),
    { SNAPSHOTS },
  );
  assert.equal(headRes.status, 200);
  assert.equal(headRes.body, null);
  assert.equal(headRes.headers.get("Content-Type"), "application/wasm");
  assert.equal(headRes.headers.get("Cache-Control"), "public, max-age=3600");
  assert.equal(headRes.headers.get("ETag"), '"etag-wasm"');
  assert.equal(headRes.headers.get("Content-Length"), String(Buffer.byteLength("wasm-bytes")));
  assert.equal(headRes.headers.get("Access-Control-Allow-Origin"), "*");
  assert.equal(await headRes.text(), "");
  assert.deepEqual(r2Calls.at(-1), ["head", "_site/wasm/treedb.wasm"]);
  assert.deepEqual(pagesCalls, []);

  // Objects without explicit Cache-Control default to no-cache.
  const noCcRes = await worker.fetch(new Request("https://math.treedb.dev/no-cc.txt"), { SNAPSHOTS });
  assert.equal(noCcRes.status, 200);
  assert.equal(noCcRes.headers.get("Cache-Control"), "no-cache");
  assert.equal(await noCcRes.text(), "plain");
  assert.deepEqual(pagesCalls, []);

  // R2 miss falls back to GitHub Pages with the original path and query.
  const missRes = await worker.fetch(
    new Request("https://math.treedb.dev/missing.html?foo=bar"),
    { SNAPSHOTS },
  );
  assert.equal(missRes.status, 200);
  assert.equal(missRes.headers.get("Cache-Control"), "no-cache");
  assert.equal(missRes.headers.get("Access-Control-Allow-Origin"), "*");
  assert.equal(await missRes.text(), "from-pages");
  assert.deepEqual(r2Calls.at(-1), ["get", "_site/missing.html"]);
  assert.deepEqual(pagesCalls, ["/frontier-math/missing.html?foo=bar"]);
}
