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

test("mount contention retries are bounded and the next hydrate can recover", async () => {
  let attempts = 0;
  const context = vm.createContext({
    self: {},
    importScripts() {},
    setTimeout: (resolve) => resolve(),
    installRemoteCache() {
      attempts++;
      if (attempts <= 11) throw Object.assign(new Error("locked"), { code: "EBUSY" });
      return {};
    },
    Go: class { run() { context.self.treedbReady(); return new Promise(() => {}); } },
    fetch() {},
    WebAssembly: { instantiateStreaming: async () => ({ instance: {} }) },
  });
  context.self.treedbRequest = (req, reply) => {
    reply(null, req.op === "cacheStatus" ? { inventory: [], stats: {} } : { snapshot: "A" });
    return true;
  };
  vm.runInContext(worker, context);
  const hydrate = () => vm.runInContext('handle({ op: "hydrate" })', context);
  await assert.rejects(hydrate(), /locked/);
  assert.equal(attempts, 10);
  assert.equal((await hydrate()).snapshot, "A");
  assert.equal(attempts, 12);
});

test("range events use inventory alignment and are delivered only once", async () => {
  const messages = [];
  const context = vm.createContext({
    importScripts() {},
    postMessage: (msg) => messages.push(msg),
    self: {
      treedbRequest(req, reply) {
        reply(null, {
          inventory: [{ Path: "data/a.log", Size: 24, BlockSize: 8, Cached: [1, 2] }],
          stats: {},
        });
        return true;
      },
    },
  });
  vm.runInContext(worker + "\nmount = {};", context);
  context.self.snapshotRange("a.log", 8, 16, 3);
  const result = await vm.runInContext("status()", context);
  assert.deepEqual(Array.from(result.segments[0].recentBlocks), [1, 2]);
  await vm.runInContext("status()", context);
  assert.equal(messages.length, 1);
  assert.equal(messages[0].type, "range_event");
  assert.equal(messages[0].block, 1);
  assert.equal(messages[0].bytes, 16);
});

test("warm reads report hits and inventory errors preserve successful reads", async () => {
  const messages = [];
  const calls = [];
  const context = vm.createContext({
    importScripts() {},
    postMessage: (msg) => messages.push(msg),
    self: {
      treedbRequest(req, reply) {
        calls.push(req.op);
        if (req.op === "cacheStatus") reply({ error: "I/O error" });
        else reply(null, { total: 3, rangeTelemetry: { hits: 2, misses: req.misses } });
        return true;
      },
    },
  });
  vm.runInContext(worker + "\nready = Promise.resolve();", context);
  for (const misses of [0, 1]) {
    const result = await context.handle({ op: "search", misses });
    assert.equal(result.total, 3);
  }
  assert.deepEqual(calls, ["search", "search", "cacheStatus"]);
  assert.equal(messages.length, 1);
  assert.equal(messages[0].type, "cache_hits");
  assert.equal(messages[0].hits, 2);
  await assert.rejects(context.handle({ op: "cacheStatus" }), /I\/O error/);
});
