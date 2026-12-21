import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import vm from "node:vm";

const appSource = readFileSync(new URL("../app.js", import.meta.url), "utf8");

function makeClassList() {
  const set = new Set();
  return {
    add: (...names) => names.forEach(n => set.add(n)),
    remove: (...names) => names.forEach(n => set.delete(n)),
    toggle: (name, force) => {
      if (force === undefined) {
        if (set.has(name)) { set.delete(name); return false; }
        set.add(name); return true;
      }
      if (force) set.add(name); else set.delete(name);
      return !!force;
    },
    contains: name => set.has(name),
  };
}

function makeElement(id = "") {
  const listeners = new Map();
  const attrs = new Map();
  const el = {
    id,
    hidden: id === "app-update-banner" || id === "error-banner",
    disabled: false,
    checked: false,
    value: "",
    textContent: "",
    innerHTML: "",
    className: "",
    scrollTop: 0,
    offsetWidth: 0,
    offsetHeight: 0,
    clientWidth: 100,
    clientHeight: 20,
    dataset: {},
    options: [],
    style: { setProperty() {}, removeProperty() {} },
    classList: makeClassList(),
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    removeEventListener(type, fn) {
      const list = listeners.get(type);
      if (!list) return;
      const idx = list.indexOf(fn);
      if (idx >= 0) list.splice(idx, 1);
    },
    dispatchEvent(event) {
      const list = listeners.get(event.type) || [];
      for (const fn of list) fn({ target: el, currentTarget: el, preventDefault() {}, stopPropagation() {}, ...event });
    },
    click() {
      el.dispatchEvent({ type: "click" });
    },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    removeAttribute(k) { attrs.delete(k); },
    appendChild() {},
    append() {},
    prepend() {},
    remove() {},
    replaceChildren() {},
    replaceWith() {},
    insertBefore() {},
    contains() { return false; },
    closest() { return null; },
    focus() {},
    blur() {},
    getContext() {
      return {
        clearRect() {}, fillRect() {}, strokeRect() {}, beginPath() {},
        moveTo() {}, lineTo() {}, stroke() {}, fill() {}, save() {}, restore() {}, scale() {},
      };
    },
    getBoundingClientRect() { return { width: 100, height: 20, top: 0, left: 0, right: 100, bottom: 20 }; },
    querySelector() { return null; },
    querySelectorAll() { return []; },
  };
  return el;
}

function makeHeaders(map = {}) {
  const lower = new Map();
  for (const [k, v] of Object.entries(map)) {
    if (v != null) lower.set(k.toLowerCase(), String(v));
  }
  return {
    get(name) {
      return lower.has(name.toLowerCase()) ? lower.get(name.toLowerCase()) : null;
    },
  };
}

function flushMicrotasks(ticks = 10) {
  let p = Promise.resolve();
  for (let i = 0; i < ticks; i++) p = p.then(() => {});
  return p;
}

