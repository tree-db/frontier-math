import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import vm from "node:vm";

const worker = readFileSync(new URL("../worker.js", import.meta.url), "utf8");
for (const op of ["evictSegment", "evictColdest", "clearValueLogCache"]) {
  test(op + " replies with refreshed inspector state", async () => {
    const calls = [];
    const { promise, resolve } = Promise.withResolvers();
    const context = vm.createContext({
      importScripts() {},
      postMessage: resolve,
      self: {
        treedbRequest(req, reply) {
          calls.push(req.op);
          reply(null, req.op === "cacheStatus" ? {
            inventory: [{ Path: "segment", Size: 12, BlockSize: 8, Cached: [] }],
            metadata: 5,
            stats: { RAMHits: 1, DiskHits: 0 },
          } : null);
          return true;
        },
      },
    });
    vm.runInContext(worker + "\nready = Promise.resolve(); mount = {};", context);
    context.self.onmessage({ data: { id: 42, op } });
    const { id, value } = await promise;
    assert.deepEqual(calls, [op, "cacheStatus"]);
    assert.equal(id, 42);
    assert.equal(value.cachedSegmentBytes, 0);
    assert.equal(value.segments[0].cachedBlocks, 0);
    assert.equal(value.segments[0].bitmap[0], 0);
  });
}
