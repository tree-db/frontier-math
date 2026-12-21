import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import vm from "node:vm";

const configSource = readFileSync(new URL("../atlas.config.json", import.meta.url), "utf8");
const config = JSON.parse(configSource);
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
  return {
    id,
    hidden: false,
    disabled: false,
    checked: false,
    value: "",
    textContent: "",
    innerHTML: "",
    className: "",
    dataset: {},
    options: [],
    style: { setProperty() {}, removeProperty() {} },
    classList: makeClassList(),
    addEventListener() {},
    removeEventListener() {},
    setAttribute() {},
    getAttribute() { return null; },
    removeAttribute() {},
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
}

function loadAppForConfig(fetchImpl) {
  const elements = new Map();
  const getEl = id => {
    if (!elements.has(id)) elements.set(id, makeElement(id));
    return elements.get(id);
  };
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
    addEventListener() {},
  };
  class FakeWorker {
    postMessage() {}
    terminate() {}
  }
  const locationObj = {
    href: "https://math.treedb.dev/",
    search: "",
    pathname: "/",
    reload() {},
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
    fetch: fetchImpl,
  };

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
    performance: { now: () => 0 },
    Date,
    console: { log() {}, warn() {}, error() {} },
    setTimeout: () => 0,
    clearTimeout() {},
    requestAnimationFrame: fn => { fn(); return 0; },
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    CustomEvent: class CustomEvent { constructor(type, init = {}) { this.type = type; this.detail = init.detail; } },
    AbortController,
  });

  vm.runInContext(appSource, context);
  return { loadAtlasConfig: windowObj.loadAtlasConfig };
}

test("atlas.config.json has valid schema and required frontier-math keys", () => {
  assert.equal(config.schemaVersion, 1);
  assert.equal(config.id, "frontier-math");
  assert.equal(config.storeName, "formal-papers-snapshots-v2");

  assert.ok(config.branding && typeof config.branding === "object");
  for (const key of ["title", "shortName", "ariaLabel", "poweredBy", "description"]) {
    assert.equal(typeof config.branding[key], "string", `branding.${key} must be a string`);
    assert.ok(config.branding[key].length > 0, `branding.${key} must be non-empty`);
  }

  assert.ok(config.urls && typeof config.urls === "object");
  assert.equal(config.urls.site, "https://math.treedb.dev");
  assert.equal(config.urls.parent, "https://treedb.dev");
  assert.equal(config.urls.repo, "https://github.com/tree-db/frontier-math");
  assert.equal(config.urls.releaseTag, "https://github.com/tree-db/frontier-math/releases/tag/treedb-index-latest");
  assert.equal(config.urls.releaseApi, "https://api.github.com/repos/tree-db/frontier-math/releases/tags/treedb-index-latest");
  assert.equal(config.urls.manifest, "/release/v1/manifest.json");
  assert.equal(config.urls.skill, "https://math.treedb.dev/SKILL.md");

  assert.ok(config.facets && typeof config.facets === "object");
  for (const key of ["searchMode", "lab", "repo", "corrections", "area", "author", "kind", "sort"]) {
    assert.equal(typeof config.facets[key], "string", `facets.${key} must be a string`);
    assert.ok(config.facets[key].length > 0, `facets.${key} must be non-empty`);
  }

  assert.ok(Array.isArray(config.plugins));
  assert.ok(config.plugins.includes("lean-proof-graph"));
});

test("loadAtlasConfig fetches and merges atlas.config.json over defaults", async () => {
  const calls = [];
  const { loadAtlasConfig } = loadAppForConfig(async (url, init) => {
    calls.push({ url: String(url), cache: init?.cache });
    if (String(url).includes("atlas.config.json")) {
      return {
        ok: true,
        status: 200,
        json: async () => ({
          id: "custom-atlas",
          branding: { shortName: "Custom Atlas" },
          urls: { manifest: "/custom/manifest.json" },
          plugins: ["lean-proof-graph", "extra-plugin"],
        }),
      };
    }
    return { ok: false, status: 404, headers: { get: () => null }, json: async () => ({}) };
  });

  const loaded = await loadAtlasConfig("./atlas.config.json");
  assert.equal(loaded.id, "custom-atlas");
  assert.equal(loaded.branding.shortName, "Custom Atlas");
  assert.equal(loaded.branding.title, config.branding.title);
  assert.equal(loaded.urls.manifest, "/custom/manifest.json");
  assert.equal(loaded.urls.site, config.urls.site);
  assert.deepEqual(JSON.parse(JSON.stringify(loaded.facets)), config.facets);
  assert.deepEqual(JSON.parse(JSON.stringify(loaded.plugins)), ["lean-proof-graph", "extra-plugin"]);
  assert.ok(calls.some(c => c.url === "./atlas.config.json"));
});

test("loadAtlasConfig falls back to built-in defaults on offline/error/malformed JSON", async () => {
  const cases = [
    ["network error", async () => { throw new Error("offline"); }],
    ["http 404", async () => ({ ok: false, status: 404, headers: { get: () => null }, json: async () => ({}) })],
    ["invalid json", async () => ({ ok: true, status: 200, headers: { get: () => null }, json: async () => { throw new SyntaxError("bad json"); } })],
    ["array payload", async () => ({ ok: true, status: 200, headers: { get: () => null }, json: async () => [] })],
  ];

  for (const [label, fn] of cases) {
    const { loadAtlasConfig } = loadAppForConfig(fn);
    const loaded = await loadAtlasConfig("./atlas.config.json");
    assert.deepEqual(JSON.parse(JSON.stringify(loaded)), config, `fallback mismatch for case: ${label}`);
  }
});