function loadApp({ headResponses = [], workerFailOnBg = false, workerFailOnBoot = false } = {}) {
  const elements = new Map();
  const getEl = id => {
    if (!elements.has(id)) elements.set(id, makeElement(id));
    return elements.get(id);
  };

  let nowMs = 1_000_000;
  let headIdx = 0;
  let reloadCount = 0;
  const fetchCalls = [];
  const consoleErrors = [];

  const documentListeners = new Map();
  const documentObj = {
    visibilityState: "visible",
    activeElement: null,
    documentElement: makeElement("html"),
    body: makeElement("body"),
    getElementById: getEl,
    createElement: tag => makeElement(tag),
    createTextNode: text => ({ textContent: text }),
    createDocumentFragment: () => makeElement("fragment"),
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener(type, fn) {
      if (!documentListeners.has(type)) documentListeners.set(type, []);
      documentListeners.get(type).push(fn);
    },
    dispatchEvent(event) {
      for (const fn of documentListeners.get(event.type) || []) fn(event);
    },
  };

  class FakeWorker {
    constructor() {
      this.onmessage = null;
      this.onerror = null;
      this._hydrateCalls = 0;
    }
    postMessage(msg) {
      queueMicrotask(() => {
        if (!this.onmessage) return;
        if (msg.op === "hydrate") {
          this._hydrateCalls++;
          if ((workerFailOnBoot && !msg.background) || (workerFailOnBg && msg.background)) {
            this.onmessage({ data: { id: msg.id, error: { code: "NETWORK_ERROR", message: "stale manifest" } } });
            return;
          }
          this.onmessage({
            data: {
              id: msg.id,
              value: {
                snapshot: "snap-1",
                cached: true,
                mode: "lazy-range",
                manifest: { snapshot_id: "snap-1", total_decls: 10 },
              },
            },
          });
          return;
        }
        if (msg.op === "stats") {
          this.onmessage({
            data: {
              id: msg.id,
              value: {
                manifest: { snapshot_id: "snap-1", total_decls: 10 },
                labs: [],
                areas: [],
                kinds: [],
              },
            },
          });
          return;
        }
        this.onmessage({ data: { id: msg.id, value: { items: [], total: 0, areas: [], labs: [], repos: [] } } });
      });
    }
    terminate() {}
  }

  const locationObj = {
    href: "https://math.treedb.dev/",
    search: "",
    pathname: "/",
    reload() { reloadCount++; },
  };

  const windowObj = {
    location: locationObj,
    history: { replaceState() {}, pushState() {} },
    addEventListener() {},
    removeEventListener() {},
    matchMedia: null,
    getComputedStyle: () => ({ getPropertyValue: () => "" }),
    innerWidth: 1280,
    devicePixelRatio: 1,
    scrollTo() {},
    navigator: { clipboard: { writeText: async () => {} } },
  };

  const fetchImpl = async (url, init = {}) => {
    fetchCalls.push({ url: String(url), method: init.method || "GET", cache: init.cache });
    if (init.method === "HEAD") {
      const next = headResponses[Math.min(headIdx++, headResponses.length - 1)];
      if (typeof next === "function") return next();
      if (next instanceof Error) throw next;
      return next || { ok: false, status: 500, headers: makeHeaders() };
    }
    return { ok: false, status: 403, headers: makeHeaders(), json: async () => ({}) };
  };

  const fakeDate = Object.assign(function Date(...args) { return new globalThis.Date(...args); }, {
    now: () => nowMs,
  });

  const context = vm.createContext({
    window: windowObj,
    getComputedStyle: windowObj.getComputedStyle,
    document: documentObj,
    location: locationObj,
    navigator: windowObj.navigator,
    history: windowObj.history,
    Worker: FakeWorker,
    URL,
    URLSearchParams,
    fetch: fetchImpl,
    performance: { now: () => nowMs },
    Date: fakeDate,
    console: {
      log() {},
      warn() {},
      error(...args) { consoleErrors.push(args.join(" ")); },
    },
    setTimeout: (fn) => { return 0; },
    clearTimeout() {},
    requestAnimationFrame: (fn) => { fn(); return 0; },
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    CustomEvent: class CustomEvent { constructor(type, init = {}) { this.type = type; this.detail = init.detail; } },
    AbortController,
  });
  windowObj.fetch = fetchImpl;

  vm.runInContext(appSource, context);

  async function triggerVisibilityRefresh(hiddenMs = 181000) {
    documentObj.visibilityState = "hidden";
    documentObj.dispatchEvent({ type: "visibilitychange" });
    nowMs += hiddenMs;
    documentObj.visibilityState = "visible";
    documentObj.dispatchEvent({ type: "visibilitychange" });
    await flushMicrotasks(20);
  }

  return {
    getEl,
    fetchCalls,
    consoleErrors,
    getReloadCount: () => reloadCount,
    triggerVisibilityRefresh,
  };
}

test("boot captures ETag with no-store and same validator keeps banner hidden", async () => {
  const app = loadApp({
    headResponses: [
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"v1"' }) },
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"v1"' }) },
    ],
  });
  await flushMicrotasks(20);
  const headCalls = app.fetchCalls.filter(c => c.method === "HEAD");
  assert.ok(headCalls.length >= 1, "expected boot HEAD ./app.js request");
  assert.equal(headCalls[0].url, "./app.js");
  assert.equal(headCalls[0].cache, "no-store");
  assert.equal(app.getEl("app-update-banner").hidden, true);

  await app.triggerVisibilityRefresh();
  assert.equal(app.getEl("app-update-banner").hidden, true);
  assert.equal(app.getReloadCount(), 0);
  assert.deepEqual(app.consoleErrors, []);
});

test("changed ETag shows update banner without auto-reload and reload button reloads", async () => {
  const app = loadApp({
    headResponses: [
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"v1"' }) },
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"v2"' }) },
    ],
  });
  await flushMicrotasks(20);
  assert.equal(app.getEl("app-update-banner").hidden, true);

  await app.triggerVisibilityRefresh();
  assert.equal(app.getEl("app-update-banner").hidden, false);
  assert.equal(app.getReloadCount(), 0);

  app.getEl("app-reload-btn").click();
  assert.equal(app.getReloadCount(), 1);
  assert.deepEqual(app.consoleErrors, []);
});

test("ETag takes precedence over Last-Modified when both are present", async () => {
  const app = loadApp({
    headResponses: [
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"v1"', "Last-Modified": "Mon, 01 Jan 2026 00:00:00 GMT" }) },
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"v1"', "Last-Modified": "Tue, 02 Jan 2026 00:00:00 GMT" }) },
    ],
  });
  await flushMicrotasks(20);
  await app.triggerVisibilityRefresh();
  assert.equal(app.getEl("app-update-banner").hidden, true);
  assert.deepEqual(app.consoleErrors, []);
});

