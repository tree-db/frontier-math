import assert from "node:assert/strict";
import worker from "./worker.js";
import legacy from "./legacy.mjs";
const oldPath = "/release/segments/leaf_vlog/value-l255-000004.log";
let code = 404;
global.fetch = async (url, opts) => {
  assert.equal(
    new URL(url).pathname,
    "/frontier-math" + (legacy[oldPath] || oldPath),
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
