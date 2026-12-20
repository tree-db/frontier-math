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

const ranges = [];
self.snapshotRange = (name, offset, bytes, ms) => {
  ranges.push({ name, offset, bytes, ms, ts: Date.now(), sent: false });
  if (ranges.length > 256) ranges.shift();
};

async function start(store) {
  for (let attempt = 0; ; attempt++) {
    try {
      mount = await installRemoteCache(store, 64 << 20);
      break;
    } catch (err) {
      if (err.code !== "EBUSY" || attempt >= 9) throw err;
      await new Promise((resolve) => setTimeout(resolve, 100));
    }
  }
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
      const name = path.split("/").pop();
      const recentBlocks = new Set();
      for (const event of ranges) {
        if (event.name !== name) continue;
        const block = Math.floor(event.offset / width);
        if (!event.sent) {
          postMessage({ ...event, type: "range_event", seg: path, block, hit: false });
          event.sent = true;
        }
        if (Date.now() - event.ts < 3000) {
          const end = Math.min(blocks, Math.ceil((event.offset + event.bytes) / width));
          for (let i = block; i < end; i++) recentBlocks.add(i);
        }
      }
      return {
        path,
        size,
        blocks,
        bitmap: Array.from(bitmap),
        cachedBytes,
        cachedBlocks: Cached.length,
        recentBlocks: Cached.filter((i) => recentBlocks.has(i)),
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

async function optionalStatus() {
  try {
    return await status();
  } catch {
    // Advisory inventory must not turn a successful read into a failed RPC.
    return null;
  }
}

async function handle(req) {
  if (req.op === "hydrate") {
    ready ??= start(req.store).catch((error) => {
      // Only failed mounts are retryable in this worker. wasm_exec installs
      // global state that requires a fresh worker once mounted.
      if (!mount) ready = undefined;
      throw error;
    });
    await ready;
    loading = !req.background;
    loaded = 0;
    try {
      const info = await call(req);
      return { ...info, cacheStatus: await optionalStatus() };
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
  if (req.op === "wipeCache") ranges.length = 0;
  if (result?.rangeTelemetry?.misses || ranges.some((event) => !event.sent)) {
    const inventory = await optionalStatus();
    if (inventory) postMessage({ type: "cache_status", status: inventory });
  } else if (result?.rangeTelemetry?.hits) {
    postMessage({ type: "cache_hits", hits: result.rangeTelemetry.hits });
  }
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