test("falls back to Last-Modified when ETag is absent", async () => {
  const app = loadApp({
    headResponses: [
      { ok: true, status: 200, headers: makeHeaders({ "Last-Modified": "Mon, 01 Jan 2026 00:00:00 GMT" }) },
      { ok: true, status: 200, headers: makeHeaders({ "Last-Modified": "Tue, 02 Jan 2026 00:00:00 GMT" }) },
    ],
  });
  await flushMicrotasks(20);
  assert.equal(app.getEl("app-update-banner").hidden, true);

  await app.triggerVisibilityRefresh();
  assert.equal(app.getEl("app-update-banner").hidden, false);
  assert.equal(app.getReloadCount(), 0);
  assert.deepEqual(app.consoleErrors, []);
});

test("dismiss suppresses only current validator and re-shows on newer validator", async () => {
  const app = loadApp({
    headResponses: [
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"v1"' }) },
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"v2"' }) },
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"v2"' }) },
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"v3"' }) },
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"v2"' }) },
    ],
  });
  await flushMicrotasks(20);
  await app.triggerVisibilityRefresh();
  assert.equal(app.getEl("app-update-banner").hidden, false);

  app.getEl("app-update-dismiss-btn").click();
  assert.equal(app.getEl("app-update-banner").hidden, true);

  await app.triggerVisibilityRefresh();
  assert.equal(app.getEl("app-update-banner").hidden, true);

  await app.triggerVisibilityRefresh();
  assert.equal(app.getEl("app-update-banner").hidden, false);

  // If the dismissed validator returns (e.g. rollback/edge cache), hide the visible banner again.
  await app.triggerVisibilityRefresh();
  assert.equal(app.getEl("app-update-banner").hidden, true);
  assert.deepEqual(app.consoleErrors, []);
});

test("visibilitychange checks app version after >= 180000ms hidden even when boot failed", async () => {
  const app = loadApp({
    headResponses: [
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"v1"' }) },
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"v1"' }) },
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"v2"' }) },
    ],
    workerFailOnBoot: true,
  });
  await flushMicrotasks(20);
  assert.equal(app.getEl("error-banner").hidden, false);
  assert.equal(app.getEl("app-update-banner").hidden, true);

  await app.triggerVisibilityRefresh(181000);
  assert.equal(app.getEl("app-update-banner").hidden, false);
  assert.equal(app.getReloadCount(), 0);
  assert.deepEqual(app.consoleErrors, []);
});

test("null boot baseline and failed/opaque HEAD requests ignore cleanly without false banner", async () => {
  const app = loadApp({
    headResponses: [
      new Error("offline"),
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"v1"' }) },
      { ok: true, status: 200, headers: makeHeaders() },
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"v2"' }) },
    ],
    workerFailOnBg: true,
  });
  await flushMicrotasks(20);
  assert.equal(app.getEl("app-update-banner").hidden, true);

  // First readable validator becomes the baseline (no false positive banner).
  await app.triggerVisibilityRefresh();
  assert.equal(app.getEl("app-update-banner").hidden, true);
  assert.equal(app.getEl("error-banner").hidden, true);

  // Opaque/missing headers are ignored cleanly.
  await app.triggerVisibilityRefresh();
  assert.equal(app.getEl("app-update-banner").hidden, true);

  // Subsequent change reveals the banner.
  await app.triggerVisibilityRefresh();
  assert.equal(app.getEl("app-update-banner").hidden, false);
  assert.equal(app.getEl("error-banner").hidden, true);
  assert.deepEqual(app.consoleErrors, []);

  // Error banner reload button also triggers location.reload().
  app.getEl("error-reload-btn").click();
  assert.equal(app.getReloadCount(), 1);
});

test("matching Last-Modified avoids false banner when ETag disappears or appears", async () => {
  const lm = "Mon, 01 Jan 2026 00:00:00 GMT";
  const disappeared = loadApp({
    headResponses: [
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"v1"', "Last-Modified": lm }) },
      { ok: true, status: 200, headers: makeHeaders({ "Last-Modified": lm }) },
    ],
  });
  await flushMicrotasks(20);
  await disappeared.triggerVisibilityRefresh();
  assert.equal(disappeared.getEl("app-update-banner").hidden, true);
  assert.deepEqual(disappeared.consoleErrors, []);

  const appeared = loadApp({
    headResponses: [
      { ok: true, status: 200, headers: makeHeaders({ "Last-Modified": lm }) },
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"v1"', "Last-Modified": lm }) },
    ],
  });
  await flushMicrotasks(20);
  await appeared.triggerVisibilityRefresh();
  assert.equal(appeared.getEl("app-update-banner").hidden, true);
  assert.deepEqual(appeared.consoleErrors, []);
});

