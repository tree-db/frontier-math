// This worker owns UI message ordering. TreeDB owns the snapshot and cache.
"use strict";
importScripts("opfs.js", "cache.js");
let ready,
  mount,
  loading,
  loaded,
  chain = Promise.resolve();

self.snapshotProgress = (n) => {
  if (!loading) return;
  loaded += n;
  postMessage({
    type: "progress",
    phase: "downloading",
    mode: "lazy-range",
    loaded,
  });
};
self.snapshotChanged = (manifest) =>
  postMessage({ type: "index_rehydrated", manifest });

async function start(store) {
  mount = await installRemoteCache(store, 64 << 20);
  importScripts("wasm/wasm_exec.js");
  const go = new Go();
  const { instance } = await WebAssembly.instantiateStreaming(
    fetch("wasm/treedb.wasm"),
    go.importObject,
  );
  await new Promise((resolve, reject) => {
    self.treedbReady = resolve;
    go.run(instance).then(() => reject(new Error("TreeDB exited")), reject);
  });
}

function call(req) {
  return new Promise((resolve, reject) => {
    if (
      !self.treedbRequest(req, (err, value) =>
        err ? reject(new Error(err.error)) : resolve(value),
      )
    ) {
      reject(new Error("TreeDB queue is busy"));
    }
  });
}

async function status() {
  const { inventory, stats, metadata } = await call({ op: "cacheStatus" });
  const segments = inventory.map(
    ({ Path: path, Size: size, BlockSize: width, Cached }) => {
      const blocks = Math.ceil(size / width);
      const bitmap = new Uint8Array(Math.ceil(blocks / 8));
      let cachedBytes = 0;
      for (const i of Cached) {
        bitmap[i >> 3] |= 1 << (i & 7);
        cachedBytes += Math.min(width, size - i * width);
      }
      return {
        path,
        size,
        blocks,
        bitmap: Array.from(bitmap),
        cachedBytes,
        cachedBlocks: Cached.length,
        recentBlocks: [],
      };
    },
  );
  return {
    mode: "lazy-range",
    persistent: mount.persistent ?? true,
    blockSize: inventory[0]?.BlockSize,
    indexBytes: metadata,
    segments,
    totalSegmentBytes: segments.reduce((n, s) => n + s.size, 0),
    cachedSegmentBytes: segments.reduce((n, s) => n + s.cachedBytes, 0),
    hits: stats.RAMHits + stats.DiskHits,
    misses: stats.RangeCalls,
    netBytes: stats.OriginBytesRead,
  };
}

async function handle(req) {
  if (req.op === "hydrate") {
    ready ??= start(req.store);
    await ready;
    loading = true;
    loaded = 0;
    try {
      const info = await call(req);
      return { ...info, cacheStatus: await status() };
    } finally {
      loading = false;
    }
  }
  if (!ready) throw new Error("TreeDB is not open");
  if (req.op === "cacheStatus") return status();
  if (req.op === "paper") req.id = req.paperId;
  const result = await call(req);
  if (["evictSegment", "evictColdest", "clearValueLogCache"].includes(req.op))
    return status();
  if (result?.rangeTelemetry?.misses)
    postMessage({ type: "cache_status", status: await status() });
  return result;
}

self.onmessage = ({ data }) => {
  const { id, ...req } = data;
  chain = chain.then(async () => {
    try {
      postMessage({ id, value: await handle(req) });
    } catch (e) {
      postMessage({ id, error: e.message, code: e.code || "WORKER_ERROR" });
    }
  });
};