test("checkAppVersion awaits deferred boot captureAppVersion before comparing", async () => {
  const bootHead = Promise.withResolvers();
  const app = loadApp({
    headResponses: [
      () => bootHead.promise,
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"v2"' }) },
    ],
    workerFailOnBoot: true,
  });

  // Boot worker fails immediately while initial HEAD ./app.js is still in flight.
  await flushMicrotasks(20);
  assert.equal(app.getEl("error-banner").hidden, false);
  assert.equal(app.getEl("app-update-banner").hidden, true);
  assert.equal(app.fetchCalls.filter(c => c.method === "HEAD").length, 1);

  // Resolving boot HEAD establishes v1 as baseline, then checkAppVersion fetches v2 and shows banner.
  bootHead.resolve({ ok: true, status: 200, headers: makeHeaders({ ETag: '"v1"' }) });
  await flushMicrotasks(20);
  assert.equal(app.fetchCalls.filter(c => c.method === "HEAD").length, 2);
  assert.equal(app.getEl("app-update-banner").hidden, false);
  assert.equal(app.getReloadCount(), 0);
  assert.deepEqual(app.consoleErrors, []);
});

test("incomparable validator does not contaminate baseline (L1 -> E2 -> E2/L2)", async () => {
  const app = loadApp({
    headResponses: [
      { ok: true, status: 200, headers: makeHeaders({ "Last-Modified": "Mon, 01 Jan 2026 00:00:00 GMT" }) },
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"e2"' }) },
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"e2"', "Last-Modified": "Tue, 02 Jan 2026 00:00:00 GMT" }) },
    ],
  });
  await flushMicrotasks(20);
  assert.equal(app.getEl("app-update-banner").hidden, true);

  // Incomparable ETag-only response is ignored without mutating baseline.
  await app.triggerVisibilityRefresh();
  assert.equal(app.getEl("app-update-banner").hidden, true);

  // Later response with E2 and L2 still compares against original L1 baseline and shows banner.
  await app.triggerVisibilityRefresh();
  assert.equal(app.getEl("app-update-banner").hidden, false);
  assert.equal(app.getReloadCount(), 0);
  assert.deepEqual(app.consoleErrors, []);
});

test("matching ETag refreshes stored Last-Modified for later fallback (E1/L1 -> E1/L2 -> L2)", async () => {
  const app = loadApp({
    headResponses: [
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"e1"', "Last-Modified": "Mon, 01 Jan 2026 00:00:00 GMT" }) },
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"e1"', "Last-Modified": "Tue, 02 Jan 2026 00:00:00 GMT" }) },
      { ok: true, status: 200, headers: makeHeaders({ "Last-Modified": "Tue, 02 Jan 2026 00:00:00 GMT" }) },
    ],
  });
  await flushMicrotasks(20);
  assert.equal(app.getEl("app-update-banner").hidden, true);

  // Matching ETag updates stored Last-Modified to L2 without showing banner.
  await app.triggerVisibilityRefresh();
  assert.equal(app.getEl("app-update-banner").hidden, true);

  // Subsequent L2-only response matches refreshed Last-Modified and stays hidden.
  await app.triggerVisibilityRefresh();
  assert.equal(app.getEl("app-update-banner").hidden, true);
  assert.equal(app.getReloadCount(), 0);
  assert.deepEqual(app.consoleErrors, []);
});

test("dismissed validator pair suppresses Last-Modified fallback (E1/L1 -> E2/L2 -> dismiss -> L2)", async () => {
  const app = loadApp({
    headResponses: [
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"e1"', "Last-Modified": "Mon, 01 Jan 2026 00:00:00 GMT" }) },
      { ok: true, status: 200, headers: makeHeaders({ ETag: '"e2"', "Last-Modified": "Tue, 02 Jan 2026 00:00:00 GMT" }) },
      { ok: true, status: 200, headers: makeHeaders({ "Last-Modified": "Tue, 02 Jan 2026 00:00:00 GMT" }) },
    ],
  });
  await flushMicrotasks(20);
  assert.equal(app.getEl("app-update-banner").hidden, true);

  // E2/L2 shows the banner; user dismisses it.
  await app.triggerVisibilityRefresh();
  assert.equal(app.getEl("app-update-banner").hidden, false);
  app.getEl("app-update-dismiss-btn").click();
  assert.equal(app.getEl("app-update-banner").hidden, true);

  // Subsequent L2-only response matches dismissed pair's Last-Modified and stays hidden.
  await app.triggerVisibilityRefresh();
  assert.equal(app.getEl("app-update-banner").hidden, true);
  assert.equal(app.getReloadCount(), 0);
  assert.deepEqual(app.consoleErrors, []);
});
