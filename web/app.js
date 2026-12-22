// Formal Papers & PaperLib — Interactive TreeDB WASM + OPFS Search Frontend
"use strict";

(() => {
  const DEFAULT_SEARCH_CONFIG = {
    schemaVersion: 1,
    id: "frontier-math",
    storeName: "formal-papers-snapshots-v2",
    branding: {
      title: "Frontier Math Atlas \u2014 Powered by TreeDB WASM",
      shortName: "Frontier Math",
      ariaLabel: "Frontier Math Atlas home",
      poweredBy: "TreeDB",
      description: "Instant zero-server search across frontier AI lab formal-math papers & Lean 4 formalizations from Google DeepMind, OpenAI, Anthropic, and Axiom, powered by TreeDB WASM + OPFS."
    },
    urls: {
      site: "https://math.treedb.dev",
      parent: "https://treedb.dev",
      repo: "https://github.com/tree-db/frontier-math",
      releaseTag: "https://github.com/tree-db/frontier-math/releases/tag/treedb-index-latest",
      releaseApi: "https://api.github.com/repos/tree-db/frontier-math/releases/tags/treedb-index-latest",
      manifest: "./release/v1/manifest.json",
      skill: "https://math.treedb.dev/SKILL.md"
    },
    facets: {
      searchMode: "Search mode",
      lab: "Source / Lab",
      repo: "Repository",
      corrections: "Formalization audit",
      area: "Mathematical areas",
      author: "Top authors",
      kind: "Declaration kind",
      sort: "Sort order"
    },
    tabs: {
      areas: "Areas",
      authors: "Authors",
      repos: "Sources & Repos",
      corrections: "Lean Corrections",
      search: "Search Declarations",
      dirAreas: "Mathematical Areas",
      dirRepos: "Sources & Repos",
      dirAuthors: "Authors & Graph",
      dirCorrections: "Lean Corrections"
    },
    emptyState: {
      title: "No matching declarations",
      description: "Try broadening your query, removing a facet filter, or searching by short symbol name.",
      actionLabel: "Clear search & filters"
    },
    plugins: ["lean-proof-graph"]
  };

  function isPluginEnabled(name, cfg = searchConfig) {
    if (!cfg || !name) return false;
    if (Array.isArray(cfg.plugins)) return cfg.plugins.includes(name);
    return cfg.plugin === name;
  }

  function mergeSearchConfig(raw) {
    if (!raw || typeof raw !== "object" || Array.isArray(raw)) return DEFAULT_SEARCH_CONFIG;
    let plugins;
    if (Array.isArray(raw.plugins)) {
      plugins = raw.plugins.filter(p => typeof p === "string" && p);
    } else if (typeof raw.plugin === "string" && raw.plugin) {
      plugins = [raw.plugin];
    } else {
      plugins = DEFAULT_SEARCH_CONFIG.plugins.slice();
    }
    const rawUrls = raw.urls && typeof raw.urls === "object" && !Array.isArray(raw.urls) ? raw.urls : null;
    const urls = Object.assign({}, DEFAULT_SEARCH_CONFIG.urls, rawUrls);
    if (rawUrls && Object.prototype.hasOwnProperty.call(rawUrls, "manifest")) {
      const candidate = rawUrls.manifest;
      let valid = false;
      if (typeof candidate === "string" && candidate.trim().length > 0) {
        try {
          const base = typeof window !== "undefined" && window.location && window.location.href
            ? window.location.href
            : "http://localhost/";
          new URL(candidate, base);
          valid = true;
        } catch (_) {
          valid = false;
        }
      }
      if (!valid) {
        urls.manifest = DEFAULT_SEARCH_CONFIG.urls.manifest;
      }
    }
    return {
      schemaVersion: typeof raw.schemaVersion === "number" ? raw.schemaVersion : DEFAULT_SEARCH_CONFIG.schemaVersion,
      id: typeof raw.id === "string" && raw.id ? raw.id : DEFAULT_SEARCH_CONFIG.id,
      storeName: typeof raw.storeName === "string" && raw.storeName ? raw.storeName : DEFAULT_SEARCH_CONFIG.storeName,
      branding: Object.assign({}, DEFAULT_SEARCH_CONFIG.branding, raw.branding && typeof raw.branding === "object" && !Array.isArray(raw.branding) ? raw.branding : null),
      urls,
      facets: Object.assign({}, DEFAULT_SEARCH_CONFIG.facets, raw.facets && typeof raw.facets === "object" && !Array.isArray(raw.facets) ? raw.facets : null),
      tabs: Object.assign({}, DEFAULT_SEARCH_CONFIG.tabs, raw.tabs && typeof raw.tabs === "object" && !Array.isArray(raw.tabs) ? raw.tabs : null),
      emptyState: Object.assign({}, DEFAULT_SEARCH_CONFIG.emptyState, raw.emptyState && typeof raw.emptyState === "object" && !Array.isArray(raw.emptyState) ? raw.emptyState : null),
      plugins
    };
  }

  let searchConfig = DEFAULT_SEARCH_CONFIG;
  let searchConfigReady = false;

  function resolveManifestUrl(manifestUrl = searchConfig.urls.manifest, baseHref = window.location.href) {
    return new URL(manifestUrl, baseHref).href;
  }

  function applySearchConfig(cfg) {
    searchConfig = mergeSearchConfig(cfg);
    if (typeof document === "undefined") return searchConfig;

    if (searchConfig.branding.title) {
      document.title = searchConfig.branding.title;
    }
    const metaDesc = typeof document.querySelector === "function"
      ? document.querySelector('meta[name="description"]')
      : null;
    if (metaDesc && searchConfig.branding.description) {
      metaDesc.setAttribute("content", searchConfig.branding.description);
    }

    const brandReset = document.getElementById("brand-reset");
    if (brandReset) {
      if (searchConfig.branding.shortName) brandReset.textContent = searchConfig.branding.shortName;
      if (searchConfig.branding.ariaLabel) brandReset.setAttribute("aria-label", searchConfig.branding.ariaLabel);
    }

    const headerRepoLink = document.getElementById("header-repo-link");
    if (headerRepoLink && searchConfig.urls.repo) {
      headerRepoLink.href = searchConfig.urls.repo;
    }

    const headerReleaseLink = document.getElementById("header-release-link");
    if (headerReleaseLink && searchConfig.urls.releaseTag) {
      headerReleaseLink.href = searchConfig.urls.releaseTag;
    }

    const headerParentLink = document.getElementById("header-parent-link");
    if (headerParentLink && searchConfig.urls.parent) {
      headerParentLink.href = searchConfig.urls.parent;
    }

    if (searchConfig.urls.skill) {
      const skillLink = (typeof document.querySelector === "function"
        ? document.querySelector('a[href="./SKILL.md"]')
        : null) || document.getElementById("skill-link");
      if (skillLink) {
        skillLink.href = searchConfig.urls.skill;
      }
      const copySkillBtn = document.getElementById("copy-skill-btn");
      if (copySkillBtn && copySkillBtn.dataset) {
        copySkillBtn.dataset.skillUrl = searchConfig.urls.skill;
      }
    }

    if (searchConfig.tabs) {
      const tabEls = [
        ["ws-nav-areas", searchConfig.tabs.areas],
        ["ws-nav-authors", searchConfig.tabs.authors],
        ["ws-nav-repos", searchConfig.tabs.repos],
        ["ws-nav-corrections", searchConfig.tabs.corrections],
        ["ws-nav-search", searchConfig.tabs.search],
        ["dir-label-areas", searchConfig.tabs.dirAreas],
        ["dir-label-repos", searchConfig.tabs.dirRepos],
        ["dir-label-authors", searchConfig.tabs.dirAuthors],
        ["dir-label-corrections", searchConfig.tabs.dirCorrections],
      ];
      for (const [id, label] of tabEls) {
        if (!label) continue;
        const el = document.getElementById(id);
        if (el) el.textContent = label;
      }
    }

    if (searchConfig.emptyState) {
      const emptyTitle = document.getElementById("empty-state-title");
      if (emptyTitle && searchConfig.emptyState.title) emptyTitle.textContent = searchConfig.emptyState.title;
      const emptyDesc = document.getElementById("empty-state-desc");
      if (emptyDesc && searchConfig.emptyState.description) emptyDesc.textContent = searchConfig.emptyState.description;
      const emptyBtn = document.getElementById("empty-clear-btn");
      if (emptyBtn && searchConfig.emptyState.actionLabel) emptyBtn.textContent = searchConfig.emptyState.actionLabel;
    }

    if (typeof document.querySelector === "function") {
      const facetSelectors = [
        ["#semantic-facet-group .facet-group-label", searchConfig.facets.searchMode],
        ["#lab-facet-group .facet-group-label", searchConfig.facets.lab],
        ["#repo-facet-group .facet-group-label", searchConfig.facets.repo],
        ["#corrections-facet-group .facet-group-label", searchConfig.facets.corrections],
        ["#author-facet-group .facet-group-label", searchConfig.facets.author],
        ['label[for="sort-select"]', searchConfig.facets.sort],
      ];
      for (const [selector, label] of facetSelectors) {
        if (!label) continue;
        const el = document.querySelector(selector);
        if (el) el.textContent = label;
      }

      const areaEl = document.getElementById("area-facets")?.closest?.(".facet-group")?.querySelector?.(".facet-group-label");
      if (areaEl && searchConfig.facets.area) areaEl.textContent = searchConfig.facets.area;
      const kindEl = document.getElementById("kind-facets")?.closest?.(".facet-group")?.querySelector?.(".facet-group-label");
      if (kindEl && searchConfig.facets.kind) kindEl.textContent = searchConfig.facets.kind;
    }

    return searchConfig;
  }

  async function loadSearchConfig(url = "./search.config.json", { timeoutMs = 1500 } = {}) {
    const controller = typeof AbortController === "function" ? new AbortController() : null;
    const timer = controller && timeoutMs > 0 ? setTimeout(() => controller.abort(), timeoutMs) : null;
    try {
      const init = controller ? { cache: "no-cache", signal: controller.signal } : { cache: "no-cache" };
      const resp = await fetch(url, init);
      if (!resp || !resp.ok) return DEFAULT_SEARCH_CONFIG;
      const data = await resp.json();
      searchConfig = mergeSearchConfig(data);
      return searchConfig;
    } catch (_) {
      return DEFAULT_SEARCH_CONFIG;
    } finally {
      if (timer !== null) clearTimeout(timer);
    }
  }

  if (typeof window !== "undefined") {
    window.loadSearchConfig = loadSearchConfig;
    window.applySearchConfig = applySearchConfig;
    window.resolveManifestUrl = resolveManifestUrl;
    window.isPluginEnabled = isPluginEnabled;
  }
  const PAGE_SIZE = 25;
  const SOURCE_CONTEXT_LINES = 25;
  const MAX_SOURCE_CACHE = 25;

  const $ = id => document.getElementById(id);

  const dom = {
    body: document.body,
    brandReset: $("brand-reset"),
    headerReleaseLink: $("header-release-link"),
    statusPill: $("status-pill"),
    resyncBtn: $("resync-btn"),
    themeToggleBtn: $("theme-toggle-btn"),
    miniOpfsStrip: $("mini-opfs-strip"),
    miniOpfsDot: $("mini-opfs-dot"),
    miniPieceBar: $("mini-piece-bar"),
    miniOpfsReadout: $("mini-opfs-readout"),
    miniOpfsInspectBtn: $("mini-opfs-inspect-btn"),
    searchForm: $("search-form"),
    searchInput: $("search-input"),
    searchClear: $("search-clear"),
    hydrationPanel: $("hydration-panel"),
    hydrationLabel: $("hydration-label"),
    hydrationMeta: $("hydration-meta"),
    hydrationBar: $("hydration-bar"),
    statTray: $("stat-tray"),
    statBtnDecls: $("stat-btn-decls"),
    statBtnFiles: $("stat-btn-files"),
    statBtnAreas: $("stat-btn-areas"),
    statBtnMegas: $("stat-btn-megas"),
    statDecls: $("stat-decls"),
    statFiles: $("stat-files"),
    statAreas: $("stat-areas"),
    statMegas: $("stat-megas"),
    statCommit: $("stat-commit"),
    statRelease: $("stat-release"),
    appUpdateBanner: $("app-update-banner"),
    appReloadBtn: $("app-reload-btn"),
    appUpdateDismissBtn: $("app-update-dismiss-btn"),
    errorBanner: $("error-banner"),
    errorCode: $("error-code"),
    errorTitle: $("error-title"),
    errorMessage: $("error-message"),
    errorReloadBtn: $("error-reload-btn"),
    errorRetryBtn: $("error-retry-btn"),
    errorClearBtn: $("error-clear-btn"),
    workspace: $("workspace"),
    workspaceNav: $("workspace-nav"),
    wsNavAreas: $("ws-nav-areas"),
    wsNavAuthors: $("ws-nav-authors"),
    wsNavRepos: $("ws-nav-repos"),
    wsNavCorrections: $("ws-nav-corrections"),
    wsNavSearch: $("ws-nav-search"),
    introToggle: $("intro-toggle"),
    introPanel: $("intro-panel"),
    facetRail: $("facet-rail"),
    resetFiltersBtn: $("reset-filters-btn"),
    sortSelect: $("sort-select"),
    toggleMega: $("toggle-mega"),
    toggleCarriersRow: $("toggle-carriers-row"),
    toggleCarriers: $("toggle-carriers"),
    countMega: $("count-mega"),
    countCarriers: $("count-carriers"),
    openSourcesDrawerBtn: $("open-sources-drawer-btn"),
    searchScope: $("search-scope"),
    authorFacetGroup: $("author-facet-group"),
    authorFacets: $("author-facets"),
    areasPager: $("areas-pager"),
    areasPrevBtn: $("areas-prev-btn"),
    areasNextBtn: $("areas-next-btn"),
    areasPageInfo: $("areas-page-info"),
    authorsPager: $("authors-pager"),
    authorsPrevBtn: $("authors-prev-btn"),
    authorsNextBtn: $("authors-next-btn"),
    authorsPageInfo: $("authors-page-info"),
    labFacetGroup: $("lab-facet-group"),
    labFacets: $("lab-facets"),
    repoFacetGroup: $("repo-facet-group"),
    repoSelect: $("repo-select"),
    correctionsFacetGroup: $("corrections-facet-group"),
    toggleCorrections: $("toggle-corrections"),
    countCorrections: $("count-corrections"),
    toggleSemantic: $("toggle-semantic"),
    kindFacets: $("kind-facets"),
    areaFacets: $("area-facets"),
    atlasView: $("atlas-view"),
    copySkillBtn: $("copy-skill-btn"),
    copyMcpBtn: $("copy-mcp-btn"),
    dirTabAreas: $("dir-tab-areas"),
    dirTabRepos: $("dir-tab-repos"),
    dirTabAuthors: $("dir-tab-authors"),
    dirTabCorrections: $("dir-tab-corrections"),
    dirCountAreas: $("dir-count-areas"),
    dirCountRepos: $("dir-count-repos"),
    dirCountAuthors: $("dir-count-authors"),
    dirCountCorrections: $("dir-count-corrections"),
    atlasSpotlightSection: $("atlas-spotlight-section"),
    atlasSpotlightGrid: $("atlas-spotlight-grid"),
    atlasBrowseMegasBtn: $("atlas-browse-megas-btn"),
    atlasAreasSection: $("atlas-areas-section"),
    atlasAreasSummary: $("atlas-areas-summary"),
    atlasAreasGrid: $("atlas-areas-grid"),
    atlasAreasMoreWrap: $("atlas-areas-more-wrap"),
    atlasAreasMoreBtn: $("atlas-areas-more-btn"),
    directoryReposSection: $("directory-repos-section"),
    directoryReposGrid: $("directory-repos-grid"),
    repoDirFilter: $("repo-dir-filter"),
    repoLabPills: $("repo-lab-pills"),
    directoryAuthorsSection: $("directory-authors-section"),
    directoryAuthorsGrid: $("directory-authors-grid"),
    authorAreaFilter: $("author-area-filter"),
    authorDirFilter: $("author-dir-filter"),
    authorsMoreWrap: $("authors-more-wrap"),
    authorsMoreBtn: $("authors-more-btn"),
    authorRoom: $("author-room"),
    authorBreadcrumb: $("author-breadcrumb"),
    authorTitle: $("author-title"),
    authorSubtitle: $("author-subtitle"),
    authorKpis: $("author-kpis"),
    authorGraphWrap: $("author-graph-wrap"),
    authorGraphSvg: $("author-graph-svg"),
    authorCoauthorsStrip: $("author-coauthors-strip"),
    authorPapersList: $("author-papers-list"),
    paperRoom: $("paper-room"),
    paperRoomBreadcrumb: $("paper-room-breadcrumb"),
    paperRoomBadges: $("paper-room-badges"),
    paperRoomTitle: $("paper-room-title"),
    paperRoomAuthorsLine: $("paper-room-authors-line"),
    paperRoomExtLink: $("paper-room-ext-link"),
    paperRoomGhLink: $("paper-room-gh-link"),
    paperRoomKpis: $("paper-room-kpis"),
    paperRoomAuthorsBar: $("paper-room-authors-bar"),
    paperRoomCorrectionBanner: $("paper-room-correction-banner"),
    paperRoomGraphSection: $("paper-room-graph-section"),
    paperRoomGraphContainer: $("paper-room-graph-container"),
    paperRoomModulesSection: $("paper-room-modules-section"),
    paperRoomModulesCount: $("paper-room-modules-count"),
    paperRoomModulesList: $("paper-room-modules-list"),
    paperRoomSpineCount: $("paper-room-spine-count"),
    paperRoomSpineStatus: $("paper-room-spine-status"),
    paperRoomSpineList: $("paper-room-spine-list"),
    declRoom: $("decl-room"),
    declRoomRandomBar: $("decl-room-random-bar"),
    declRoomRandomMeta: $("decl-room-random-meta"),
    declRoomNextRandomBtn: $("decl-room-next-random-btn"),
    declRoomBreadcrumb: $("decl-room-breadcrumb"),
    declRoomBadges: $("decl-room-badges"),
    declRoomTitle: $("decl-room-title"),
    declRoomLocation: $("decl-room-location"),
    declRoomGithubLink: $("decl-room-github-link"),
    declRoomImportBar: $("decl-room-import-bar"),
    declRoomImportCode: $("decl-room-import-code"),
    declRoomCopyImport: $("decl-room-copy-import"),
    declRoomSigSection: $("decl-room-sig-section"),
    declRoomSignature: $("decl-room-signature"),
    declRoomDocSection: $("decl-room-doc-section"),
    declRoomDocstring: $("decl-room-docstring"),
    declRoomRefsSection: $("decl-room-refs-section"),
    declRoomRefsList: $("decl-room-refs-list"),
    declRoomGraphSection: $("decl-room-graph-section"),
    declRoomGraphContainer: $("decl-room-graph-container"),
    declRoomSourceSection: $("decl-room-source-section"),
    declRoomSourceFile: $("decl-room-source-file"),
    declRoomSourceStatus: $("decl-room-source-status"),
    declRoomSourceCode: $("decl-room-source-code"),
    declRoomSiblingsSection: $("decl-room-siblings-section"),
    declRoomSiblingsCount: $("decl-room-siblings-count"),
    declRoomSiblingsList: $("decl-room-siblings-list"),
    repoHeaderCard: $("repo-header-card"),
    repoHeaderBadges: $("repo-header-badges"),
    repoHeaderTitle: $("repo-header-title"),
    repoHeaderDesc: $("repo-header-desc"),
    repoHeaderGhLink: $("repo-header-gh-link"),
    repoHeaderTabs: $("repo-header-tabs"),
    areaRoom: $("area-room"),
    areaBreadcrumb: $("area-breadcrumb"),
    areaTitle: $("area-title"),
    areaDescription: $("area-description"),
    areaKpis: $("area-kpis"),
    areaSubtopicsStrip: $("area-subtopics-strip"),
    areaRoomTabs: $("area-room-tabs"),
    areaRoomBody: $("area-room-body"),
    feedView: $("feed-view"),
    resultsCount: $("results-count"),
    resultsTiming: $("results-timing"),
    activeFilterPills: $("active-filter-pills"),
    mobileFilterToggle: $("mobile-filter-toggle"),
    resultsList: $("results-list"),
    emptyState: $("empty-state"),
    emptyClearBtn: $("empty-clear-btn"),
    loadMoreWrap: $("load-more-wrap"),
    loadMoreBtn: $("load-more-btn"),
    opfsInspectorBtn: $("opfs-inspector-btn"),
    opfsBtnLabel: $("opfs-btn-label"),
    opfsBackdrop: $("opfs-backdrop"),
    opfsModal: $("opfs-modal"),
    opfsModeEyebrow: $("opfs-mode-eyebrow"),
    opfsClose: $("opfs-close"),
    opfsKpiCached: $("opfs-kpi-cached"),
    opfsKpiCachedSub: $("opfs-kpi-cached-sub"),
    opfsKpiHitrate: $("opfs-kpi-hitrate"),
    opfsKpiHitrateSub: $("opfs-kpi-hitrate-sub"),
    opfsKpiNet: $("opfs-kpi-net"),
    opfsKpiNetSub: $("opfs-kpi-net-sub"),
    opfsKpiQuota: $("opfs-kpi-quota"),
    opfsKpiQuotaSub: $("opfs-kpi-quota-sub"),
    opfsBlockSizeLabel: $("opfs-block-size-label"),
    opfsSegments: $("opfs-segments"),
    opfsPieceTooltip: $("opfs-piece-tooltip"),
    opfsEvictColdestBtn: $("opfs-evict-coldest-btn"),
    opfsClearVlogBtn: $("opfs-clear-vlog-btn"),
    opfsWipeAllBtn: $("opfs-wipe-all-btn"),
    opfsIoCount: $("opfs-io-count"),
    opfsIoTbody: $("opfs-io-tbody")
  };

  // Application state
  const state = {
    ready: false,
    cached: false,
    hydrating: false,
    cacheMode: "full-pack",
    cacheStatus: null,
    rangeEvents: [],
    lastRangeTelemetry: null,
    quotaEstimate: null,
    opfsOpen: false,
    opfsBusy: false,
    manifest: null,
    releaseInfo: null,
    allLabs: [],
    allAreas: [],
    allKinds: [],
    atlas: null,
    atlasAreaMap: new Map(),
    areaTab: "decls",
    areaDetail: null,
    forceFeed: false,
    query: "",
    lab: "",
    repo: "",
    area: "",
    subarea: "",
    kind: "",
    megaOnly: false,
    carriersOnly: false,
    correctionsOnly: false,
    semantic: false,
    authorNorm: "",
    paperId: "",
    declId: 0,
    dirTab: "areas",
    areasPage: 0,
    authorsPage: 0,
    showAllAreas: false,
    repoDirLab: "",
    repoDirQuery: "",
    authorsQuery: "",
    authorsList: [],
    authorsTotal: 0,
    sort: "relevance",
    offset: 0,
    hits: [],
    total: 0,
    facets: null,
    lastElapsedMs: null,
    lastSearchMode: "lexical",
    lastOpElapsedMs: null,
    lastOpTele: null,
    selectedIndex: -1,
    activeDecl: null,
    activePaper: null,
    returnToPaper: null,
    randomMode: false,
    lastRandomMeta: null
  };

  const MAX_RANGE_EVENTS = 25;
  const sourceCache = new Map();
  let worker = null;
  let nextRpcId = 1;
  const pendingRpcs = new Map();
  let searchSeq = 0;
  let areaSeq = 0;
  let paperSeq = 0;
  let searchTimer = null;
  let inspectSeq = 0;
  let recentFadeTimer = null;
  let fetchFlashTimer = null;

  function syncDebugState() {
    window.__formalPapersState = {
      ready: state.ready,
      hydrating: state.hydrating,
      cached: state.cached,
      cacheMode: state.cacheMode,
      cacheStatus: state.cacheStatus,
      total: state.total,
      hitsCount: state.hits.length,
      lastElapsedMs: state.lastElapsedMs,
      lastRangeTelemetry: state.lastRangeTelemetry,
      manifest: state.manifest
    };
  }

  // --- Worker RPC Client ---

  function resetWorker() {
    if (worker) {
      worker.terminate();
      worker = null;
    }
    for (const [, p] of pendingRpcs) {
      p.reject(new Error("Worker restarted"));
    }
    pendingRpcs.clear();
  }

  function getWorker() {
    if (worker) return worker;
    worker = new Worker("./worker.js");
    worker.onmessage = e => {
      const msg = e.data;
      if (!msg || typeof msg !== "object") return;
      if (msg.type === "progress") {
        handleHydrationProgress(msg);
        return;
      }
      if (msg.type === "range_event") {
        handleRangeEvent(msg);
        return;
      }
      if (msg.type === "cache_hits") {
        if (state.cacheStatus) {
          state.cacheStatus.hits += msg.hits;
          if (state.opfsOpen) renderOpfsKpis();
          syncDebugState();
        }
        return;
      }
      if (msg.type === "cache_status") {
        handleCacheStatusPush(msg.status);
        return;
      }
      if (msg.type === "index_stale") {
        hideError();
        setStatus("New index deployed \u00b7 syncing\u2026", "syncing");
        return;
      }
      if (msg.type === "index_rehydrated") {
        const merged = Object.assign({}, state.manifest || {}, msg.fileManifest || {}, msg.manifest || {});
        state.manifest = merged;
        if (msg.cacheStatus) {
          handleCacheStatusPush(msg.cacheStatus);
        }
        renderManifestStats(merged);
        hideError();
        setStatus("Index Updated", "ready");
        // Refresh sidebar facet counts asynchronously to match the new deploy.
        rpc({ op: "stats" }).then(statsRes => {
          if (!statsRes) return;
          if (Array.isArray(statsRes.labs)) state.allLabs = statsRes.labs;
          if (Array.isArray(statsRes.areas)) state.allAreas = statsRes.areas;
          if (Array.isArray(statsRes.kinds)) state.allKinds = statsRes.kinds;
          renderFacets();
        }).catch(() => {});
        return;
      }
      const entry = pendingRpcs.get(msg.id);
      if (!entry) return;
      pendingRpcs.delete(msg.id);
      if (msg.error) {
        entry.reject(Object.assign(new Error(msg.error), { code: msg.code || "WORKER_ERROR" }));
      } else {
        entry.resolve(msg.value);
      }
    };
    worker.onerror = err => {
      const e = Object.assign(new Error(err?.message || "Web Worker crashed"), { code: "WORKER_ERROR" });
      for (const [, p] of pendingRpcs) p.reject(e);
      pendingRpcs.clear();
    };
    return worker;
  }

  function rpc(payload) {
    const id = nextRpcId++;
    const w = getWorker();
    return new Promise((resolve, reject) => {
      pendingRpcs.set(id, { resolve, reject });
      w.postMessage({ ...payload, id });
    });
  }

  // --- Formatting Helpers ---

  function formatInt(n) {
    if (typeof n !== "number" || !Number.isFinite(n)) return "0";
    return n.toLocaleString("en-US");
  }

  function formatBytes(bytes) {
    if (!Number.isFinite(bytes) || bytes <= 0) return "";
    if (bytes < 1024) return `${bytes} B`;
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
    return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  }

  function formatIEC(bytes, digits = 1) {
    if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
    if (bytes < 1024) return `${Math.round(bytes)} B`;
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(digits)} KiB`;
    if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(digits)} MiB`;
    return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GiB`;
  }

  function formatMiBValue(bytes, digits = 1) {
    if (!Number.isFinite(bytes) || bytes <= 0) return "0";
    return (bytes / (1024 * 1024)).toFixed(digits);
  }

  function formatBlockRangeMiB(offset, bytes) {
    const startMiB = offset / (1024 * 1024);
    const endMiB = (offset + bytes) / (1024 * 1024);
    return `${startMiB.toFixed(2)}\u2013${endMiB.toFixed(2)} MiB`;
  }

  function formatEventTime(ts) {
    const d = new Date(ts || Date.now());
    const hh = String(d.getHours()).padStart(2, "0");
    const mm = String(d.getMinutes()).padStart(2, "0");
    const ss = String(d.getSeconds()).padStart(2, "0");
    const ms = String(d.getMilliseconds()).padStart(3, "0");
    return `${hh}:${mm}:${ss}.${ms}`;
  }

  function shortSegmentName(segPath) {
    const parts = String(segPath || "").split("/");
    return parts[parts.length - 1] || String(segPath || "");
  }

  function formatMs(ms) {
    if (typeof ms !== "number" || !Number.isFinite(ms)) return "";
    return ms < 10 ? `${ms.toFixed(1)} ms` : `${Math.round(ms)} ms`;
  }

  function shortSha(sha) {
    return typeof sha === "string" && sha.length >= 7 ? sha.slice(0, 7) : (sha || "main");
  }

  function normalizeRefUrl(ref) {
    const raw = ref?.uri || ref?.url || ref?.doi || "";
    if (!raw) return "";
    if (/^https?:\/\//i.test(raw)) return raw;
    if (/^10\.\d{4,9}\//.test(raw)) return `https://doi.org/${raw}`;
    if (/^doi:/i.test(raw)) return `https://doi.org/${raw.slice(4).trim()}`;
    return "";
  }

  function appendHighlightedText(container, text, query) {
    const str = String(text || "");
    const tokens = String(query || "")
      .trim()
      .split(/\s+/)
      .filter(t => t.length >= 2)
      .slice(0, 8);
    if (!tokens.length || !str) {
      container.textContent = str;
      return;
    }
    const escaped = tokens.map(t => t.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"));
    const re = new RegExp(`(${escaped.join("|")})`, "gi");
    const parts = str.split(re);
    container.textContent = "";
    for (let i = 0; i < parts.length; i++) {
      if (!parts[i]) continue;
      if (i % 2 === 1) {
        const mark = document.createElement("mark");
        mark.textContent = parts[i];
        container.appendChild(mark);
      } else {
        container.appendChild(document.createTextNode(parts[i]));
      }
    }
  }

  function makeBadge(text, className) {
    const span = document.createElement("span");
    span.className = `badge ${className || ""}`.trim();
    span.textContent = text;
    return span;
  }

  function humanizeArea(name) {
    const raw = String(name || "").trim();
    if (!raw) return "";
    return raw
      .replace(/([a-z])([A-Z])/g, "$1 $2")
      .replace(/([A-Z]+)([A-Z][a-z])/g, "$1 $2")
      .replace(/_/g, " ");
  }

  function appendLeanIdent(container, text, query) {
    const str = String(text || "");
    container.textContent = "";
    if (!str) return;
    // Split on '.' and '_' keeping delimiters so we insert <wbr> right after each
    // semantic separator — preventing mid-word breaks on long Lean 4 identifiers.
    const segments = str.split(/([._])/g);
    for (let i = 0; i < segments.length; i++) {
      const seg = segments[i];
      if (!seg) continue;
      if (seg === "." || seg === "_") {
        container.appendChild(document.createTextNode(seg));
        container.appendChild(document.createElement("wbr"));
      } else {
        const tmp = document.createElement("span");
        appendHighlightedText(tmp, seg, query);
        while (tmp.firstChild) container.appendChild(tmp.firstChild);
      }
    }
  }

  const LATEX_SYMBOLS = {
    "\\mathbb{R}": "\u211d", "\\mathbb{C}": "\u2102", "\\mathbb{Z}": "\u2124",
    "\\mathbb{N}": "\u2115", "\\mathbb{Q}": "\u211a", "\\mathbb{F}": "\ud835\udd3d",
    "\\mathbb{P}": "\u2119", "\\mathbb{E}": "\ud835\udd3c", "\\mathbb{H}": "\u210d",
    "\\mathbb{A}": "\ud835\udd38", "\\mathbb{G}": "\ud835\udd3e", "\\mathbb{T}": "\ud835\udd4b",
    "\\ne": "\u2260", "\\neq": "\u2260", "\\le": "\u2264", "\\leq": "\u2264",
    "\\ge": "\u2265", "\\geq": "\u2265", "\\in": "\u2208", "\\notin": "\u2209",
    "\\subset": "\u2282", "\\subseteq": "\u2286", "\\supset": "\u2283", "\\supseteq": "\u2287",
    "\\cup": "\u222a", "\\cap": "\u2229", "\\emptyset": "\u2205", "\\varnothing": "\u2205",
    "\\to": "\u2192", "\\rightarrow": "\u2192", "\\leftarrow": "\u2190", "\\mapsto": "\u21a6",
    "\\iff": "\u21d4", "\\leftrightarrow": "\u2194", "\\implies": "\u21d2", "\\Rightarrow": "\u21d2",
    "\\forall": "\u2200", "\\exists": "\u2203", "\\infty": "\u221e", "\\sum": "\u2211",
    "\\prod": "\u220f", "\\int": "\u222b", "\\times": "\u00d7", "\\otimes": "\u2297",
    "\\oplus": "\u2295", "\\circ": "\u2218", "\\cdot": "\u00b7", "\\cdots": "\u22ef",
    "\\ldots": "\u2026", "\\dots": "\u2026", "\\pm": "\u00b1", "\\mp": "\u2213",
    "\\approx": "\u2248", "\\equiv": "\u2261", "\\sim": "\u223c", "\\cong": "\u2245",
    "\\simeq": "\u2243", "\\partial": "\u2202", "\\nabla": "\u2207", "\\sqrt": "\u221a",
    "\\alpha": "\u03b1", "\\beta": "\u03b2", "\\gamma": "\u03b3", "\\delta": "\u03b4",
    "\\epsilon": "\u03b5", "\\varepsilon": "\u03b5", "\\zeta": "\u03b6", "\\eta": "\u03b7",
    "\\theta": "\u03b8", "\\iota": "\u03b9", "\\kappa": "\u03ba", "\\lambda": "\u03bb",
    "\\mu": "\u03bc", "\\nu": "\u03bd", "\\xi": "\u03be", "\\pi": "\u03c0",
    "\\rho": "\u03c1", "\\sigma": "\u03c3", "\\tau": "\u03c4", "\\phi": "\u03c6",
    "\\varphi": "\u03c6", "\\chi": "\u03c7", "\\psi": "\u03c8", "\\omega": "\u03c9",
    "\\Gamma": "\u0393", "\\Delta": "\u0394", "\\Theta": "\u0398", "\\Lambda": "\u039b",
    "\\Xi": "\u039e", "\\Pi": "\u03a0", "\\Sigma": "\u03a3", "\\Phi": "\u03a6",
    "\\Psi": "\u03a8", "\\Omega": "\u03a9", "\\ell": "\u2113", "\\hbar": "\u210f",
    "\\langle": "\u27e8", "\\rangle": "\u27e9", "\\|": "\u2016", "\\{": "{", "\\}": "}",
    "\\,": " ", "\\;": " ", "\\:": " ", "\\!": "", "\\quad": " ", "\\qquad": "  "
  };

  function renderInlineMath(container, expr) {
    let s = String(expr || "").trim();
    // Replace \frac{a}{b} -> (a)/(b)
    s = s.replace(/\\(?:d|t)?frac\{([^{}]+)\}\{([^{}]+)\}/g, "$1/$2");
    // Unwrap \mathrm{...}, \operatorname{...}, \text{...}, \mathbf{...}, \mathcal{...}, \mathfrak{...}
    s = s.replace(/\\(?:mathrm|operatorname|text|textbf|textit|mathsf|mathtt|mathbf|boldsymbol)\{([^{}]*)\}/g, "$1");
    s = s.replace(/\\(?:mathcal|mathfrak|mathscr)\{([^{}]*)\}/g, "$1");
    // Replace known LaTeX symbols (longest first for \mathbb{...})
    s = s.replace(/\\mathbb\{([A-Za-z])\}|\\[A-Za-z]+|\\[{},;:!|]/g, tok => {
      if (LATEX_SYMBOLS[tok] !== undefined) return LATEX_SYMBOLS[tok];
      if (tok.startsWith("\\mathbb{") && tok.endsWith("}")) return tok.slice(8, -1);
      if (tok === "\\left" || tok === "\\right" || tok === "\\big" || tok === "\\Big") return "";
      return tok.slice(1);
    });

    const mathSpan = document.createElement("span");
    mathSpan.className = "math-expr";
    // Parse _{...}, ^{...}, _x, ^x into real <sub> / <sup>
    const subSupRe = /([_^])(?:\{([^{}]+)\}|([A-Za-z0-9+\-\u221e]))/g;
    let last = 0;
    let m;
    while ((m = subSupRe.exec(s)) !== null) {
      if (m.index > last) {
        mathSpan.appendChild(document.createTextNode(s.slice(last, m.index).replace(/[{}]/g, "")));
      }
      const tag = m[1] === "_" ? "sub" : "sup";
      const el = document.createElement(tag);
      el.textContent = (m[2] !== undefined ? m[2] : m[3]).replace(/[{}]/g, "");
      mathSpan.appendChild(el);
      last = subSupRe.lastIndex;
    }
    if (last < s.length) {
      mathSpan.appendChild(document.createTextNode(s.slice(last).replace(/[{}]/g, "")));
    }
    container.appendChild(mathSpan);
  }

  // Safe DOM-node math title renderer supporting $$...$$, $...$, and \(...\)
  // while preserving literal `*` and dashes in titles (never uses innerHTML).
  function appendMathTitle(container, text) {
    if (!container) return;
    const str = String(text || "");
    container.textContent = "";
    if (!str) return;
    const mathRe = /\$\$([^$\n]+?)\$\$|\$([^$\n]+?)\$|\\\(([^\n]+?)\\\)/g;
    let last = 0;
    let match;
    while ((match = mathRe.exec(str)) !== null) {
      if (match.index > last) {
        container.appendChild(document.createTextNode(str.slice(last, match.index)));
      }
      const expr = match[1] !== undefined ? match[1] : (match[2] !== undefined ? match[2] : match[3]);
      renderInlineMath(container, expr);
      last = mathRe.lastIndex;
    }
    if (last < str.length) {
      container.appendChild(document.createTextNode(str.slice(last)));
    }
  }

  function appendFormattedDoc(container, text, query) {
    const str = String(text || "");
    container.textContent = "";
    if (!str) return;
    // Tokenize inline code (`...`), inline LaTeX ($...$ or \(...\)), bold (**...**), and italic (*...*).
    const tokenRe = /`([^`\n]+)`|\$([^$\n]+)\$|\\\(([^\n]+?)\\\)|\*\*([^*\n]+)\*\*|\*([^*\n]+)\*/g;
    let last = 0;
    let match;
    while ((match = tokenRe.exec(str)) !== null) {
      if (match.index > last) {
        const plain = str.slice(last, match.index).replace(/\*+/g, "");
        const span = document.createElement("span");
        appendHighlightedText(span, plain, query);
        while (span.firstChild) container.appendChild(span.firstChild);
      }
      if (match[1] !== undefined) {
        const code = document.createElement("code");
        code.className = "doc-code";
        appendHighlightedText(code, match[1], query);
        container.appendChild(code);
      } else if (match[2] !== undefined || match[3] !== undefined) {
        renderInlineMath(container, match[2] !== undefined ? match[2] : match[3]);
      } else if (match[4] !== undefined) {
        const strong = document.createElement("strong");
        appendHighlightedText(strong, match[4], query);
        container.appendChild(strong);
      } else if (match[5] !== undefined) {
        const em = document.createElement("em");
        appendHighlightedText(em, match[5], query);
        container.appendChild(em);
      }
      last = tokenRe.lastIndex;
    }
    if (last < str.length) {
      const tail = str.slice(last).replace(/\*+/g, "");
      const span = document.createElement("span");
      appendHighlightedText(span, tail, query);
      while (span.firstChild) container.appendChild(span.firstChild);
    }
  }

  const LEAN_KEYWORDS = new Set([
    "forall", "fun", "let", "in", "if", "then", "else", "match", "with",
    "where", "by", "have", "show", "theorem", "lemma", "def", "structure",
    "class", "inductive", "abbrev", "instance", "noncomputable", "private",
    "protected", "open", "namespace", "section", "variable", "universe", "do"
  ]);
  const LEAN_SYMBOLS = new Set(["\u2200", "\u2203", "\u03bb", "\u2192", "\u2194", "\u21a6", ":=", "->"]);
  const LEAN_TYPES = new Set([
    "Prop", "Type", "Sort", "Nat", "\u2115", "Int", "\u2124", "Rat", "\u211a",
    "Real", "\u211d", "Complex", "\u2102", "Bool", "String", "Char", "List",
    "Array", "Set", "Finset", "Fintype", "Fin", "Option", "Sum", "Prod",
    "Matrix", "Measure", "ENNReal", "NNReal", "Module", "Ring", "CommRing",
    "Field", "Group", "AddCommGroup", "TopologicalSpace", "MeasurableSpace",
    "NormedSpace", "MetricSpace", "LinearMap", "Equiv", "Order", "Filter"
  ]);

  function renderLeanSignature(container, sig) {
    const str = String(sig || "");
    container.textContent = "";
    if (!str) return;
    // Tokenize into words, Lean Unicode/multi-char operators, or other characters.
    const re = /(:=|->|[\u2200\u2203\u03bb\u2192\u2194\u21a6\u2115\u2124\u211a\u211d\u2102]|[A-Za-z_][A-Za-z0-9_']*)/g;
    let lastIndex = 0;
    let match;
    while ((match = re.exec(str)) !== null) {
      if (match.index > lastIndex) {
        container.appendChild(document.createTextNode(str.slice(lastIndex, match.index)));
      }
      const tok = match[0];
      if (LEAN_KEYWORDS.has(tok) || LEAN_SYMBOLS.has(tok)) {
        const sp = document.createElement("span");
        sp.className = "lean-kw";
        sp.textContent = tok;
        container.appendChild(sp);
      } else if (LEAN_TYPES.has(tok) || (/^[A-Z][A-Za-z0-9_']*$/.test(tok) && tok.length >= 2)) {
        const sp = document.createElement("span");
        sp.className = "lean-ty";
        sp.textContent = tok;
        container.appendChild(sp);
      } else {
        container.appendChild(document.createTextNode(tok));
      }
      lastIndex = re.lastIndex;
    }
    if (lastIndex < str.length) {
      container.appendChild(document.createTextNode(str.slice(lastIndex)));
    }
  }

  function getRefPaperId(ref) {
    if (!ref || typeof ref !== "object") return "";
    return String(ref.id || ref.paper_id || ref.paperId || ref.doi || ref.uri || ref.url || ref.title || "").trim();
  }

  function formatShortAuthors(authors) {
    if (!authors) return "";
    if (Array.isArray(authors)) {
      const list = authors.map(a => String(a || "").trim()).filter(Boolean);
      if (list.length === 0) return "";
      if (list.length === 1) return list[0];
      if (list.length === 2) return `${list[0]} & ${list[1]}`;
      return `${list[0]} et al.`;
    }
    const str = String(authors).trim();
    if (str.length <= 36) return str;
    const parts = str.split(/,|;| and | & /i).map(s => s.trim()).filter(Boolean);
    if (parts.length >= 3) return `${parts[0]} et al.`;
    return str.slice(0, 34).trimEnd() + "\u2026";
  }

  function formatShortCitation(ref, totalCount = 1) {
    if (!ref || typeof ref !== "object") return "";
    const auth = formatShortAuthors(ref.authors);
    const yr = ref.year ? `(${ref.year})` : "";
    const head = [auth, yr].filter(Boolean).join(" ");
    let title = String(ref.title || ref.doi || ref.uri || "").trim();
    if (title.length > 52) {
      title = title.slice(0, 50).trimEnd() + "\u2026";
    }
    const base = head && title ? `${head} \u00b7 ${title}` : (title || head || "View cited paper");
    return totalCount > 1 ? `${base} +${totalCount - 1}` : base;
  }

  // --- Status & Error UI ---

  function setStatus(text, kind = "syncing") {
    dom.statusPill.textContent = text;
    dom.statusPill.className = `status-pill status-pill--${kind} tabular`;
    if (kind === "ready") {
      state.lastReadyStatusText = text;
    }
  }

  // --- App Version Staleness Detection ---

  const appVersion = {
    baseline: null,
    detected: null,
    dismissed: null,
    checking: false,
    capturePromise: null,
  };

  function readAppVersionValidator(res) {
    if (!res || !res.ok || !res.headers || typeof res.headers.get !== "function") {
      return null;
    }
    const rawEtag = res.headers.get("ETag");
    const rawLastModified = res.headers.get("Last-Modified");
    const etag = rawEtag && rawEtag.trim() ? rawEtag.trim() : null;
    const lastModified = rawLastModified && rawLastModified.trim() ? rawLastModified.trim() : null;
    if (!etag && !lastModified) return null;
    return { etag, lastModified };
  }

  function mergeValidator(target, current) {
    if (!target.etag && current.etag) {
      target.etag = current.etag;
    }
    if (current.lastModified) {
      target.lastModified = current.lastModified;
    }
  }

  function mergeBaselineValidator(current) {
    if (appVersion.baseline === null) {
      appVersion.baseline = { ...current };
      return;
    }
    mergeValidator(appVersion.baseline, current);
  }

  function compareAppVersionValidators(baseline, current) {
    if (baseline.etag && current.etag) {
      return {
        comparable: true,
        changed: current.etag !== baseline.etag,
        key: `etag:${current.etag}`,
      };
    }
    if (baseline.lastModified && current.lastModified) {
      return {
        comparable: true,
        changed: current.lastModified !== baseline.lastModified,
        key: `lm:${current.lastModified}`,
      };
    }
    return { comparable: false, changed: false, key: null };
  }

  function showAppUpdateBanner(validator) {
    appVersion.detected = { ...validator };
    if (appVersion.dismissed) {
      const dismissedCmp = compareAppVersionValidators(appVersion.dismissed, validator);
      if (dismissedCmp.comparable && !dismissedCmp.changed) {
        mergeValidator(appVersion.dismissed, validator);
        hideAppUpdateBanner();
        return;
      }
    }
    if (dom.appUpdateBanner) dom.appUpdateBanner.hidden = false;
  }

  function hideAppUpdateBanner() {
    if (dom.appUpdateBanner) dom.appUpdateBanner.hidden = true;
  }

  function captureAppVersion() {
    if (typeof fetch !== "function") return Promise.resolve(null);
    if (appVersion.capturePromise) return appVersion.capturePromise;
    const promise = (async () => {
      try {
        const res = await fetch("./app.js", { method: "HEAD", cache: "no-store" });
        const validator = readAppVersionValidator(res);
        if (validator && appVersion.baseline === null) {
          appVersion.baseline = validator;
        }
        return validator;
      } catch (_) {
        return null;
      } finally {
        if (appVersion.capturePromise === promise) {
          appVersion.capturePromise = null;
        }
      }
    })();
    appVersion.capturePromise = promise;
    return promise;
  }

  async function checkAppVersion() {
    if (typeof fetch !== "function" || appVersion.checking) return null;
    appVersion.checking = true;
    try {
      if (appVersion.capturePromise) {
        await appVersion.capturePromise;
      }
      const res = await fetch("./app.js", { method: "HEAD", cache: "no-store" });
      const validator = readAppVersionValidator(res);
      if (!validator) return null;
      if (appVersion.baseline === null) {
        appVersion.baseline = validator;
        return validator;
      }
      const cmp = compareAppVersionValidators(appVersion.baseline, validator);
      if (!cmp.comparable) {
        return validator;
      }
      if (!cmp.changed) {
        mergeBaselineValidator(validator);
        appVersion.detected = null;
        hideAppUpdateBanner();
        return validator;
      }
      showAppUpdateBanner(validator);
      return validator;
    } catch (_) {
      return null;
    } finally {
      appVersion.checking = false;
    }
  }

  function showError(code, message) {
    dom.body.dataset.appState = "error";
    dom.errorCode.textContent = code || "INDEX ERROR";
    if (code === "OPFS_UNAVAILABLE") {
      dom.errorTitle.textContent = "Browser OPFS storage is unavailable";
    } else if (code === "QUOTA_EXCEEDED") {
      dom.errorTitle.textContent = "Browser storage quota exceeded";
    } else if (code === "OPFS_BUSY") {
      dom.errorTitle.textContent = "Index is open in another tab";
    } else {
      dom.errorTitle.textContent = "Unable to load TreeDB index";
    }
    dom.errorMessage.textContent = message;
    dom.errorBanner.hidden = false;
    dom.hydrationPanel.hidden = true;
    setStatus("Error", "error");
    syncDebugState();
  }

  function hideError() {
    dom.errorBanner.hidden = true;
  }

  function handleHydrationProgress(msg) {
    dom.hydrationPanel.hidden = false;
    dom.statTray.hidden = true;
    dom.atlasView.hidden = true;
    dom.areaRoom.hidden = true;
    dom.feedView.hidden = true;
    dom.resultsList.textContent = "";
    dom.resultsCount.textContent = "";
    dom.resultsTiming.textContent = "";
    if (msg.phase === "downloading") {
      dom.hydrationLabel.textContent = msg.mode === "lazy-range"
        ? "Downloading TreeDB B+Tree index\u2026"
        : "Downloading TreeDB index pack\u2026";
      if (msg.total > 0) {
        const pct = Math.min(92, Math.max(4, Math.round((msg.loaded / msg.total) * 80)));
        dom.hydrationBar.style.width = `${pct}%`;
        dom.hydrationMeta.textContent = `${formatBytes(msg.loaded)} / ${formatBytes(msg.total)}`;
      } else {
        dom.hydrationBar.style.width = "35%";
        dom.hydrationMeta.textContent = msg.loaded > 0 ? formatBytes(msg.loaded) : "Streaming\u2026";
      }
      setStatus("Downloading\u2026", "syncing");
    } else if (msg.phase === "extracting") {
      dom.hydrationLabel.textContent = "Streaming archive into browser OPFS\u2026";
      if (msg.total > 0) {
        const pct = Math.min(95, Math.max(20, Math.round((msg.loaded / msg.total) * 90)));
        dom.hydrationBar.style.width = `${pct}%`;
        dom.hydrationMeta.textContent = `${formatBytes(msg.loaded)} / ${formatBytes(msg.total)} \u00b7 ${formatInt(msg.files)} files`;
      } else {
        dom.hydrationBar.style.width = "78%";
        dom.hydrationMeta.textContent = `${formatInt(msg.files)} files unpacked`;
      }
      setStatus("Unpacking OPFS\u2026", "syncing");
    } else if (msg.phase === "opening") {
      dom.hydrationLabel.textContent = msg.cached
        ? "Opening cached TreeDB index from OPFS\u2026"
        : "Opening TreeDB WASM engine\u2026";
      dom.hydrationBar.style.width = "96%";
      dom.hydrationMeta.textContent = msg.cached ? "OPFS cache hit" : "Initializing B+Tree";
      setStatus("Opening TreeDB\u2026", "syncing");
    }
  }

  // --- Manifest & Best-Effort GitHub Release Metadata ---

  async function enrichFromGitHubReleaseBestEffort() {
    // Strictly best-effort: silently degrades on HTTP 403 rate limit or offline
    // with zero console errors.
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), 4000);
    try {
      const resp = await fetch(searchConfig.urls.releaseApi, {
        headers: { Accept: "application/vnd.github+json" },
        signal: controller.signal
      });
      if (!resp.ok) return;
      const data = await resp.json();
      if (!data || typeof data !== "object") return;
      state.releaseInfo = data;
      if (data.html_url) {
        dom.headerReleaseLink.href = data.html_url;
        dom.statRelease.href = data.html_url;
      }
      if (data.published_at) {
        const dt = new Date(data.published_at);
        if (!Number.isNaN(dt.getTime())) {
          dom.statRelease.title = `Published ${dt.toLocaleString()}`;
        }
      }
    } catch (_) {
      // Intentionally silent on offline/403/CORS/timeout.
    } finally {
      clearTimeout(timer);
    }
  }

  function renderManifestStats(manifest) {
    if (!manifest) return;
    dom.statDecls.textContent = formatInt(manifest.total_decls || 0);
    dom.statFiles.textContent = formatInt(manifest.total_files || 0);
    const areaCount = Array.isArray(manifest.areas) ? manifest.areas.length : state.allAreas.length;
    dom.statAreas.textContent = formatInt(areaCount);
    dom.statMegas.textContent = formatInt(manifest.megatheorem_count || 0);

    const commit = manifest.commit_sha || "";
    dom.statCommit.textContent = shortSha(commit);
    dom.statCommit.href = commit ? `${searchConfig.urls.repo}/commit/${commit}` : searchConfig.urls.repo;
    dom.statRelease.href = state.releaseInfo?.html_url || searchConfig.urls.releaseTag;

    dom.hydrationPanel.hidden = true;
    dom.statTray.hidden = false;
  }

  // --- Hydration Lifecycle ---

  async function hydrateAndBoot({ force = false, background = false } = {}) {
    if (state.hydrating) return;
    state.hydrating = true;
    syncDebugState();
    if (!background) {
      state.ready = false;
      dom.body.dataset.appState = "hydrating";
      dom.resyncBtn.disabled = true;
      dom.searchInput.disabled = true;
      hideError();
      dom.hydrationPanel.hidden = false;
      dom.statTray.hidden = true;
      dom.atlasView.hidden = true;
      dom.areaRoom.hidden = true;
      dom.feedView.hidden = true;
      dom.resultsList.textContent = "";
      dom.resultsCount.textContent = "";
      dom.resultsTiming.textContent = "";
      dom.hydrationLabel.textContent = force ? "Re-syncing latest index pack\u2026" : "Checking local OPFS cache\u2026";
      dom.hydrationBar.style.width = "10%";
      dom.hydrationMeta.textContent = "";
      setStatus("Syncing\u2026", "syncing");
    }

    const t0 = performance.now();
    try {
      const hydrateRes = await rpc({
        op: "hydrate",
        store: searchConfig.storeName,
        manifestUrl: resolveManifestUrl(searchConfig.urls.manifest, window.location.href),
        force, background
      });
      if (background && hydrateRes.snapshot === state.manifest?.snapshot_id) {
        if (state.backgroundRefreshFailed) {
          state.backgroundRefreshFailed = false;
          setStatus(state.lastReadyStatusText || "Index Ready", "ready");
        }
        return;
      }
      state.backgroundRefreshFailed = false;

      const statsRes = await rpc({ op: "stats" });
      const mergedManifest = Object.assign({}, { snapshot_id: hydrateRes.snapshot }, hydrateRes?.manifest || {}, statsRes?.manifest || {});
      state.manifest = mergedManifest;
      state.cached = !!hydrateRes?.cached;
      state.cacheMode = hydrateRes?.mode || "full-pack";
      if (hydrateRes?.cacheStatus) {
        state.cacheStatus = hydrateRes.cacheStatus;
      }
      state.allLabs = Array.isArray(statsRes?.labs) ? statsRes.labs : (Array.isArray(mergedManifest?.labs) ? mergedManifest.labs : []);
      state.allAreas = Array.isArray(statsRes?.areas) ? statsRes.areas : [];
      state.allKinds = Array.isArray(statsRes?.kinds) ? statsRes.kinds : [];
      state.total = mergedManifest.total_decls || 0;
      state.ready = true;
      syncDebugState();
      dom.body.dataset.appState = "ready";

      const bootMs = performance.now() - t0;
      renderManifestStats(mergedManifest);
      updateOpfsTriggerMeter();
      dom.searchInput.disabled = false;
      dom.resyncBtn.disabled = false;
      const modeLabel = state.cacheMode === "lazy-range"
        ? (state.cached ? "Index Cached" : "Index Ready")
        : (state.cached ? "OPFS Cached" : "OPFS Synced");
      setStatus(`${modeLabel} \u00b7 ${formatMs(bootMs)}`, "ready");
      recordOpTelemetry(bootMs, null);

      await loadAtlas();
      renderFacets();
      syncDebugState();

      if (state.declId > 0) {
        await openDeclRoomById(state.declId, { skipUrlSync: true });
      } else if (state.paperId) {
        await openPaperDossier(state.paperId, null, { skipUrlSync: true });
      } else if (state.authorNorm) {
        await enterAuthorRoom(state.authorNorm, { skipUrlSync: true });
      } else if (state.query || state.lab || state.repo || state.kind || state.megaOnly || state.carriersOnly || state.correctionsOnly || state.forceFeed) {
        updateWorkspaceView();
        await runSearch({ resetOffset: true });
      } else if (state.area) {
        await enterAreaRoom(state.area, state.subarea, state.areaTab || "decls", { skipUrlSync: true });
      } else {
        updateWorkspaceView();
        renderAtlasView();
        loadAuthorsDirectory({ reset: true });
        if (state.dirTab !== "areas") {
          switchDirectoryTab(state.dirTab);
        }
      }
      // Non-blocking best-effort enrichment
      enrichFromGitHubReleaseBestEffort();
    } catch (err) {
      // Session.Refresh keeps the current snapshot usable on a network error.
      if (background) {
        state.backgroundRefreshFailed = true;
        checkAppVersion();
        return;
      }
      dom.resyncBtn.disabled = false;
      showError(err?.code || "WORKER_ERROR", err?.message || String(err));
      checkAppVersion();
    } finally {
      state.hydrating = false;
      syncDebugState();
    }
  }

  // --- Search & Facets ---

  function hasActiveFilters() {
    return Boolean(state.lab || state.repo || state.area || state.subarea || state.kind || state.megaOnly || state.carriersOnly || state.correctionsOnly || state.semantic || state.sort !== "relevance");
  }

  function isAtlasLandingMode() {
    return !state.query && !state.lab && !state.repo && !state.area && !state.subarea && !state.kind && !state.megaOnly && !state.carriersOnly && !state.correctionsOnly && !state.authorNorm && !state.paperId && !state.declId && !state.activeDecl && !state.forceFeed;
  }

  function isAreaRoomMode() {
    return Boolean(state.area) && !state.query && !state.lab && !state.repo && !state.kind && !state.megaOnly && !state.carriersOnly && !state.correctionsOnly && !state.authorNorm && !state.paperId && !state.declId && !state.activeDecl;
  }

  let introPage = "";

  function setIntroExpanded(expanded) {
    if (!expanded && dom.introPanel.contains(document.activeElement)) {
      dom.introToggle.focus({ preventScroll: true });
    }
    dom.introPanel.hidden = !expanded;
    dom.introToggle.setAttribute("aria-expanded", String(expanded));
  }

  dom.introToggle.addEventListener("click", () => setIntroExpanded(dom.introPanel.hidden));

  function syncWorkspaceNavActive() {
    let activeKey = "";
    let detailPage = "";
    if (state.declId > 0 || state.activeDecl) {
      detailPage = `decl:${state.declId || state.activeDecl?.name}`;
    } else if (state.paperId) {
      detailPage = `paper:${state.paperId}`;
    } else if (state.authorNorm) {
      activeKey = "authors";
      detailPage = `author:${state.authorNorm}`;
    } else if (state.area && isAreaRoomMode()) {
      activeKey = "areas";
      detailPage = `area:${state.area}/${state.subarea}`;
    } else if (isAtlasLandingMode()) {
      if (state.dirTab === "repos") activeKey = "repos";
      else if (state.dirTab === "authors") activeKey = "authors";
      else activeKey = "areas";
    } else if (state.correctionsOnly) {
      activeKey = "corrections";
    } else {
      activeKey = "search";
    }
    const navButtons = [
      [dom.wsNavAreas, "areas"],
      [dom.wsNavAuthors, "authors"],
      [dom.wsNavRepos, "repos"],
      [dom.wsNavCorrections, "corrections"],
      [dom.wsNavSearch, "search"]
    ];
    for (const [btn, key] of navButtons) {
      if (!btn) continue;
      const isActive = activeKey === key;
      btn.classList.toggle("is-active", isActive);
      if (isActive) btn.setAttribute("aria-current", "page");
      else btn.removeAttribute("aria-current");
    }

    const page = detailPage || activeKey;
    if (page !== introPage) {
      introPage = page;
      const isLanding = page === "areas";
      const toggleHadFocus = document.activeElement === dom.introToggle;
      dom.introToggle.hidden = isLanding;
      setIntroExpanded(isLanding);
      if (isLanding && toggleHadFocus) {
        dom.brandReset.focus();
      }
    }
  }

  function applyFullPageLayout(isFullPage) {
    if (dom.workspace) {
      dom.workspace.classList.toggle("workspace--fullpage", Boolean(isFullPage));
    }
    if (dom.facetRail) {
      dom.facetRail.hidden = Boolean(isFullPage);
      if (isFullPage) dom.facetRail.classList.remove("is-open");
    }
    document.body.classList.toggle("is-fullpage-room", Boolean(isFullPage));
  }

  function updateWorkspaceView() {
    if ((state.declId > 0 || state.activeDecl) && dom.declRoom) {
      applyFullPageLayout(true);
      dom.atlasView.hidden = true;
      dom.areaRoom.hidden = true;
      dom.feedView.hidden = true;
      if (dom.authorRoom) dom.authorRoom.hidden = true;
      if (dom.paperRoom) dom.paperRoom.hidden = true;
      dom.declRoom.hidden = false;
      syncWorkspaceNavActive();
      return;
    }
    if (dom.declRoom) dom.declRoom.hidden = true;
    if (state.paperId && dom.paperRoom) {
      applyFullPageLayout(true);
      dom.atlasView.hidden = true;
      dom.areaRoom.hidden = true;
      dom.feedView.hidden = true;
      if (dom.authorRoom) dom.authorRoom.hidden = true;
      dom.paperRoom.hidden = false;
      syncWorkspaceNavActive();
      return;
    }
    if (dom.paperRoom) dom.paperRoom.hidden = true;
    applyFullPageLayout(false);
    if (state.authorNorm) {
      dom.atlasView.hidden = true;
      dom.areaRoom.hidden = true;
      dom.feedView.hidden = true;
      if (dom.authorRoom) dom.authorRoom.hidden = false;
      syncWorkspaceNavActive();
      return;
    }
    if (dom.authorRoom) dom.authorRoom.hidden = true;
    renderRepoHeaderCard();
    if (isAtlasLandingMode()) {
      dom.atlasView.hidden = false;
      dom.areaRoom.hidden = true;
      dom.feedView.hidden = true;
    } else if (isAreaRoomMode()) {
      dom.atlasView.hidden = true;
      dom.areaRoom.hidden = false;
      const showDecls = state.areaTab === "decls";
      dom.areaRoomBody.hidden = showDecls;
      dom.feedView.hidden = !showDecls;
    } else {
      dom.atlasView.hidden = true;
      dom.areaRoom.hidden = true;
      dom.feedView.hidden = false;
    }
    syncWorkspaceNavActive();
  }

  function updateClearButton() {
    dom.searchClear.hidden = state.query.length === 0;
  }

  function syncUrlQuery() {
    try {
      const url = new URL(window.location.href);
      if (state.query) url.searchParams.set("q", state.query);
      else url.searchParams.delete("q");
      if (state.lab) url.searchParams.set("lab", state.lab);
      else url.searchParams.delete("lab");
      if (state.repo) url.searchParams.set("repo", state.repo);
      else url.searchParams.delete("repo");
      if (state.correctionsOnly) url.searchParams.set("corrections", "1");
      else url.searchParams.delete("corrections");
      if (state.semantic) url.searchParams.set("semantic", "1");
      else url.searchParams.delete("semantic");
      if (state.authorNorm) url.searchParams.set("author", state.authorNorm);
      else url.searchParams.delete("author");
      if (state.paperId) url.searchParams.set("paper", state.paperId);
      else url.searchParams.delete("paper");
      if (state.declId > 0) url.searchParams.set("decl", String(state.declId));
      else url.searchParams.delete("decl");
      if (state.area) url.searchParams.set("area", state.area);
      else url.searchParams.delete("area");
      if (state.subarea) url.searchParams.set("subarea", state.subarea);
      else url.searchParams.delete("subarea");
      if (isAtlasLandingMode() && state.dirTab !== "areas") url.searchParams.set("tab", state.dirTab);
      else url.searchParams.delete("tab");
      window.history.replaceState(null, "", url.toString());
    } catch (_) {
      // Ignore history errors in restricted origins.
    }
  }

  async function runSearch({ resetOffset = true } = {}) {
    if (!state.ready) return;
    if (resetOffset && (state.declId > 0 || state.activeDecl)) {
      state.declId = 0;
      state.activeDecl = null;
      syncUrlQuery();
    }
    updateWorkspaceView();
    if (isAtlasLandingMode()) {
      renderFacets();
      renderActivePills();
      renderAtlasView();
      return;
    }
    if (isAreaRoomMode() && state.areaTab !== "decls") {
      await loadAreaDetail();
      renderFacets();
      renderActivePills();
      return;
    }
    if (resetOffset) {
      state.offset = 0;
      state.selectedIndex = -1;
      state.hits = [];
      dom.resultsCount.textContent = "Searching\u2026";
      dom.resultsTiming.textContent = "";
      dom.emptyState.hidden = true;
      dom.loadMoreWrap.hidden = true;
      dom.resultsList.setAttribute("aria-busy", "true");
      dom.resultsList.innerHTML = '<div class="search-loading-state" role="status">Searching index&hellip;</div>';
      renderActivePills();
    } else if (dom.loadMoreBtn) {
      dom.loadMoreBtn.disabled = true;
      dom.loadMoreBtn.textContent = "Loading more\u2026";
    }
    const seq = ++searchSeq;
    const t0 = performance.now();

    try {
      const res = await rpc({
        op: "search",
        q: state.query,
        lab: state.lab,
        repo: state.repo,
        area: state.area,
        subarea: state.subarea,
        kind: state.kind,
        megaOnly: state.megaOnly,
        carriersOnly: state.carriersOnly,
        correctionsOnly: state.correctionsOnly,
        semantic: state.semantic,
        sort: state.sort,
        limit: PAGE_SIZE,
        offset: state.offset
      });
      if (seq !== searchSeq) return; // Latest-request-wins
      dom.resultsList.removeAttribute("aria-busy");
      if (dom.loadMoreBtn) dom.loadMoreBtn.disabled = false;

      const elapsedMs = typeof res?.elapsedMs === "number" ? res.elapsedMs : (performance.now() - t0);
      const hits = Array.isArray(res?.hits) ? res.hits : [];
      state.total = typeof res?.total === "number" ? res.total : hits.length;
      state.facets = res?.facets || null;
      state.lastElapsedMs = elapsedMs;
      state.lastSearchMode = res?.searchMode || "lexical";
      state.lastRangeTelemetry = res?.rangeTelemetry || null;
      state.hits = resetOffset ? hits : state.hits.concat(hits);

      setStatus(
        `${state.cached ? "OPFS Cached" : "OPFS Ready"} \u00b7 ${formatMs(elapsedMs)}`,
        "ready"
      );
      recordOpTelemetry(elapsedMs, state.lastRangeTelemetry);

      renderFacets();
      renderActivePills();
      renderResults(resetOffset);
      syncDebugState();
    } catch (err) {
      if (seq !== searchSeq) return;
      showError(err?.code || "SEARCH_ERROR", err?.message || String(err));
    }
  }

  function scheduleSearch() {
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      syncUrlQuery();
      runSearch({ resetOffset: true });
    }, 20);
  }

  function renderFacets() {
    dom.resetFiltersBtn.hidden = !hasActiveFilters();
    dom.sortSelect.value = state.sort;
    dom.toggleMega.checked = state.megaOnly;
    dom.toggleCarriers.checked = state.carriersOnly;

    const facets = state.facets || {};
    dom.countMega.textContent = formatInt(facets.megatheorems ?? state.manifest?.megatheorem_count ?? 0);
    const carriersCount = facets.carriers ?? 0;
    dom.countCarriers.textContent = formatInt(carriersCount);
    if (dom.toggleCarriersRow) {
      dom.toggleCarriersRow.hidden = carriersCount === 0 && !state.carriersOnly;
    }

    // AI Labs (disjunctive counts)
    const labItems = Array.isArray(facets.labs) && facets.labs.length > 0 ? facets.labs : state.allLabs;
    if (dom.labFacetGroup && dom.labFacets) {
      dom.labFacetGroup.hidden = !labItems || labItems.length === 0;
      dom.labFacets.textContent = "";
      for (const item of labItems) {
        const btn = document.createElement("button");
        btn.type = "button";
        btn.className = "facet-chip" + (state.lab === item.name ? " is-active" : "");
        btn.setAttribute("aria-pressed", String(state.lab === item.name));
        const label = document.createElement("span");
        label.textContent = item.name;
        const cnt = document.createElement("span");
        cnt.className = "facet-chip-count tabular";
        cnt.textContent = formatInt(item.count);
        btn.append(label, cnt);
        btn.addEventListener("click", () => {
          state.lab = state.lab === item.name ? "" : item.name;
          syncUrlQuery();
          runSearch({ resetOffset: true });
        });
        dom.labFacets.appendChild(btn);
      }
    }

    const allRepos = Array.isArray(state.manifest?.repos) ? state.manifest.repos : [];
    if (dom.repoFacetGroup && dom.repoSelect) {
      dom.repoFacetGroup.hidden = allRepos.length <= 1;
      if (dom.repoSelect.options.length <= 1 && allRepos.length > 0) {
        for (const r of allRepos) {
          const opt = document.createElement("option");
          opt.value = r.repo;
          opt.textContent = `${r.repo} (${formatInt(r.decls)})`;
          dom.repoSelect.appendChild(opt);
        }
      }
      dom.repoSelect.value = state.repo || "";
    }
    const corrCount = Number(state.manifest?.correction_count || 0);
    if (dom.correctionsFacetGroup && dom.toggleCorrections && dom.countCorrections) {
      dom.correctionsFacetGroup.hidden = corrCount === 0 && !state.correctionsOnly;
      dom.toggleCorrections.checked = state.correctionsOnly;
      dom.countCorrections.textContent = formatInt(corrCount);
    }
    if (dom.toggleSemantic) {
      dom.toggleSemantic.checked = state.semantic;
    }

    // Declaration kinds
    const kindItems = Array.isArray(facets.kinds) && facets.kinds.length > 0 ? facets.kinds : state.allKinds;
    dom.kindFacets.textContent = "";
    for (const item of kindItems) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "facet-chip" + (state.kind === item.name ? " is-active" : "");
      btn.setAttribute("aria-pressed", String(state.kind === item.name));

      const label = document.createElement("span");
      label.textContent = item.name;
      const cnt = document.createElement("span");
      cnt.className = "facet-chip-count tabular";
      cnt.textContent = formatInt(item.count);
      btn.append(label, cnt);

      btn.addEventListener("click", () => {
        state.kind = state.kind === item.name ? "" : item.name;
        runSearch({ resetOffset: true });
      });
      dom.kindFacets.appendChild(btn);
    }

    // Mathematical areas (disjunctive counts from backend; fall back to manifest counts on initial Atlas view)
    const hasFacetAreas = Array.isArray(facets.areas);
    const facetAreaMap = new Map();
    if (hasFacetAreas) {
      for (const a of facets.areas) facetAreaMap.set(a.name, a.count);
    }
    const baseAreas = state.allAreas.length > 0 ? state.allAreas : (facets.areas || []);
    const hasNarrowFilter = Boolean(state.query || state.kind || state.megaOnly || state.carriersOnly);
    const mergedAreas = baseAreas
      .map(a => ({ name: a.name, count: hasFacetAreas ? (facetAreaMap.get(a.name) ?? 0) : (a.count ?? 0) }))
      .filter(a => !hasNarrowFilter || a.count > 0 || a.name === state.area)
      .sort((a, b) => {
        if (a.name === state.area) return -1;
        if (b.name === state.area) return 1;
        if (b.count !== a.count) return b.count - a.count;
        return a.name.localeCompare(b.name);
      });

    dom.areaFacets.textContent = "";
    for (const item of mergedAreas) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "area-btn" + (state.area === item.name ? " is-active" : "");
      btn.setAttribute("aria-pressed", String(state.area === item.name));

      const nameSpan = document.createElement("span");
      nameSpan.className = "area-btn-name";
      const displayArea = humanizeArea(item.name);
      nameSpan.textContent = displayArea;
      nameSpan.title = displayArea;

      const countSpan = document.createElement("span");
      countSpan.className = "facet-count tabular";
      countSpan.textContent = formatInt(item.count);

      btn.append(nameSpan, countSpan);
      btn.addEventListener("click", () => {
        if (state.area === item.name) {
          state.area = "";
          state.subarea = "";
          syncUrlQuery();
          runSearch({ resetOffset: true });
        } else if (!state.query && !state.lab && !state.kind && !state.megaOnly && !state.carriersOnly) {
          enterAreaRoom(item.name, "", "decls");
        } else {
          state.area = item.name;
          state.subarea = "";
          syncUrlQuery();
          runSearch({ resetOffset: true });
        }
      });
      dom.areaFacets.appendChild(btn);
    }
  }

  function renderActivePills() {
    dom.activeFilterPills.textContent = "";
    const pills = [];
    if (state.lab) {
      pills.push({
        label: `Lab: ${state.lab}`,
        clear: () => {
          state.lab = "";
          syncUrlQuery();
        }
      });
    }
    if (state.area) {
      pills.push({
        label: `Area: ${state.area}`,
        clear: () => {
          state.area = "";
          state.subarea = "";
          syncUrlQuery();
        }
      });
    }
    if (state.subarea) {
      pills.push({
        label: `Subtopic: ${state.subarea}`,
        clear: () => {
          state.subarea = "";
          syncUrlQuery();
        }
      });
    }
    if (state.kind) pills.push({ label: `Kind: ${state.kind}`, clear: () => { state.kind = ""; } });
    if (state.megaOnly) pills.push({ label: "Megatheorems", clear: () => { state.megaOnly = false; } });
    if (state.carriersOnly) pills.push({ label: "Carriers", clear: () => { state.carriersOnly = false; } });
    if (state.semantic) {
      pills.push({
        label: "Semantic (Potion-8M)",
        clear: () => {
          state.semantic = false;
          syncUrlQuery();
        }
      });
    }

    for (const p of pills) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "active-pill";
      btn.textContent = `${p.label} \u00d7`;
      btn.addEventListener("click", () => {
        p.clear();
        runSearch({ resetOffset: true });
      });
      dom.activeFilterPills.appendChild(btn);
    }
  }

  function buildClickableBreadcrumb(hit) {
    const crumb = document.createElement("div");
    crumb.className = "card-breadcrumb";
    const items = [];
    if (hit.area) {
      const displayArea = humanizeArea(hit.area);
      items.push({
        label: displayArea,
        title: `Open ${displayArea} Area Room`,
        onClick: () => enterAreaRoom(hit.area, "", "decls")
      });
    }
    if (hit.subarea) {
      const displaySub = humanizeArea(hit.subarea);
      items.push({
        label: displaySub,
        title: `Filter to ${humanizeArea(hit.area || "")} / ${displaySub}`,
        onClick: () => enterAreaRoom(hit.area || "", hit.subarea, "decls")
      });
    }
    if (hit.module) {
      items.push({
        label: hit.module,
        title: `Search declarations in ${hit.module}`,
        onClick: () => {
          state.query = hit.module;
          state.area = "";
          state.subarea = "";
          state.forceFeed = true;
          dom.searchInput.value = hit.module;
          updateClearButton();
          syncUrlQuery();
          runSearch({ resetOffset: true });
        }
      });
    }
    items.forEach((it, idx) => {
      if (idx > 0) {
        const dot = document.createElement("span");
        dot.className = "crumb-dot";
        dot.setAttribute("aria-hidden", "true");
        dot.textContent = "\u00b7";
        crumb.appendChild(dot);
      }
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "crumb-chip";
      btn.textContent = it.label;
      btn.title = it.title;
      btn.addEventListener("click", e => {
        e.stopPropagation();
        it.onClick();
      });
      crumb.appendChild(btn);
    });
    return crumb;
  }

  function buildResultCard(hit, index, { selectable = true, spotlight = false } = {}) {
    const card = document.createElement("article");
    card.className = "result-card"
      + (spotlight ? " result-card--spotlight" : "")
      + (selectable && index === state.selectedIndex ? " is-selected" : "");
    if (selectable) {
      card.setAttribute("role", "option");
      card.setAttribute("aria-selected", String(index === state.selectedIndex));
      card.dataset.index = String(index);
    }
    card.tabIndex = 0;

    const top = document.createElement("div");
    top.className = "card-top";

    const badges = document.createElement("div");
    badges.className = "card-badges";
    const kindKey = String(hit.kind || "decl").toLowerCase();
    if (kindKey === "megatheorem") {
      badges.appendChild(makeBadge("megatheorem", "badge--mega"));
    } else {
      badges.appendChild(makeBadge(hit.kind || "decl", `badge--kind-${kindKey}`));
      if (hit.mega) {
        badges.appendChild(makeBadge("megatheorem", "badge--mega"));
      }
    }
    if (hit.lab) {
      const labShort = hit.lab === "Google DeepMind" ? "DeepMind" : hit.lab;
      badges.appendChild(makeBadge(labShort, "badge--lab"));
    }
    if (spotlight && hit.area && !hit.mega) {
      const areaBadge = document.createElement("button");
      areaBadge.type = "button";
      areaBadge.className = "badge badge--clickable";
      areaBadge.textContent = humanizeArea(hit.area);
      areaBadge.title = `Explore ${humanizeArea(hit.area)}`;
      areaBadge.addEventListener("click", e => {
        e.stopPropagation();
        enterAreaRoom(hit.area, "", "decls");
      });
      badges.appendChild(areaBadge);
    }
    top.appendChild(badges);

    if (hit.line) {
      const loc = document.createElement("span");
      loc.className = "card-location tabular";
      loc.textContent = `L${hit.line}`;
      top.appendChild(loc);
    }

    const nameEl = document.createElement("h3");
    nameEl.className = "card-name";
    if (hit.kind === "manuscript" && /\$|\\\(/u.test(String(hit.name || ""))) {
      appendMathTitle(nameEl, hit.name || hit.short || "");
    } else {
      appendLeanIdent(nameEl, hit.name || hit.short || "", spotlight ? "" : state.query);
    }

    const crumb = buildClickableBreadcrumb(hit);
    card.append(top, nameEl, crumb);

    if (Array.isArray(hit.refs) && hit.refs.length > 0) {
      const citeRow = document.createElement("div");
      citeRow.className = "card-citation-row";
      const citeBtn = document.createElement("a");
      citeBtn.href = "#";
      citeBtn.className = "card-citation-link";
      citeBtn.textContent = formatShortCitation(hit.refs[0], hit.refs.length);
      citeBtn.title = "Open Paper Dossier";
      citeBtn.addEventListener("click", e => {
        e.preventDefault();
        e.stopPropagation();
        openPaperDossierFromRef(hit.refs[0]);
      });
      citeRow.appendChild(citeBtn);
      card.appendChild(citeRow);
    }

    if (hit.sig) {
      const sigPre = document.createElement("pre");
      sigPre.className = "card-sig";
      renderLeanSignature(sigPre, hit.sig);
      card.appendChild(sigPre);
    }

    if (hit.doc) {
      const docP = document.createElement("p");
      docP.className = "card-doc";
      appendFormattedDoc(docP, hit.doc, spotlight ? "" : state.query);
      card.appendChild(docP);
    }

    const openHit = () => {
      if (selectable) setSelectedIndex(index, false);
      if (hit.kind === "manuscript" && Array.isArray(hit.refs) && hit.refs.length > 0 && hit.refs[0].paper_id) {
        openPaperDossier(hit.refs[0].paper_id, {
          id: hit.refs[0].paper_id,
          title: hit.refs[0].title || hit.name,
          authors: hit.refs[0].authors || hit.lab,
          year: hit.refs[0].year || 0,
          url: hit.refs[0].url || hit.url,
          area: hit.area,
          repo: hit.repo,
          has_correction: hit.has_correction,
          correction_note: hit.correction_note
        });
      } else {
        openDeclRoom(hit, { fromPaper: state.paperId ? state.activePaper : null });
      }
    };
    card.addEventListener("click", openHit);
    card.addEventListener("keydown", e => {
      if (e.key === "Enter" || e.key === " ") {
        e.preventDefault();
        openHit();
      }
    });

    return card;
  }

  function formatTimingLine() {
    if (state.lastElapsedMs === null) return "";
    const modeTag = state.lastSearchMode === "hybrid"
      ? "Hybrid (Lexical + Potion-8M)"
      : state.lastSearchMode === "semantic"
        ? "Semantic (Potion-8M Vector)"
        : "TreeDB WASM";
    const base = `in ${formatMs(state.lastElapsedMs)} \u00b7 ${modeTag}`;
    if (state.cacheMode !== "lazy-range") {
      return `${base} OPFS`;
    }
    const tele = state.lastRangeTelemetry;
    if (!tele) return `${base} \u00b7 Index local`;
    const parts = [base];
    if (tele.misses > 0) {
      parts.push(`${formatInt(tele.misses)} Range ${tele.misses === 1 ? "fetch" : "fetches"}`);
    }
    if (tele.hits > 0) {
      parts.push(`${formatInt(tele.hits)} OPFS ${tele.hits === 1 ? "hit" : "hits"}`);
    }
    if (tele.misses === 0 && tele.hits === 0) {
      parts.push("Index local");
    }
    return parts.join(" \u00b7 ");
  }

  function renderResults(resetOffset) {
    const noun = state.total === 1 ? "result" : "results";
    dom.resultsCount.textContent = `${formatInt(state.total)} ${noun}`;
    dom.resultsTiming.textContent = formatTimingLine();

    if (resetOffset) {
      dom.resultsList.textContent = "";
    }

    if (state.hits.length === 0) {
      dom.emptyState.hidden = false;
      dom.loadMoreWrap.hidden = true;
      return;
    }

    dom.emptyState.hidden = true;
    const startIdx = resetOffset ? 0 : dom.resultsList.children.length;
    const frag = document.createDocumentFragment();
    for (let i = startIdx; i < state.hits.length; i++) {
      frag.appendChild(buildResultCard(state.hits[i], i));
    }
    dom.resultsList.appendChild(frag);

    const remaining = state.total - state.hits.length;
    if (remaining > 0) {
      dom.loadMoreWrap.hidden = false;
      dom.loadMoreBtn.textContent = `Load more (${formatInt(remaining)} remaining)`;
    } else {
      dom.loadMoreWrap.hidden = true;
    }
  }

  function setSelectedIndex(idx, scrollIntoView = true) {
    if (state.hits.length === 0) {
      state.selectedIndex = -1;
      return;
    }
    const clamped = Math.max(0, Math.min(state.hits.length - 1, idx));
    const prev = dom.resultsList.children[state.selectedIndex];
    if (prev) {
      prev.classList.remove("is-selected");
      prev.setAttribute("aria-selected", "false");
    }
    state.selectedIndex = clamped;
    const next = dom.resultsList.children[clamped];
    if (next) {
      next.classList.add("is-selected");
      next.setAttribute("aria-selected", "true");
      if (scrollIntoView) {
        next.scrollIntoView({ block: "nearest" });
      }
    }
  }

  // --- Atlas of PaperLib & Area Room ---

  async function loadAtlas() {
    if (!state.ready) return;
    const t0 = performance.now();
    try {
      const res = await rpc({ op: "atlas" });
      const elapsedMs = typeof res?.elapsedMs === "number" ? res.elapsedMs : (performance.now() - t0);
      if (res?.rangeTelemetry) {
        recordOpTelemetry(elapsedMs, res.rangeTelemetry);
      }
      const areas = Array.isArray(res?.areas) ? res.areas : [];
      let featured = Array.isArray(res?.featured) ? res.featured : [];
      if (featured.length === 0) {
        // Fallback spotlight if fixture has no curated featured list
        const fb = await rpc({ op: "search", megaOnly: true, limit: 6, offset: 0 }).catch(() => null);
        if (fb && Array.isArray(fb.hits) && fb.hits.length > 0) {
          featured = fb.hits;
        } else {
          const fb2 = await rpc({ op: "search", limit: 6, offset: 0 }).catch(() => null);
          if (fb2 && Array.isArray(fb2.hits)) featured = fb2.hits;
        }
      }
      state.atlas = { areas, featured };
    } catch (_) {
      // Graceful fallback for older WASM builds without the atlas op
      const fallbackAreas = state.allAreas.map(a => ({
        name: a.name,
        description: "",
        decls: a.count || 0,
        files: 0,
        megatheorems: 0,
        papers: 0,
        subareas: []
      }));
      let featured = [];
      const fb = await rpc({ op: "search", megaOnly: true, limit: 6, offset: 0 }).catch(() => null);
      if (fb && Array.isArray(fb.hits) && fb.hits.length > 0) {
        featured = fb.hits;
      } else {
        const fb2 = await rpc({ op: "search", limit: 6, offset: 0 }).catch(() => null);
        if (fb2 && Array.isArray(fb2.hits)) featured = fb2.hits;
      }
      state.atlas = { areas: fallbackAreas, featured };
    }

    state.atlasAreaMap.clear();
    for (const a of (state.atlas?.areas || [])) {
      state.atlasAreaMap.set(a.name, a);
    }
  }

  function renderAtlasView() {
    const atlas = state.atlas;
    if (!atlas) return;

    // 1. Featured Theorems removed from homepage per user preference (homepage is a pure directory of indexes).
    if (dom.atlasSpotlightSection) {
      dom.atlasSpotlightSection.hidden = true;
    }

    // 2. Mathematical Areas Index Grid (sorted by count, paginated 12 per page)
    const areas = Array.isArray(atlas.areas) ? atlas.areas : [];
    const totalPapers = areas.reduce((s, a) => s + (Number(a.papers) || 0), 0);
    const totalRepos = Array.isArray(state.manifest?.repos) ? state.manifest.repos.length : 0;
    const totalAuthors = Number(state.manifest?.author_count || 0);
    const totalCorr = Number(state.manifest?.correction_count || 0);
    if (dom.dirCountAreas) dom.dirCountAreas.textContent = formatInt(areas.length);
    if (dom.dirCountRepos) dom.dirCountRepos.textContent = formatInt(totalRepos);
    if (dom.dirCountAuthors) dom.dirCountAuthors.textContent = totalAuthors > 0 ? formatInt(totalAuthors) : "";
    if (dom.dirCountCorrections) dom.dirCountCorrections.textContent = totalCorr > 0 ? formatInt(totalCorr) : "";
    if (dom.openSourcesDrawerBtn && totalRepos > 0) {
      dom.openSourcesDrawerBtn.textContent = `${formatInt(totalRepos)} public frontier math repos`;
    }

    // Populate Author Area Filter dropdown from Atlas areas (sorted by count desc)
    if (dom.authorAreaFilter && dom.authorAreaFilter.options.length <= 1 && areas.length > 0) {
      for (const a of areas.slice(0, 40)) {
        const opt = document.createElement("option");
        opt.value = a.name;
        opt.textContent = a.name;
        dom.authorAreaFilter.appendChild(opt);
      }
    }

    const AREAS_PER_PAGE = 12;
    const totalAreaPages = Math.max(1, Math.ceil(areas.length / AREAS_PER_PAGE));
    if (state.areasPage >= totalAreaPages) state.areasPage = totalAreaPages - 1;
    if (state.areasPage < 0) state.areasPage = 0;
    const pageStart = state.areasPage * AREAS_PER_PAGE;
    const visibleAreas = areas.slice(pageStart, pageStart + AREAS_PER_PAGE);

    if (dom.areasPager && dom.areasPageInfo && dom.areasPrevBtn && dom.areasNextBtn) {
      dom.areasPager.hidden = totalAreaPages <= 1;
      dom.areasPageInfo.textContent = `Page ${state.areasPage + 1} / ${totalAreaPages} (${formatInt(areas.length)} areas)`;
      dom.areasPrevBtn.disabled = state.areasPage <= 0;
      dom.areasNextBtn.disabled = state.areasPage >= totalAreaPages - 1;
    }

    dom.atlasAreasGrid.textContent = "";
    const gridFrag = document.createDocumentFragment();
    for (const area of visibleAreas) {
      const card = document.createElement("article");
      card.className = "atlas-area-card";
      card.tabIndex = 0;

      const head = document.createElement("div");
      head.className = "atlas-area-head";
      const title = document.createElement("h3");
      title.className = "atlas-area-title";
      title.textContent = area.name;
      const arrow = document.createElement("span");
      arrow.className = "atlas-area-arrow";
      arrow.setAttribute("aria-hidden", "true");
      arrow.textContent = "\u2192";
      head.append(title, arrow);
      card.appendChild(head);

      if (area.description) {
        const desc = document.createElement("p");
        desc.className = "atlas-area-desc";
        desc.textContent = area.description;
        card.appendChild(desc);
      }

      const kpis = document.createElement("div");
      kpis.className = "atlas-area-kpis tabular";
      const kpiItems = [];
      if (area.papers > 0) kpiItems.push(`${formatInt(area.papers)} ${area.papers === 1 ? "paper" : "papers"}`);
      if (area.megatheorems > 0) kpiItems.push(`${formatInt(area.megatheorems)} megas`);
      if (area.decls > 0) kpiItems.push(`${formatInt(area.decls)} decls`);
      kpis.textContent = kpiItems.join(" \u00b7 ");
      card.appendChild(kpis);

      const subareas = Array.isArray(area.subareas) ? area.subareas.slice(0, 3) : [];
      if (subareas.length > 0) {
        const pillsWrap = document.createElement("div");
        pillsWrap.className = "atlas-subtopic-pills";
        for (const sub of subareas) {
          const pill = document.createElement("button");
          pill.type = "button";
          pill.className = "subtopic-pill";
          pill.textContent = sub.name;
          pill.title = `Explore ${area.name} / ${sub.name}`;
          pill.addEventListener("click", e => {
            e.stopPropagation();
            enterAreaRoom(area.name, sub.name, "decls");
          });
          pillsWrap.appendChild(pill);
        }
        card.appendChild(pillsWrap);
      }

      card.addEventListener("click", () => enterAreaRoom(area.name, "", "decls"));
      card.addEventListener("keydown", e => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          enterAreaRoom(area.name, "", "decls");
        }
      });
      gridFrag.appendChild(card);
    }
    dom.atlasAreasGrid.appendChild(gridFrag);
  }

  async function enterAreaRoom(areaName, subareaName = "", tab = "decls", { skipUrlSync = false } = {}) {
    state.declId = 0;
    state.activeDecl = null;
    state.paperId = "";
    state.query = "";
    state.kind = "";
    state.megaOnly = false;
    state.carriersOnly = false;
    state.forceFeed = false;
    state.area = areaName || "";
    state.subarea = subareaName || "";
    state.areaTab = tab || "papers";
    dom.searchInput.value = "";
    updateClearButton();
    if (!skipUrlSync) syncUrlQuery();
    updateWorkspaceView();
    renderFacets();
    renderActivePills();

    if (!state.area) {
      renderAtlasView();
      return;
    }

    await loadAreaDetail();
    if (state.areaTab === "decls") {
      await runSearch({ resetOffset: true });
    }
  }

  async function loadAreaDetail() {
    if (!state.ready || !state.area) return;
    const seq = ++areaSeq;
    const t0 = performance.now();
    renderAreaDossierHeader();
    dom.areaRoomBody.textContent = "";
    const loadingDiv = document.createElement("div");
    loadingDiv.className = "source-status";
    loadingDiv.textContent = `Loading ${state.area}${state.subarea ? ` / ${state.subarea}` : ""}\u2026`;
    dom.areaRoomBody.appendChild(loadingDiv);

    try {
      const res = await rpc({
        op: "areaDetail",
        lab: state.lab,
        area: state.area,
        subarea: state.subarea || ""
      });
      if (seq !== areaSeq) return;
      const elapsedMs = typeof res?.elapsedMs === "number" ? res.elapsedMs : (performance.now() - t0);
      state.areaDetail = res || { papers: [], landmarks: [] };
      setStatus(`${state.cached ? "OPFS Cached" : "OPFS Ready"} \u00b7 ${formatMs(elapsedMs)}`, "ready");
      recordOpTelemetry(elapsedMs, res?.rangeTelemetry || null);
      renderAreaDossierHeader();
      renderAreaRoomBody();
    } catch (_) {
      if (seq !== areaSeq) return;
      // Fallback for older WASM builds without areaDetail
      const megaRes = await rpc({
        op: "search",
        lab: state.lab,
        area: state.area,
        subarea: state.subarea || "",
        megaOnly: true,
        limit: 25,
        offset: 0
      }).catch(() => ({ hits: [] }));
      state.areaDetail = {
        area: state.atlasAreaMap.get(state.area) || { name: state.area },
        papers: [],
        landmarks: Array.isArray(megaRes?.hits) ? megaRes.hits : []
      };
      renderAreaDossierHeader();
      renderAreaRoomBody();
    }
  }

  function renderAreaDossierHeader() {
    const areaMeta = state.areaDetail?.area || state.atlasAreaMap.get(state.area) || { name: state.area };
    const subareas = Array.isArray(areaMeta.subareas)
      ? areaMeta.subareas
      : (state.atlasAreaMap.get(state.area)?.subareas || []);

    // Interactive Breadcrumb
    dom.areaBreadcrumb.textContent = "";
    const backBtn = document.createElement("button");
    backBtn.type = "button";
    backBtn.className = "crumb-link";
    backBtn.textContent = "\u2190 All Areas";
    backBtn.addEventListener("click", () => {
      state.area = "";
      state.subarea = "";
      state.forceFeed = false;
      syncUrlQuery();
      updateWorkspaceView();
      renderFacets();
      renderActivePills();
      renderAtlasView();
    });
    dom.areaBreadcrumb.appendChild(backBtn);

    const sep1 = document.createElement("span");
    sep1.className = "crumb-sep";
    sep1.textContent = "/";
    dom.areaBreadcrumb.appendChild(sep1);

    if (state.subarea) {
      const areaBtn = document.createElement("button");
      areaBtn.type = "button";
      areaBtn.className = "crumb-link";
      areaBtn.textContent = state.area;
      areaBtn.addEventListener("click", () => enterAreaRoom(state.area, "", state.areaTab));
      dom.areaBreadcrumb.appendChild(areaBtn);

      const sep2 = document.createElement("span");
      sep2.className = "crumb-sep";
      sep2.textContent = "/";
      dom.areaBreadcrumb.appendChild(sep2);

      const subSpan = document.createElement("span");
      subSpan.className = "crumb-current";
      subSpan.textContent = state.subarea;
      dom.areaBreadcrumb.appendChild(subSpan);
    } else {
      const areaSpan = document.createElement("span");
      areaSpan.className = "crumb-current";
      areaSpan.textContent = state.area;
      dom.areaBreadcrumb.appendChild(areaSpan);
    }

    dom.areaTitle.textContent = state.subarea ? `${state.area} \u2014 ${state.subarea}` : state.area;
    dom.areaDescription.textContent = areaMeta.description || state.atlasAreaMap.get(state.area)?.description || "";
    dom.areaDescription.hidden = !dom.areaDescription.textContent;

    // KPI pills
    const activeSubMeta = state.subarea ? subareas.find(s => s.name === state.subarea) : null;
    const papersCount = state.areaDetail?.papers
      ? state.areaDetail.papers.length
      : (activeSubMeta?.papers ?? areaMeta.papers ?? 0);
    const megasCount = activeSubMeta?.megatheorems ?? areaMeta.megatheorems ?? (state.areaDetail?.landmarks?.length || 0);
    const declsCount = activeSubMeta?.decls ?? areaMeta.decls ?? 0;

    dom.areaKpis.textContent = "";
    const kpiList = [
      `${formatInt(papersCount)} ${papersCount === 1 ? "paper" : "papers"}`,
      `${formatInt(megasCount)} megatheorems`,
      `${formatInt(subareas.length)} subtopics`,
      `${formatInt(declsCount)} declarations`
    ];
    for (const text of kpiList) {
      const pill = document.createElement("span");
      pill.className = "kpi-pill";
      pill.textContent = text;
      dom.areaKpis.appendChild(pill);
    }

    // Clickable L2 Subtopic Hub Strip
    dom.areaSubtopicsStrip.textContent = "";
    if (subareas.length > 0) {
      const allBtn = document.createElement("button");
      allBtn.type = "button";
      allBtn.className = "subtopic-pill" + (!state.subarea ? " is-active" : "");
      allBtn.textContent = "All subtopics";
      allBtn.addEventListener("click", () => {
        if (!state.subarea) return;
        enterAreaRoom(state.area, "", state.areaTab);
      });
      dom.areaSubtopicsStrip.appendChild(allBtn);

      for (const sub of subareas) {
        const btn = document.createElement("button");
        btn.type = "button";
        btn.className = "subtopic-pill" + (state.subarea === sub.name ? " is-active" : "");
        const nm = document.createElement("span");
        nm.textContent = sub.name;
        const ct = document.createElement("span");
        ct.className = "subtopic-pill-count tabular";
        ct.textContent = `(${formatInt(sub.decls || 0)})`;
        btn.append(nm, ct);
        btn.addEventListener("click", () => {
          const nextSub = state.subarea === sub.name ? "" : sub.name;
          enterAreaRoom(state.area, nextSub, state.areaTab);
        });
        dom.areaSubtopicsStrip.appendChild(btn);
      }
    }

    // Room Switcher: All Declarations first; hide empty Cited Papers / Subtopics tabs.
    const tabs = [
      { id: "decls", label: "All Declarations", count: declsCount }
    ];
    if (subareas.length > 0) {
      tabs.push({ id: "subtopics", label: "Subtopics", count: subareas.length });
    }
    if (papersCount > 0) {
      tabs.push({ id: "papers", label: "Cited Papers", count: papersCount });
    }
    if (!tabs.some(t => t.id === state.areaTab)) {
      state.areaTab = "decls";
    }
    dom.areaRoomTabs.textContent = "";
    for (const t of tabs) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.role = "tab";
      btn.className = "room-tab" + (state.areaTab === t.id ? " is-active" : "");
      btn.setAttribute("aria-selected", String(state.areaTab === t.id));
      const lbl = document.createElement("span");
      lbl.textContent = t.label;
      const cnt = document.createElement("span");
      cnt.className = "room-tab-count tabular";
      cnt.textContent = formatInt(t.count);
      btn.append(lbl, cnt);
      btn.addEventListener("click", () => {
        if (state.areaTab === t.id) return;
        state.areaTab = t.id;
        updateWorkspaceView();
        renderAreaDossierHeader();
        if (t.id === "decls") {
          runSearch({ resetOffset: true });
        } else {
          renderAreaRoomBody();
        }
      });
      dom.areaRoomTabs.appendChild(btn);
    }
  }

  function renderAreaRoomBody() {
    if (state.areaTab === "decls") {
      dom.areaRoomBody.hidden = true;
      return;
    }
    dom.areaRoomBody.hidden = false;
    dom.areaRoomBody.textContent = "";

    const detail = state.areaDetail || { papers: [], landmarks: [] };

    if (state.areaTab === "papers") {
      const papers = Array.isArray(detail.papers) ? detail.papers : [];
      if (papers.length === 0) {
        const empty = document.createElement("div");
        empty.className = "tactile-card empty-state";
        const h3 = document.createElement("h3");
        h3.textContent = "No indexed papers in this view";
        const p = document.createElement("p");
        p.textContent = "Explore the formalized declarations or landmarks in this area instead.";
        const btn = document.createElement("button");
        btn.type = "button";
        btn.className = "tactile-btn tactile-btn--primary tactile-btn--sm";
        btn.textContent = "View All Declarations";
        btn.addEventListener("click", () => {
          state.areaTab = "decls";
          updateWorkspaceView();
          renderAreaDossierHeader();
          runSearch({ resetOffset: true });
        });
        empty.append(h3, p, btn);
        dom.areaRoomBody.appendChild(empty);
        return;
      }

      const list = document.createElement("div");
      list.className = "paper-list";
      for (const paper of papers) {
        const card = document.createElement("article");
        card.className = "paper-card";
        card.tabIndex = 0;

        const title = document.createElement("h3");
        title.className = "paper-card-title";
        appendMathTitle(title, paper.title || paper.doi || paper.id || "Formalized Paper");

        const meta = document.createElement("p");
        meta.className = "paper-card-meta";
        const metaText = [formatShortAuthors(paper.authors), paper.year ? String(paper.year) : ""].filter(Boolean).join(" \u00b7 ");
        if (metaText) meta.appendChild(document.createTextNode(metaText));
        const extUrl = normalizeRefUrl(paper);
        if (extUrl) {
          if (metaText) meta.appendChild(document.createTextNode(" \u00b7 "));
          const a = document.createElement("a");
          a.className = "link-action";
          a.href = extUrl;
          a.target = "_blank";
          a.rel = "noopener noreferrer";
          a.textContent = paper.doi || "Original Paper \u2197";
          a.addEventListener("click", e => e.stopPropagation());
          meta.appendChild(a);
        }

        card.append(title, meta);

        const subs = Array.isArray(paper.subareas) ? paper.subareas : [];
        if (subs.length > 0) {
          const subRow = document.createElement("div");
          subRow.className = "atlas-subtopic-pills";
          for (const sub of subs.slice(0, 5)) {
            const pill = document.createElement("button");
            pill.type = "button";
            pill.className = "subtopic-pill" + (state.subarea === sub ? " is-active" : "");
            pill.textContent = sub;
            pill.addEventListener("click", e => {
              e.stopPropagation();
              enterAreaRoom(state.area, sub, "decls");
            });
            subRow.appendChild(pill);
          }
          card.appendChild(subRow);
        }

        const footer = document.createElement("div");
        footer.className = "paper-card-footer";

        const stats = document.createElement("div");
        stats.className = "paper-card-stats tabular";
        stats.appendChild(makeBadge(`${formatInt(paper.decls || 0)} declarations formalized`, "badge--kind-def"));
        if ((paper.megatheorems || 0) > 0) {
          stats.appendChild(makeBadge(`${formatInt(paper.megatheorems)} megatheorem${paper.megatheorems === 1 ? "" : "s"}`, "badge--mega"));
        }

        const spineBtn = document.createElement("button");
        spineBtn.type = "button";
        spineBtn.className = "tactile-btn tactile-btn--secondary tactile-btn--sm";
        spineBtn.textContent = "View Formalized Spine \u2192";
        spineBtn.addEventListener("click", e => {
          e.stopPropagation();
          openPaperDossier(paper.id, paper);
        });

        footer.append(stats, spineBtn);
        card.appendChild(footer);

        card.addEventListener("click", () => openPaperDossier(paper.id, paper));
        card.addEventListener("keydown", e => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            openPaperDossier(paper.id, paper);
          }
        });
        list.appendChild(card);
      }
      dom.areaRoomBody.appendChild(list);
      return;
    }

    if (state.areaTab === "landmarks") {
      const landmarks = Array.isArray(detail.landmarks) ? detail.landmarks : [];
      if (landmarks.length === 0) {
        const empty = document.createElement("div");
        empty.className = "tactile-card empty-state";
        const h3 = document.createElement("h3");
        h3.textContent = "No megatheorems in this slice";
        const p = document.createElement("p");
        p.textContent = "Try selecting All subtopics or browsing All Declarations.";
        empty.append(h3, p);
        dom.areaRoomBody.appendChild(empty);
        return;
      }
      const list = document.createElement("div");
      list.className = "results-list";
      landmarks.forEach((decl, i) => {
        list.appendChild(buildResultCard(decl, i, { selectable: false }));
      });
      dom.areaRoomBody.appendChild(list);
      return;
    }

    if (state.areaTab === "subtopics") {
      const areaMeta = detail.area || state.atlasAreaMap.get(state.area) || {};
      const subareas = Array.isArray(areaMeta.subareas)
        ? areaMeta.subareas
        : (state.atlasAreaMap.get(state.area)?.subareas || []);
      if (subareas.length === 0) {
        const empty = document.createElement("div");
        empty.className = "tactile-card empty-state";
        const h3 = document.createElement("h3");
        h3.textContent = "No L2 subtopics listed";
        empty.append(h3);
        dom.areaRoomBody.appendChild(empty);
        return;
      }
      const grid = document.createElement("div");
      grid.className = "subtopics-grid";
      for (const sub of subareas) {
        const btn = document.createElement("button");
        btn.type = "button";
        btn.className = "subtopic-hub-card";
        const nm = document.createElement("span");
        nm.className = "subtopic-hub-name";
        nm.textContent = sub.name;
        const st = document.createElement("span");
        st.className = "subtopic-hub-stats tabular";
        const parts = [`${formatInt(sub.decls || 0)} decls`];
        if ((sub.megatheorems || 0) > 0) parts.push(`${formatInt(sub.megatheorems)} megas`);
        if ((sub.papers || 0) > 0) parts.push(`${formatInt(sub.papers)} papers`);
        st.textContent = parts.join(" \u00b7 ");
        btn.append(nm, st);
        btn.addEventListener("click", () => {
          enterAreaRoom(state.area, sub.name, "decls");
        });
        grid.appendChild(btn);
      }
      dom.areaRoomBody.appendChild(grid);
    }
  }

  // --- Surprise Me (Random Megatheorem Serendipity) ---

  async function triggerRandomMega() {
    if (!state.ready) return;
    const t0 = performance.now();
    const seed = (Date.now() ^ Math.floor(Math.random() * 0x7fffffff)) >>> 0;
    try {
      const res = await rpc({
        op: "randomMega",
        area: state.area || "",
        seed
      });
      const elapsedMs = typeof res?.elapsedMs === "number" ? res.elapsedMs : (performance.now() - t0);
      recordOpTelemetry(elapsedMs, res?.rangeTelemetry || null);
      if (res?.decl) {
        openDeclRoom(res.decl, {
          randomMeta: {
            elapsedMs,
            totalMegas: res.totalMegas || state.manifest?.megatheorem_count || 0,
            tele: res.rangeTelemetry || null
          }
        });
        return;
      }
    } catch (_) {
      // Fallback for older WASM builds without randomMega
      const res = await rpc({
        op: "search",
        area: state.area || "",
        megaOnly: true,
        limit: 40,
        offset: 0
      }).catch(() => null);
      const hits = Array.isArray(res?.hits) ? res.hits : [];
      if (hits.length > 0) {
        const pick = hits[Math.floor(Math.random() * hits.length)];
        const elapsedMs = performance.now() - t0;
        recordOpTelemetry(elapsedMs, res?.rangeTelemetry || null);
        openDeclRoom(pick, {
          randomMeta: {
            elapsedMs,
            totalMegas: res.total || hits.length,
            tele: res?.rangeTelemetry || null
          }
        });
      }
    }
  }

  // --- Interactive Detail Inspector & Paper Dossier Drawer ---

  function openPaperDossierFromRef(ref) {
    if (!ref) return;
    const id = getRefPaperId(ref);
    openPaperDossier(id, {
      id,
      title: ref.title || ref.doi || ref.uri || "Cited Paper",
      authors: ref.authors || "",
      year: ref.year || "",
      doi: ref.doi || "",
      url: ref.uri || ref.url || ""
    });
  }

  // Full-Page Paper Room (?paper=<id>)
  async function openPaperDossier(paperId, fallbackPaper = null, { skipUrlSync = false } = {}) {
    if (!paperId) return;
    const seq = ++paperSeq;
    state.declId = 0;
    state.activeDecl = null;
    state.returnToPaper = null;
    state.randomMode = false;
    state.paperId = paperId;
    state.activePaper = fallbackPaper || { id: paperId, title: paperId || "Formalized Paper" };
    if (!skipUrlSync) syncUrlQuery();
    updateWorkspaceView();
    window.scrollTo({ top: 0 });

    renderPaperRoomHeader(state.activePaper, null);
    if (dom.paperRoomGraphSection) dom.paperRoomGraphSection.hidden = true;
    if (dom.paperRoomModulesSection) dom.paperRoomModulesSection.hidden = true;
    if (dom.paperRoomSpineList) dom.paperRoomSpineList.textContent = "";
    if (dom.paperRoomSpineCount) dom.paperRoomSpineCount.textContent = "\u2026";
    if (dom.paperRoomSpineStatus) {
      dom.paperRoomSpineStatus.hidden = false;
      dom.paperRoomSpineStatus.textContent = "Loading formalized theorem spine\u2026";
    }

    const t0 = performance.now();
    let paper = state.activePaper;
    let decls = [];
    let total = 0;
    let paperGraph = null;

    try {
      const res = await rpc({ op: "paper", paperId, limit: 120 });
      if (seq !== paperSeq) return;
      const elapsedMs = typeof res?.elapsedMs === "number" ? res.elapsedMs : (performance.now() - t0);
      recordOpTelemetry(elapsedMs, res?.rangeTelemetry || null);
      if (res?.paper) {
        paper = Object.assign({}, fallbackPaper || {}, res.paper);
      }
      decls = Array.isArray(res?.decls) ? res.decls : [];
      total = typeof res?.total === "number" ? res.total : decls.length;
      paperGraph = res?.graph || null;
    } catch (_) {
      if (seq !== paperSeq) return;
      const q = (fallbackPaper?.doi || fallbackPaper?.title || paperId || "").slice(0, 64);
      if (q) {
        const sr = await rpc({ op: "search", q, limit: 50, offset: 0 }).catch(() => null);
        if (seq !== paperSeq) return;
        decls = Array.isArray(sr?.hits) ? sr.hits : [];
        total = typeof sr?.total === "number" ? sr.total : decls.length;
      }
    }

    state.activePaper = paper;
    renderPaperRoomHeader(paper, { total, decls });
    renderPaperRoomBody(paper, decls, total, paperGraph);
  }

  function renderPaperRoomHeader(paper, loaded) {
    if (!dom.paperRoom) return;
    dom.paperRoomBreadcrumb.textContent = "";
    const backBtn = document.createElement("button");
    backBtn.type = "button";
    backBtn.className = "crumb-chip";
    backBtn.textContent = state.authorNorm ? "\u2190 Back to Author" : (state.repo ? `\u2190 Back to ${state.repo}` : "\u2190 Back to Directory");
    backBtn.addEventListener("click", () => {
      state.paperId = "";
      syncUrlQuery();
      updateWorkspaceView();
      if (isAtlasLandingMode()) renderAtlasView();
    });
    dom.paperRoomBreadcrumb.appendChild(backBtn);
    if (paper?.area) {
      dom.paperRoomBreadcrumb.appendChild(document.createTextNode(" \u00b7 "));
      const aBtn = document.createElement("button");
      aBtn.type = "button";
      aBtn.className = "crumb-chip";
      aBtn.textContent = paper.area;
      aBtn.addEventListener("click", () => {
        state.paperId = "";
        state.authorNorm = "";
        enterAreaRoom(paper.area, "", "decls");
      });
      dom.paperRoomBreadcrumb.appendChild(aBtn);
    }

    dom.paperRoomBadges.textContent = "";
    dom.paperRoomBadges.appendChild(makeBadge("Formalized Paper", "badge--lab"));
    if (paper?.area) dom.paperRoomBadges.appendChild(makeBadge(paper.area, "badge--kind-theorem"));
    if (paper?.has_correction) dom.paperRoomBadges.appendChild(makeBadge("Lean Correction", "badge--correction"));
    const subs = Array.isArray(paper?.subareas) ? paper.subareas : [];
    for (const sub of subs.slice(0, 3)) {
      dom.paperRoomBadges.appendChild(makeBadge(sub, "badge--clickable"));
    }

    appendMathTitle(dom.paperRoomTitle, paper?.title || paper?.doi || paper?.id || "Formalized Paper");
    const authorStr = Array.isArray(paper?.authors) ? paper.authors.join(", ") : (paper?.authors || "");
    dom.paperRoomAuthorsLine.textContent = [authorStr, paper?.year ? String(paper.year) : "", paper?.repo || ""].filter(Boolean).join(" \u00b7 ");

    const extUrl = normalizeRefUrl(paper);
    if (extUrl && dom.paperRoomExtLink) {
      dom.paperRoomExtLink.href = extUrl;
      dom.paperRoomExtLink.hidden = false;
    } else if (dom.paperRoomExtLink) {
      dom.paperRoomExtLink.hidden = true;
    }
    if (paper?.repo && dom.paperRoomGhLink) {
      dom.paperRoomGhLink.href = `https://github.com/${paper.repo}`;
      dom.paperRoomGhLink.hidden = false;
    } else if (dom.paperRoomGhLink) {
      dom.paperRoomGhLink.hidden = true;
    }

    const declCount = loaded ? loaded.total : (paper?.decls || 0);
    const modCount = Array.isArray(paper?.modules) ? paper.modules.length : 0;
    dom.paperRoomKpis.textContent = "";
    const pills = [`${formatInt(declCount)} Lean declarations`];
    if (modCount > 0) pills.push(`${formatInt(modCount)} modules`);
    if (paper?.year) pills.push(String(paper.year));
    for (const t of pills) {
      const sp = document.createElement("span");
      sp.className = "kpi-pill";
      sp.textContent = t;
      dom.paperRoomKpis.appendChild(sp);
    }

    if (dom.paperRoomAuthorsBar) {
      dom.paperRoomAuthorsBar.textContent = "";
      const authorNames = authorStr
        .replace(/;/g, ",")
        .replace(/\s+and\s+/gi, ", ")
        .split(",")
        .map(s => s.trim())
        .filter(s => s.length >= 3 && !/^(google deepmind|deepmind|et al\.?)$/i.test(s));
      if (authorNames.length > 0) {
        dom.paperRoomAuthorsBar.hidden = false;
        for (const aName of authorNames.slice(0, 14)) {
          const btn = document.createElement("button");
          btn.type = "button";
          btn.className = "facet-chip";
          btn.textContent = aName;
          btn.addEventListener("click", () => {
            state.paperId = "";
            enterAuthorRoom(aName.toLowerCase().replace(/\s+/g, " "));
          });
          dom.paperRoomAuthorsBar.appendChild(btn);
        }
      } else {
        dom.paperRoomAuthorsBar.hidden = true;
      }
    }

    if (dom.paperRoomCorrectionBanner) {
      if (paper?.has_correction) {
        dom.paperRoomCorrectionBanner.hidden = false;
        dom.paperRoomCorrectionBanner.textContent = "";
        const strong = document.createElement("strong");
        strong.textContent = "Lean Formalization Note / Correction: ";
        dom.paperRoomCorrectionBanner.append(
          strong,
          document.createTextNode(paper.correction_note || "Formalization README documents statement discrepancies or minor corrections relative to the published paper.")
        );
      } else {
        dom.paperRoomCorrectionBanner.hidden = true;
      }
    }
  }

  function renderPaperRoomBody(paper, decls, total, paperGraph = null) {
    if (!dom.paperRoom) return;
    const modules = Array.isArray(paper?.modules) && paper.modules.length > 0
      ? paper.modules
      : Array.from(new Set(decls.map(d => d.module).filter(Boolean)));
    dom.paperRoomModulesList.textContent = "";
    if (modules.length > 0) {
      dom.paperRoomModulesSection.hidden = false;
      dom.paperRoomModulesCount.textContent = formatInt(modules.length);
      for (const mod of modules.slice(0, 20)) {
        const row = document.createElement("div");
        row.className = "paper-module-row";
        const nm = document.createElement("span");
        nm.className = "paper-module-name";
        nm.textContent = mod;
        const copyBtn = document.createElement("button");
        copyBtn.type = "button";
        copyBtn.className = "tactile-btn tactile-btn--secondary tactile-btn--xs";
        copyBtn.textContent = "Copy import";
        copyBtn.addEventListener("click", async () => {
          try {
            await navigator.clipboard.writeText(`import ${mod}`);
            copyBtn.textContent = "Copied!";
            setTimeout(() => { copyBtn.textContent = "Copy import"; }, 1200);
          } catch (_) {}
        });
        row.append(nm, copyBtn);
        dom.paperRoomModulesList.appendChild(row);
      }
    } else {
      dom.paperRoomModulesSection.hidden = true;
    }

    const kindOrder = { megatheorem: 0, theorem: 1, lemma: 2, structure: 3, class: 4, inductive: 5, def: 6, abbrev: 7, manuscript: 8 };
    const sorted = decls.slice().sort((a, b) => {
      if (Boolean(a.mega) !== Boolean(b.mega)) return a.mega ? -1 : 1;
      const ka = kindOrder[String(a.kind || "").toLowerCase()] ?? 9;
      const kb = kindOrder[String(b.kind || "").toLowerCase()] ?? 9;
      if (ka !== kb) return ka - kb;
      return String(a.name || "").localeCompare(String(b.name || ""));
    });

    if (dom.paperRoomGraphSection && dom.paperRoomGraphContainer) {
      if (isPluginEnabled("lean-proof-graph") && window.ProofBlueprintGraph) {
        let pGraph = null;
        if (paperGraph && typeof window.ProofBlueprintGraph.fromPrecomputedPaperGraph === "function") {
          pGraph = window.ProofBlueprintGraph.fromPrecomputedPaperGraph(paperGraph, sorted);
        } else {
          pGraph = window.ProofBlueprintGraph.extractPaperBlueprintGraph(sorted);
        }
        if (pGraph && Array.isArray(pGraph.edges) && pGraph.edges.length > 0 && pGraph.nodes.length >= 2) {
          const rendered = window.ProofBlueprintGraph.renderBlueprintDAG(dom.paperRoomGraphContainer, pGraph, {
            onSelectNode: decl => openDeclRoom(decl, { fromPaper: paper })
          });
          dom.paperRoomGraphSection.hidden = !rendered;
        } else {
          dom.paperRoomGraphSection.hidden = true;
          dom.paperRoomGraphContainer.textContent = "";
        }
      } else {
        dom.paperRoomGraphSection.hidden = true;
        dom.paperRoomGraphContainer.textContent = "";
      }
    }

    dom.paperRoomSpineCount.textContent = formatInt(total || sorted.length);
    dom.paperRoomSpineList.textContent = "";
    if (sorted.length === 0) {
      dom.paperRoomSpineStatus.hidden = false;
      dom.paperRoomSpineStatus.textContent = "No linked Lean declarations found for this paper in the current index.";
      return;
    }
    dom.paperRoomSpineStatus.hidden = true;
    const frag = document.createDocumentFragment();
    sorted.forEach((decl, i) => {
      frag.appendChild(buildResultCard(decl, i, { selectable: false }));
    });
    dom.paperRoomSpineList.appendChild(frag);
  }

  function renderRepoHeaderCard() {
    if (!dom.repoHeaderCard) return;
    if (!state.repo) {
      dom.repoHeaderCard.hidden = true;
      return;
    }
    const repoMeta = Array.isArray(state.manifest?.repos)
      ? state.manifest.repos.find(r => r.repo === state.repo)
      : null;
    dom.repoHeaderCard.hidden = false;
    dom.repoHeaderBadges.textContent = "";
    if (repoMeta?.lab) dom.repoHeaderBadges.appendChild(makeBadge(repoMeta.lab, "badge--lab"));
    dom.repoHeaderBadges.appendChild(makeBadge("Repository", "badge--kind-theorem"));
    dom.repoHeaderTitle.textContent = state.repo;
    const statParts = [];
    if (repoMeta?.manuscripts > 0) statParts.push(`${formatInt(repoMeta.manuscripts)} formalized papers`);
    if (repoMeta?.decls > 0) statParts.push(`${formatInt(repoMeta.decls)} Lean declarations`);
    if (repoMeta?.files > 0) statParts.push(`${formatInt(repoMeta.files)} files`);
    dom.repoHeaderDesc.textContent = [repoMeta?.description || "", statParts.join(" \u00b7 ")].filter(Boolean).join(" \u2014 ");
    dom.repoHeaderGhLink.href = `https://github.com/${state.repo}`;

    dom.repoHeaderTabs.textContent = "";
    const viewTabs = [
      { label: "Formalized Papers", kind: "manuscript", corr: false, show: (repoMeta?.manuscripts || 0) > 0 },
      { label: "All Lean Declarations", kind: "", corr: false, show: true },
      { label: "Theorems Only", kind: "theorem", corr: false, show: true },
      { label: "With Lean Corrections", kind: "", corr: true, show: Number(state.manifest?.correction_count || 0) > 0 }
    ];
    for (const vt of viewTabs) {
      if (!vt.show) continue;
      const btn = document.createElement("button");
      btn.type = "button";
      const isActive = state.kind === vt.kind && state.correctionsOnly === vt.corr;
      btn.className = "dir-tab" + (isActive ? " is-active" : "");
      btn.textContent = vt.label;
      btn.addEventListener("click", () => {
        state.kind = vt.kind;
        state.correctionsOnly = vt.corr;
        syncUrlQuery();
        runSearch({ resetOffset: true });
      });
      dom.repoHeaderTabs.appendChild(btn);
    }
  }

  // --- Full-Page Declaration Proof View (?decl=<id>) ---

  function closeDeclRoom() {
    if (!state.declId && !state.activeDecl) return;
    if (dom.declRoomGraphContainer && typeof dom.declRoomGraphContainer._bpCloseFullscreen === "function") {
      dom.declRoomGraphContainer._bpCloseFullscreen();
    }
    const backPaper = state.returnToPaper;
    state.declId = 0;
    state.activeDecl = null;
    state.randomMode = false;
    state.lastRandomMeta = null;
    state.returnToPaper = null;

    if (backPaper && (backPaper.id || state.paperId)) {
      const pid = backPaper.id || state.paperId;
      if (state.paperId === pid && state.activePaper) {
        syncUrlQuery();
        updateWorkspaceView();
      } else {
        openPaperDossier(pid, backPaper);
      }
      return;
    }
    if (state.paperId) {
      if (state.activePaper) {
        syncUrlQuery();
        updateWorkspaceView();
      } else {
        openPaperDossier(state.paperId, null);
      }
      return;
    }
    syncUrlQuery();
    updateWorkspaceView();
    if (isAtlasLandingMode()) renderAtlasView();
  }

  async function openDeclRoomById(declId, { skipUrlSync = false } = {}) {
    const id = Number(declId);
    if (!Number.isInteger(id) || id < 1) return;
    if (dom.declRoomGraphContainer && typeof dom.declRoomGraphContainer._bpCloseFullscreen === "function") {
      dom.declRoomGraphContainer._bpCloseFullscreen();
    }
    const seq = ++inspectSeq;
    state.declId = id;
    state.activeDecl = { id, name: `Declaration #${id}` };
    if (!skipUrlSync) syncUrlQuery();
    updateWorkspaceView();
    window.scrollTo({ top: 0 });

    if (dom.declRoomRandomBar) dom.declRoomRandomBar.hidden = true;
    if (dom.declRoomBreadcrumb) {
      dom.declRoomBreadcrumb.textContent = "";
      const backBtn = document.createElement("button");
      backBtn.type = "button";
      backBtn.className = "crumb-chip";
      backBtn.textContent = state.paperId ? "\u2190 Back to Paper" : (state.authorNorm ? "\u2190 Back to Author" : "\u2190 Back to Directory");
      backBtn.addEventListener("click", closeDeclRoom);
      dom.declRoomBreadcrumb.appendChild(backBtn);
    }
    if (dom.declRoomBadges) dom.declRoomBadges.textContent = "";
    if (dom.declRoomTitle) dom.declRoomTitle.textContent = "Loading declaration\u2026";
    if (dom.declRoomLocation) dom.declRoomLocation.textContent = "";
    if (dom.declRoomImportBar) dom.declRoomImportBar.hidden = true;
    if (dom.declRoomSigSection) dom.declRoomSigSection.hidden = true;
    if (dom.declRoomDocSection) dom.declRoomDocSection.hidden = true;
    if (dom.declRoomRefsSection) dom.declRoomRefsSection.hidden = true;
    if (dom.declRoomGraphSection) dom.declRoomGraphSection.hidden = true;
    if (dom.declRoomSourceSection) dom.declRoomSourceSection.hidden = true;
    if (dom.declRoomSiblingsSection) dom.declRoomSiblingsSection.hidden = true;

    const t0 = performance.now();
    try {
      const res = await rpc({ op: "decl", declId: id });
      if (seq !== inspectSeq) return;
      const elapsedMs = typeof res?.elapsedMs === "number" ? res.elapsedMs : (performance.now() - t0);
      recordOpTelemetry(elapsedMs, res?.rangeTelemetry || null);
      if (res?.decl) {
        openDeclRoom(res.decl, {
          skipUrlSync: true,
          preloadedSiblings: Array.isArray(res.moduleDecls) ? res.moduleDecls : null
        });
        return;
      }
      throw new Error("Declaration not found");
    } catch (_) {
      if (seq !== inspectSeq) return;
      if (dom.declRoomTitle) dom.declRoomTitle.textContent = `Declaration #${id} unavailable`;
      if (dom.declRoomLocation) {
        dom.declRoomLocation.textContent = "This declaration could not be hydrated directly from the current index pack. Use Back to browse or search for the symbol name.";
      }
      if (dom.declRoomGithubLink) dom.declRoomGithubLink.hidden = true;
    }
  }

  function openDeclRoom(hit, { fromPaper = null, randomMeta = null, skipUrlSync = false, preloadedSiblings = null } = {}) {
    if (!hit || !dom.declRoom) return;
    if (dom.declRoomGraphContainer && typeof dom.declRoomGraphContainer._bpCloseFullscreen === "function") {
      dom.declRoomGraphContainer._bpCloseFullscreen();
    }
    if (dom.paperRoomGraphContainer && typeof dom.paperRoomGraphContainer._bpCloseFullscreen === "function") {
      dom.paperRoomGraphContainer._bpCloseFullscreen();
    }
    const seq = ++inspectSeq;
    const numericId = Number(hit.id);
    state.declId = Number.isInteger(numericId) && numericId > 0 ? numericId : 0;
    state.activeDecl = hit;
    state.returnToPaper = fromPaper || (state.paperId ? state.activePaper : null);
    state.randomMode = Boolean(randomMeta);
    state.lastRandomMeta = randomMeta || null;

    if (!skipUrlSync) syncUrlQuery();
    updateWorkspaceView();
    window.scrollTo({ top: 0 });

    // Random Megatheorem discovery bar
    if (dom.declRoomRandomBar) {
      if (randomMeta) {
        dom.declRoomRandomBar.hidden = false;
        const parts = [];
        if (typeof randomMeta.elapsedMs === "number") parts.push(`\u26a1 ${formatMs(randomMeta.elapsedMs)}`);
        if (randomMeta.tele) {
          if (randomMeta.tele.misses > 0) {
            parts.push(`+${formatInt(randomMeta.tele.misses)}\u00d7 HTTP 206 (${formatIEC(randomMeta.tele.netBytes || 0, 0)})`);
          } else if (randomMeta.tele.hits > 0) {
            parts.push(state.cacheStatus?.persistent === false ? "MEMORY HIT" : "CACHE HIT");
          } else {
            parts.push("INDEX LOCAL");
          }
        } else {
          parts.push(state.cacheStatus?.persistent === false ? "MEMORY HIT" : "CACHE HIT");
        }
        if (randomMeta.totalMegas > 0) {
          parts.push(`${formatInt(randomMeta.totalMegas)} megatheorems`);
        }
        dom.declRoomRandomMeta.textContent = parts.join(" \u00b7 ");
      } else {
        dom.declRoomRandomBar.hidden = true;
      }
    }

    // Back breadcrumb + Area/Subarea trail
    dom.declRoomBreadcrumb.textContent = "";
    const backBtn = document.createElement("button");
    backBtn.type = "button";
    backBtn.className = "crumb-chip";
    if (state.returnToPaper || state.paperId) {
      backBtn.textContent = "\u2190 Back to Paper";
    } else if (state.authorNorm) {
      backBtn.textContent = "\u2190 Back to Author";
    } else if (state.area) {
      backBtn.textContent = `\u2190 Back to ${humanizeArea(state.area)}`;
    } else if (state.query || state.repo || state.lab || state.forceFeed) {
      backBtn.textContent = "\u2190 Back to Results";
    } else {
      backBtn.textContent = "\u2190 Back to Directory";
    }
    backBtn.addEventListener("click", closeDeclRoom);
    dom.declRoomBreadcrumb.appendChild(backBtn);

    if (hit.area) {
      dom.declRoomBreadcrumb.appendChild(document.createTextNode(" \u00b7 "));
      const aBtn = document.createElement("button");
      aBtn.type = "button";
      aBtn.className = "crumb-chip";
      aBtn.textContent = humanizeArea(hit.area);
      aBtn.addEventListener("click", () => {
        state.declId = 0;
        state.activeDecl = null;
        state.paperId = "";
        state.authorNorm = "";
        enterAreaRoom(hit.area, "", "decls");
      });
      dom.declRoomBreadcrumb.appendChild(aBtn);
    }
    if (hit.subarea) {
      dom.declRoomBreadcrumb.appendChild(document.createTextNode(" \u00b7 "));
      const sBtn = document.createElement("button");
      sBtn.type = "button";
      sBtn.className = "crumb-chip";
      sBtn.textContent = hit.subarea;
      sBtn.addEventListener("click", () => {
        state.declId = 0;
        state.activeDecl = null;
        state.paperId = "";
        state.authorNorm = "";
        enterAreaRoom(hit.area || "", hit.subarea, "decls");
      });
      dom.declRoomBreadcrumb.appendChild(sBtn);
    }

    // Header badges
    dom.declRoomBadges.textContent = "";
    const kindKey = String(hit.kind || "decl").toLowerCase();
    if (kindKey === "megatheorem") {
      dom.declRoomBadges.appendChild(makeBadge("megatheorem", "badge--mega"));
    } else {
      dom.declRoomBadges.appendChild(makeBadge(hit.kind || "decl", `badge--kind-${kindKey}`));
      if (hit.mega) dom.declRoomBadges.appendChild(makeBadge("megatheorem", "badge--mega"));
    }
    if (hit.lab) {
      const labShort = hit.lab === "Google DeepMind" ? "DeepMind" : hit.lab;
      dom.declRoomBadges.appendChild(makeBadge(labShort, "badge--lab"));
    }
    if (hit.area) {
      const areaBadge = document.createElement("button");
      areaBadge.type = "button";
      areaBadge.className = "badge badge--clickable";
      areaBadge.textContent = humanizeArea(hit.area);
      areaBadge.addEventListener("click", () => {
        state.declId = 0;
        state.activeDecl = null;
        state.paperId = "";
        state.authorNorm = "";
        enterAreaRoom(hit.area, "", "decls");
      });
      dom.declRoomBadges.appendChild(areaBadge);
    }

    // Full unwrapped declaration title (with safe LaTeX math support, or clean <wbr> on . / _ for Lean symbols)
    const rawDeclTitle = String(hit.name || hit.short || "");
    if (/\$|\\\(/u.test(rawDeclTitle)) {
      appendMathTitle(dom.declRoomTitle, rawDeclTitle);
    } else {
      dom.declRoomTitle.textContent = "";
      const parts = rawDeclTitle.split(/([._])/);
      for (let i = 0; i < parts.length; i++) {
        if (!parts[i]) continue;
        dom.declRoomTitle.appendChild(document.createTextNode(parts[i]));
        if (parts[i] === "." || parts[i] === "_") {
          dom.declRoomTitle.appendChild(document.createElement("wbr"));
        }
      }
    }

    const locParts = [];
    if (hit.module) locParts.push(hit.module);
    if (hit.file) locParts.push(`${hit.file}:${hit.line || 1}`);
    if (hit.repo) locParts.push(hit.repo);
    dom.declRoomLocation.textContent = locParts.join(" \u00b7 ");

    const importLine = hit.module ? `import ${hit.module}` : (hit.file || "");
    if (importLine && dom.declRoomImportBar) {
      dom.declRoomImportBar.hidden = false;
      dom.declRoomImportCode.textContent = importLine;
      dom.declRoomCopyImport.textContent = "Copy import";
    } else if (dom.declRoomImportBar) {
      dom.declRoomImportBar.hidden = true;
    }

    const commit = state.manifest?.commit_sha || "main";
    const ghUrl = hit.url
      ? hit.url
      : hit.file
        ? `https://github.com/${hit.repo || "google-deepmind/formal-papers"}/blob/${hit.repo ? "main" : commit}/${hit.file}${hit.line ? `#L${hit.line}` : ""}`
        : searchConfig.urls.repo;
    dom.declRoomGithubLink.hidden = false;
    dom.declRoomGithubLink.href = ghUrl;
    dom.declRoomGithubLink.textContent = hit.kind === "manuscript" && /\.pdf$/i.test(ghUrl) ? "Open PDF \u2197" : "View on GitHub \u2197";

    // Lean 4 Signature
    dom.declRoomSigSection.hidden = false;
    if (hit.sig) {
      renderLeanSignature(dom.declRoomSignature, hit.sig);
    } else {
      dom.declRoomSignature.textContent = "(signature unavailable)";
    }

    // Documentation
    if (hit.doc) {
      dom.declRoomDocSection.hidden = false;
      appendFormattedDoc(dom.declRoomDocstring, hit.doc, "");
    } else {
      dom.declRoomDocSection.hidden = true;
    }

    // Literature Citations (with clean LaTeX math titles & ?paper=<id> navigation)
    if (Array.isArray(hit.refs) && hit.refs.length > 0) {
      dom.declRoomRefsSection.hidden = false;
      dom.declRoomRefsList.textContent = "";
      for (const ref of hit.refs) {
        const li = document.createElement("li");
        li.className = "ref-item";

        const head = document.createElement("div");
        head.className = "ref-item-head";

        const titleDiv = document.createElement("div");
        titleDiv.className = "ref-title";
        appendMathTitle(titleDiv, ref.title || ref.doi || ref.uri || "Citation");

        const dossierBtn = document.createElement("button");
        dossierBtn.type = "button";
        dossierBtn.className = "tactile-btn tactile-btn--secondary tactile-btn--xs";
        dossierBtn.textContent = "Open Paper \u2192";
        dossierBtn.addEventListener("click", () => openPaperDossierFromRef(ref));

        head.append(titleDiv, dossierBtn);
        li.appendChild(head);

        const metaDiv = document.createElement("div");
        metaDiv.className = "ref-meta";
        const metaParts = [ref.authors, ref.year ? String(ref.year) : ""].filter(Boolean);
        if (metaParts.length > 0) {
          metaDiv.appendChild(document.createTextNode(metaParts.join(" \u00b7 ")));
        }
        const href = normalizeRefUrl(ref);
        if (href) {
          if (metaParts.length > 0) metaDiv.appendChild(document.createTextNode(" \u00b7 "));
          const link = document.createElement("a");
          link.className = "link-action";
          link.href = href;
          link.target = "_blank";
          link.rel = "noopener noreferrer";
          link.textContent = ref.doi || ref.uri || "View reference";
          metaDiv.appendChild(link);
        }
        if (metaDiv.childNodes.length > 0) li.appendChild(metaDiv);
        dom.declRoomRefsList.appendChild(li);
      }
    } else {
      dom.declRoomRefsSection.hidden = true;
    }

    // Live Lean 4 Source Context + Proof Dependency Graph + Module Siblings
    dom.declRoomGraphSection.hidden = true;
    dom.declRoomGraphContainer.textContent = "";
    dom.declRoomSourceSection.hidden = false;
    dom.declRoomSiblingsSection.hidden = false;
    dom.declRoomSourceFile.textContent = hit.file ? `${hit.file}#L${hit.line || 1}` : "";

    let cachedSourceText = null;
    let cachedSiblings = Array.isArray(preloadedSiblings) ? preloadedSiblings : null;
    const tryRenderProofGraph = () => {
      if (seq !== inspectSeq || !dom.declRoomGraphSection || !dom.declRoomGraphContainer || !isPluginEnabled("lean-proof-graph") || !window.ProofBlueprintGraph) return;
      if (!Array.isArray(cachedSiblings) || cachedSiblings.length < 2) return;
      const graph = window.ProofBlueprintGraph.extractModuleProofGraph(cachedSourceText, cachedSiblings, hit);
      if (graph && Array.isArray(graph.edges) && graph.edges.length > 0 && graph.nodes.length >= 2) {
        const rendered = window.ProofBlueprintGraph.renderBlueprintDAG(dom.declRoomGraphContainer, graph, {
          onSelectNode: decl => openDeclRoom(decl, { fromPaper: state.returnToPaper })
        });
        dom.declRoomGraphSection.hidden = !rendered;
      } else {
        dom.declRoomGraphSection.hidden = true;
      }
    };

    loadSourceContext(hit, commit, seq).then(srcText => {
      cachedSourceText = srcText || null;
      tryRenderProofGraph();
    });

    if (Array.isArray(preloadedSiblings)) {
      renderModuleSiblingsList(hit, preloadedSiblings);
      tryRenderProofGraph();
    } else {
      loadModuleSiblings(hit, seq).then(sibs => {
        cachedSiblings = sibs || null;
        tryRenderProofGraph();
      });
    }
  }

  async function loadSourceContext(hit, commit, seq) {
    dom.declRoomSourceCode.hidden = true;
    dom.declRoomSourceStatus.hidden = false;
    if (!hit.file) {
      dom.declRoomSourceStatus.textContent = "Source path unavailable for this declaration.";
      return;
    }
    dom.declRoomSourceStatus.textContent = "Loading Lean 4 source from GitHub\u2026";

    const repoSlug = hit.repo || "google-deepmind/formal-papers";
    const repoMeta = Array.isArray(state.manifest?.repos)
      ? state.manifest.repos.find(r => r.repo === repoSlug)
      : null;
    const rawRef = repoMeta?.commit_sha || repoMeta?.branch || "main";
    const cacheKey = `${repoSlug}@${rawRef}:${hit.file}`;
    let text = sourceCache.get(cacheKey);
    if (text === undefined) {
      const rawUrl = `https://raw.githubusercontent.com/${repoSlug}/${rawRef}/${hit.file}`;
      try {
        const resp = await fetch(rawUrl);
        if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
        text = await resp.text();
        if (sourceCache.size >= MAX_SOURCE_CACHE) {
          const oldest = sourceCache.keys().next().value;
          sourceCache.delete(oldest);
        }
        sourceCache.set(cacheKey, text);
      } catch (_) {
        if (seq !== inspectSeq) return;
        dom.declRoomSourceStatus.textContent = "Source preview unavailable offline or blocked. Use \"View on GitHub\" above to view the full file.";
        return;
      }
    }

    if (seq !== inspectSeq) return;
    const lines = text.split(/\r?\n/);
    const targetLine = Math.max(1, Math.min(lines.length, Number(hit.line) || 1));
    const startLine = Math.max(1, targetLine - SOURCE_CONTEXT_LINES);
    const endLine = Math.min(lines.length, targetLine + SOURCE_CONTEXT_LINES);

    dom.declRoomSourceCode.textContent = "";
    const frag = document.createDocumentFragment();
    let targetEl = null;

    for (let ln = startLine; ln <= endLine; ln++) {
      const row = document.createElement("div");
      row.className = "source-line" + (ln === targetLine ? " source-line--target" : "");
      const num = document.createElement("span");
      num.className = "source-ln tabular";
      num.textContent = String(ln);
      const code = document.createElement("span");
      code.className = "source-text";
      code.textContent = lines[ln - 1] ?? "";
      row.append(num, code);
      if (ln === targetLine) targetEl = row;
      frag.appendChild(row);
    }

    dom.declRoomSourceCode.appendChild(frag);
    dom.declRoomSourceStatus.hidden = true;
    dom.declRoomSourceCode.hidden = false;
    if (targetEl) {
      dom.declRoomSourceCode.scrollTop = Math.max(0, targetEl.offsetTop - Math.floor(dom.declRoomSourceCode.clientHeight / 2));
    }
    return text;
  }

  function renderModuleSiblingsList(hit, decls) {
    dom.declRoomSiblingsList.textContent = "";
    dom.declRoomSiblingsCount.textContent = formatInt(decls.length);
    const frag = document.createDocumentFragment();
    for (const d of decls) {
      const isCurrent = (d.id && hit.id && d.id === hit.id) || (d.name === hit.name && d.line === hit.line);
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "sibling-btn" + (isCurrent ? " is-current" : "");

      const nameSpan = document.createElement("span");
      nameSpan.className = "sibling-name";
      nameSpan.textContent = d.short || d.name;

      const metaSpan = document.createElement("span");
      metaSpan.className = "sibling-meta tabular";
      metaSpan.textContent = `${d.kind || "decl"} \u00b7 L${d.line || 1}`;

      btn.append(nameSpan, metaSpan);
      if (!isCurrent) {
        btn.addEventListener("click", () => openDeclRoom(d, { fromPaper: state.returnToPaper }));
      }
      frag.appendChild(btn);
    }
    dom.declRoomSiblingsList.appendChild(frag);
  }

  async function loadModuleSiblings(hit, seq) {
    dom.declRoomSiblingsList.textContent = "";
    dom.declRoomSiblingsCount.textContent = "\u2026";
    if (!hit.module) {
      dom.declRoomSiblingsCount.textContent = "0";
      return [];
    }
    try {
      const res = await rpc({ op: "module", module: hit.module });
      if (seq !== inspectSeq) return [];
      const decls = Array.isArray(res?.decls) ? res.decls : [];
      renderModuleSiblingsList(hit, decls);
      return decls;
    } catch (_) {
      if (seq !== inspectSeq) return [];
      dom.declRoomSiblingsCount.textContent = "0";
      return [];
    }
  }

  // --- OPFS Storage & Live Piece-Map Inspector ---

  function isBitmapBitSet(bitmap, idx) {
    if (!bitmap || (idx >> 3) >= bitmap.length) return false;
    return (bitmap[idx >> 3] & (1 << (idx & 7))) !== 0;
  }

  function recordOpTelemetry(elapsedMs, tele) {
    if (typeof elapsedMs === "number" && Number.isFinite(elapsedMs)) {
      state.lastOpElapsedMs = elapsedMs;
    }
    if (tele !== undefined) {
      state.lastOpTele = tele;
    }
    updateMiniOpfsStrip();
  }

  function getThemeCanvasColors() {
    const cs = getComputedStyle(document.documentElement);
    const read = (name, fallback) => (cs.getPropertyValue(name) || "").trim() || fallback;
    return {
      bg: read("--bg", "#f7f7ea"),
      bgSecondary: read("--bg-secondary", "#e8e8c2"),
      accent: read("--accent", "#2d9e2c"),
      accentSecondary: read("--accent-secondary", "#227a22"),
      rule: read("--rule", "rgba(11, 11, 11, 0.16)"),
      ruleStrong: read("--rule-strong", "rgba(11, 11, 11, 0.35)")
    };
  }

  function drawMiniPieceBar() {
    const canvas = dom.miniPieceBar;
    if (!canvas) return;
    const colors = getThemeCanvasColors();
    const dpr = Math.max(1, window.devicePixelRatio || 1);
    const cssWidth = Math.max(80, Math.floor(canvas.clientWidth || canvas.parentElement?.clientWidth || 240));
    const cssHeight = 14;
    const targetW = Math.floor(cssWidth * dpr);
    const targetH = Math.floor(cssHeight * dpr);
    if (canvas.width !== targetW || canvas.height !== targetH) {
      canvas.width = targetW;
      canvas.height = targetH;
    }
    const ctx = canvas.getContext("2d");
    if (!ctx) return;

    ctx.save();
    ctx.scale(dpr, dpr);

    // Base remote (unfetched) fill
    ctx.fillStyle = colors.bg;
    ctx.fillRect(0, 0, cssWidth, cssHeight);

    const cs = state.cacheStatus;
    if (!cs) {
      ctx.restore();
      return;
    }

    if (cs.mode !== "lazy-range") {
      // Full-pack mode: 100% cached locally
      ctx.fillStyle = colors.accent;
      ctx.fillRect(0, 0, cssWidth, cssHeight);
      ctx.restore();
      return;
    }

    const segments = Array.isArray(cs.segments) ? cs.segments : [];
    const totalBytes = segments.reduce((sum, s) => sum + Math.max(0, Number(s.size) || 0), 0);
    if (totalBytes <= 0) {
      ctx.restore();
      return;
    }

    let cursorX = 0;
    for (let sIdx = 0; sIdx < segments.length; sIdx++) {
      const seg = segments[sIdx];
      const segBytes = Math.max(0, Number(seg.size) || 0);
      const segW = sIdx === segments.length - 1
        ? Math.max(1, cssWidth - cursorX)
        : Math.max(1, Math.round((segBytes / totalBytes) * cssWidth));
      const totalBlocks = Math.max(1, Number(seg.blocks) || 1);
      const recentSet = new Set(Array.isArray(seg.recentBlocks) ? seg.recentBlocks : []);

      for (let px = 0; px < segW; px++) {
        const bStart = Math.floor((px / segW) * totalBlocks);
        const bEnd = Math.max(bStart + 1, Math.floor(((px + 1) / segW) * totalBlocks));
        let hasRecent = false;
        let hasCached = false;
        for (let b = bStart; b < bEnd && b < totalBlocks; b++) {
          if (recentSet.has(b)) {
            hasRecent = true;
            break;
          }
          if (!hasCached && isBitmapBitSet(seg.bitmap, b)) {
            hasCached = true;
          }
        }
        if (hasRecent) {
          ctx.fillStyle = colors.accentSecondary;
          ctx.fillRect(cursorX + px, 0, 1, cssHeight);
        } else if (hasCached) {
          ctx.fillStyle = colors.accent;
          ctx.fillRect(cursorX + px, 0, 1, cssHeight);
        }
      }

      if (sIdx > 0) {
        ctx.fillStyle = colors.ruleStrong;
        ctx.fillRect(cursorX, 0, 1, cssHeight);
      }
      cursorX += segW;
    }

    ctx.restore();
  }

  function updateMiniOpfsStrip() {
    drawMiniPieceBar();
    const cs = state.cacheStatus;
    if (!cs) {
      dom.miniOpfsReadout.textContent = "Initializing TreeDB OPFS\u2026";
      return;
    }
    const parts = cs.persistent === false ? ["Memory only"] : [];
    if (state.lastOpElapsedMs !== null) {
      parts.push(`\u26a1 ${formatMs(state.lastOpElapsedMs)}`);
    }
    const tele = state.lastOpTele;
    if (cs.mode === "lazy-range") {
      if (tele && tele.misses > 0) {
        parts.push(`+${formatInt(tele.misses)}\u00d7 HTTP 206 (${formatIEC(tele.netBytes || 0, 0)})`);
      } else if (tele && tele.hits > 0) {
        parts.push(state.cacheStatus?.persistent === false ? "MEMORY HIT" : "CACHE HIT");
      } else if (state.lastOpElapsedMs !== null) {
        parts.push("INDEX LOCAL");
      }
      const localBytes = (cs.indexBytes || 0) + (cs.cachedSegmentBytes || 0);
      const totalBytes = (cs.indexBytes || 0) + (cs.totalSegmentBytes || 0);
      if (totalBytes > 0) {
        const pct = ((localBytes / totalBytes) * 100).toFixed(1);
        parts.push(`${formatMiBValue(localBytes, 1)} / ${formatMiBValue(totalBytes, 1)} MiB (${pct}%)`);
      }
    } else {
      parts.push("OPFS LOCAL");
      if (cs.indexBytes > 0) {
        parts.push(`${formatIEC(cs.indexBytes, 1)} (100%)`);
      }
    }
    dom.miniOpfsReadout.textContent = parts.join(" \u00b7 ") || "OPFS Ready";
  }

  function updateOpfsTriggerMeter() {
    updateMiniOpfsStrip();
    const cs = state.cacheStatus;
    if (!cs) {
      dom.opfsBtnLabel.textContent = "OPFS Inspector";
      return;
    }
    if (cs.mode === "lazy-range") {
      const localBytes = (cs.indexBytes || 0) + (cs.cachedSegmentBytes || 0);
      const totalBytes = (cs.indexBytes || 0) + (cs.totalSegmentBytes || 0);
      if (totalBytes > 0) {
        const localStr = formatMiBValue(localBytes, 1);
        const totalStr = totalBytes >= 10 * 1024 * 1024
          ? formatMiBValue(totalBytes, 0)
          : formatMiBValue(totalBytes, 1);
        dom.opfsBtnLabel.textContent = `${cs.persistent === false ? "Memory" : "OPFS"} \u00b7 ${localStr} / ${totalStr} MiB`;
        return;
      }
    }
    if (cs.indexBytes > 0) {
      dom.opfsBtnLabel.textContent = `OPFS \u00b7 ${formatIEC(cs.indexBytes, 1)}`;
    } else {
      dom.opfsBtnLabel.textContent = "OPFS Inspector";
    }
  }

  function handleRangeEvent(evt) {
    state.rangeEvents.unshift({
      ts: evt.ts || Date.now(),
      seg: evt.seg || "",
      block: Number(evt.block) || 0,
      offset: Number(evt.offset) || 0,
      bytes: Number(evt.bytes) || 0,
      hit: Boolean(evt.hit),
      ms: Number(evt.ms) || 0
    });
    if (state.rangeEvents.length > MAX_RANGE_EVENTS) {
      state.rangeEvents.length = MAX_RANGE_EVENTS;
    }

    if (!evt.hit) {
      dom.opfsInspectorBtn.classList.add("is-active-fetch");
      dom.miniOpfsStrip.classList.add("is-fetching");
      clearTimeout(fetchFlashTimer);
      fetchFlashTimer = setTimeout(() => {
        dom.opfsInspectorBtn.classList.remove("is-active-fetch");
        dom.miniOpfsStrip.classList.remove("is-fetching");
      }, 900);
    }

    updateMiniOpfsStrip();

    if (state.opfsOpen) {
      renderRangeIoFeed();
      clearTimeout(recentFadeTimer);
      recentFadeTimer = setTimeout(() => {
        if (state.opfsOpen && state.ready) {
          rpc({ op: "cacheStatus" })
            .then(status => {
              state.cacheStatus = status;
              renderOpfsInspector();
            })
            .catch(() => {});
        }
      }, 3200);
    }
  }

  function handleCacheStatusPush(status) {
    if (!status || typeof status !== "object") return;
    state.cacheStatus = status;
    state.cacheMode = status.mode || state.cacheMode;
    updateOpfsTriggerMeter();
    syncDebugState();
    if (state.opfsOpen) {
      renderOpfsInspector();
    }
  }

  async function refreshQuotaEstimate() {
    if (!navigator.storage || typeof navigator.storage.estimate !== "function") {
      state.quotaEstimate = null;
      renderOpfsKpis();
      return;
    }
    try {
      const est = await navigator.storage.estimate();
      state.quotaEstimate = {
        usage: Number(est?.usage) || 0,
        quota: Number(est?.quota) || 0
      };
    } catch (_) {
      state.quotaEstimate = null;
    }
    if (state.opfsOpen) {
      renderOpfsKpis();
    }
  }

  function hidePieceTooltip() {
    dom.opfsPieceTooltip.hidden = true;
  }

  function showPieceTooltip(clientX, clientY, text) {
    const tip = dom.opfsPieceTooltip;
    tip.textContent = text;
    tip.hidden = false;
    const pad = 12;
    const tipRect = tip.getBoundingClientRect();
    let left = clientX + 12;
    let top = clientY - tipRect.height - 12;
    if (left + tipRect.width + pad > window.innerWidth) {
      left = Math.max(pad, window.innerWidth - tipRect.width - pad);
    }
    if (top < pad) {
      top = clientY + 16;
    }
    tip.style.left = `${Math.round(left)}px`;
    tip.style.top = `${Math.round(top)}px`;
  }

  function drawPieceCanvas(canvas, seg) {
    const colors = getThemeCanvasColors();
    const dpr = Math.max(1, window.devicePixelRatio || 1);
    const cssWidth = Math.max(120, Math.floor(canvas.clientWidth || canvas.parentElement?.clientWidth || 640));
    const cssHeight = 22;
    const targetW = Math.floor(cssWidth * dpr);
    const targetH = Math.floor(cssHeight * dpr);
    if (canvas.width !== targetW || canvas.height !== targetH) {
      canvas.width = targetW;
      canvas.height = targetH;
    }
    const ctx = canvas.getContext("2d");
    if (!ctx) return;

    ctx.save();
    ctx.scale(dpr, dpr);

    // Base remote (unfetched) fill
    ctx.fillStyle = colors.bgSecondary;
    ctx.fillRect(0, 0, cssWidth, cssHeight);

    const totalBlocks = Math.max(1, Number(seg.blocks) || 1);
    const recentSet = new Set(Array.isArray(seg.recentBlocks) ? seg.recentBlocks : []);

    if (totalBlocks <= cssWidth) {
      const colW = cssWidth / totalBlocks;
      for (let b = 0; b < totalBlocks; b++) {
        const isRecent = recentSet.has(b);
        const isCached = isRecent || isBitmapBitSet(seg.bitmap, b);
        if (!isCached) continue;
        const x0 = Math.floor(b * colW);
        const x1 = Math.max(x0 + 1, Math.ceil((b + 1) * colW));
        ctx.fillStyle = isRecent ? colors.accentSecondary : colors.accent;
        ctx.fillRect(x0, 0, x1 - x0, cssHeight);
      }
      // Subtle block dividers when blocks are visually wide enough
      if (totalBlocks <= 120 && colW >= 4) {
        ctx.fillStyle = colors.rule;
        for (let b = 1; b < totalBlocks; b++) {
          const x = Math.round(b * colW);
          ctx.fillRect(x, 0, 1, cssHeight);
        }
      }
    } else {
      // High block count: aggregate per CSS pixel column so every cached/recent block is visible
      for (let px = 0; px < cssWidth; px++) {
        const bStart = Math.floor((px / cssWidth) * totalBlocks);
        const bEnd = Math.max(bStart + 1, Math.floor(((px + 1) / cssWidth) * totalBlocks));
        let hasRecent = false;
        let hasCached = false;
        for (let b = bStart; b < bEnd && b < totalBlocks; b++) {
          if (recentSet.has(b)) {
            hasRecent = true;
            break;
          }
          if (!hasCached && isBitmapBitSet(seg.bitmap, b)) {
            hasCached = true;
          }
        }
        if (hasRecent) {
          ctx.fillStyle = colors.accentSecondary;
          ctx.fillRect(px, 0, 1, cssHeight);
        } else if (hasCached) {
          ctx.fillStyle = colors.accent;
          ctx.fillRect(px, 0, 1, cssHeight);
        }
      }
    }

    ctx.restore();
  }

  function renderOpfsKpis() {
    const cs = state.cacheStatus;
    if (!cs) {
      dom.opfsKpiCached.textContent = "\u2014";
      dom.opfsKpiCachedSub.textContent = "Waiting for index\u2026";
      dom.opfsKpiHitrate.textContent = "\u2014";
      dom.opfsKpiHitrateSub.textContent = "0 hits / 0 fetches";
      dom.opfsKpiNet.textContent = "0 B";
      dom.opfsKpiNetSub.textContent = "0 HTTP 206";
    } else if (cs.mode === "lazy-range") {
      const localBytes = (cs.indexBytes || 0) + (cs.cachedSegmentBytes || 0);
      const totalBytes = (cs.indexBytes || 0) + (cs.totalSegmentBytes || 0);
      const localPct = totalBytes > 0 ? (localBytes / totalBytes) * 100 : 100;
      const remotePct = Math.max(0, 100 - localPct);
      dom.opfsKpiCached.textContent = `${formatMiBValue(localBytes, 1)} / ${formatMiBValue(totalBytes, 1)} MiB`;
      dom.opfsKpiCachedSub.textContent = `${localPct.toFixed(1)}% local \u00b7 ${remotePct.toFixed(1)}% remote`;

      const hits = cs.hits || 0;
      const misses = cs.misses || 0;
      const totalReads = hits + misses;
      dom.opfsKpiHitrate.textContent = totalReads > 0
        ? `${((hits / totalReads) * 100).toFixed(1)}%`
        : "\u2014";
      dom.opfsKpiHitrateSub.textContent = `${formatInt(hits)} hits / ${formatInt(misses)} fetches`;

      dom.opfsKpiNet.textContent = formatIEC(cs.netBytes || 0, 1);
      dom.opfsKpiNetSub.textContent = `${formatInt(misses)} HTTP 206`;
    } else {
      dom.opfsKpiCached.textContent = formatIEC(cs.indexBytes || 0, 1);
      dom.opfsKpiCachedSub.textContent = "100% local (full pack)";
      dom.opfsKpiHitrate.textContent = "100%";
      dom.opfsKpiHitrateSub.textContent = "All reads local OPFS";
      dom.opfsKpiNet.textContent = "Full pack";
      dom.opfsKpiNetSub.textContent = "Range paging inactive";
    }

    if (state.quotaEstimate && state.quotaEstimate.quota > 0) {
      const { usage, quota } = state.quotaEstimate;
      const pct = (usage / quota) * 100;
      dom.opfsKpiQuota.textContent = formatIEC(usage, 1);
      dom.opfsKpiQuotaSub.textContent = `of ${formatIEC(quota, 1)} (${pct < 0.1 ? pct.toFixed(2) : pct.toFixed(1)}%)`;
    } else if (state.quotaEstimate) {
      dom.opfsKpiQuota.textContent = formatIEC(state.quotaEstimate.usage, 1);
      dom.opfsKpiQuotaSub.textContent = "Browser quota unavailable";
    } else {
      dom.opfsKpiQuota.textContent = "\u2014";
      dom.opfsKpiQuotaSub.textContent = "Estimate unavailable";
    }
  }

  function renderOpfsSegments() {
    const cs = state.cacheStatus;
    dom.opfsSegments.textContent = "";
    hidePieceTooltip();

    const blockSize = cs?.blockSize || 131072;
    dom.opfsBlockSizeLabel.textContent = `\u00b7 ${Math.round(blockSize / 1024)} KiB blocks`;

    const isLazy = cs?.mode === "lazy-range";
    dom.opfsModeEyebrow.textContent = isLazy
      ? "OPFS STORAGE \u00b7 INDEX-LOCAL, LOG-REMOTE"
      : "OPFS STORAGE \u00b7 FULL-PACK LOCAL MODE";

    // Top row: maindb/index.db (always 100% local)
    const indexRow = document.createElement("div");
    indexRow.className = "segment-row segment-row--index";

    const indexHead = document.createElement("div");
    indexHead.className = "segment-row-head";

    const indexPath = document.createElement("span");
    indexPath.className = "segment-path";
    indexPath.textContent = isLazy ? "maindb/index.db" : "/db (Full TreeDB Pack)";

    const indexMeta = document.createElement("div");
    indexMeta.className = "segment-meta tabular";
    const indexBytes = cs ? (cs.indexDbBytes || cs.indexBytes || 0) : 0;
    const indexSizeSpan = document.createElement("span");
    indexSizeSpan.textContent = `${formatIEC(indexBytes, 2)} \u00b7 100%`;
    const indexPill = document.createElement("span");
    indexPill.className = "segment-pill";
    indexPill.textContent = isLazy ? "LOCAL B+TREE INDEX" : "LOCAL OPFS";
    indexMeta.append(indexSizeSpan, indexPill);
    indexHead.append(indexPath, indexMeta);

    const indexBar = document.createElement("div");
    indexBar.className = "piece-bar-static";
    indexBar.title = "maindb/index.db \u00b7 100% resident in OPFS";

    indexRow.append(indexHead, indexBar);
    dom.opfsSegments.appendChild(indexRow);

    const segments = Array.isArray(cs?.segments) ? cs.segments : [];
    if (!isLazy || segments.length === 0) {
      const noteRow = document.createElement("div");
      noteRow.className = "segment-row";
      const note = document.createElement("p");
      note.className = "segment-note";
      note.textContent = isLazy
        ? "No remote value-log segments declared in manifest."
        : "This release manifest uses full-pack OPFS hydration. Publish a manifest with meta_file and remote_segments to enable 128 KiB lazy HTTP Range paging.";
      noteRow.appendChild(note);
      dom.opfsSegments.appendChild(noteRow);
      return;
    }

    const canvasesToDraw = [];
    for (const seg of segments) {
      const row = document.createElement("div");
      row.className = "segment-row";

      const head = document.createElement("div");
      head.className = "segment-row-head";

      const pathEl = document.createElement("span");
      pathEl.className = "segment-path";
      pathEl.textContent = seg.path;

      const meta = document.createElement("div");
      meta.className = "segment-meta tabular";
      const pct = seg.blocks > 0 ? ((seg.cachedBlocks / seg.blocks) * 100).toFixed(1) : "0.0";
      const statsText = document.createElement("span");
      statsText.textContent = `${formatInt(seg.cachedBlocks)} / ${formatInt(seg.blocks)} blocks (${pct}%) \u00b7 ${formatIEC(seg.cachedBytes, 1)} / ${formatIEC(seg.size, 1)}`;

      const evictBtn = document.createElement("button");
      evictBtn.type = "button";
      evictBtn.className = "tactile-btn tactile-btn--secondary tactile-btn--xs";
      evictBtn.textContent = "Evict";
      evictBtn.disabled = state.opfsBusy || seg.cachedBlocks === 0;
      evictBtn.title = `Evict cached OPFS blocks for ${seg.path}`;
      evictBtn.addEventListener("click", () => runOpfsMutation({ op: "evictSegment", path: seg.path }));

      meta.append(statsText, evictBtn);
      head.append(pathEl, meta);

      const canvas = document.createElement("canvas");
      canvas.className = "piece-bar";
      canvas.height = 22;
      canvas.setAttribute("aria-label", `${seg.path}: ${seg.cachedBlocks} of ${seg.blocks} blocks cached in OPFS`);

      const recentSet = new Set(Array.isArray(seg.recentBlocks) ? seg.recentBlocks : []);
      canvas.addEventListener("pointermove", ev => {
        const rect = canvas.getBoundingClientRect();
        if (rect.width <= 0 || seg.blocks <= 0) return;
        const relX = Math.max(0, Math.min(rect.width - 0.001, ev.clientX - rect.left));
        const blockIdx = Math.min(seg.blocks - 1, Math.floor((relX / rect.width) * seg.blocks));
        const offset = blockIdx * blockSize;
        const blockBytes = Math.min(blockSize, Math.max(0, seg.size - offset));
        const statusText = recentSet.has(blockIdx)
          ? "Active / Recent"
          : (isBitmapBitSet(seg.bitmap, blockIdx) ? "Cached in OPFS" : "Remote (Unfetched)");
        showPieceTooltip(
          ev.clientX,
          ev.clientY,
          `Block #${blockIdx} \u00b7 ${formatBlockRangeMiB(offset, blockBytes)} \u00b7 ${statusText}`
        );
      });
      canvas.addEventListener("pointerleave", hidePieceTooltip);

      row.append(head, canvas);
      dom.opfsSegments.appendChild(row);
      canvasesToDraw.push({ canvas, seg });
    }

    // Draw after DOM attachment so clientWidth is accurate
    requestAnimationFrame(() => {
      for (const item of canvasesToDraw) {
        drawPieceCanvas(item.canvas, item.seg);
      }
    });
  }

  function renderRangeIoFeed() {
    const events = state.rangeEvents;
    dom.opfsIoCount.textContent = `${formatInt(events.length)} ${events.length === 1 ? "event" : "events"}`;
    dom.opfsIoTbody.textContent = "";

    if (events.length === 0) {
      const tr = document.createElement("tr");
      tr.className = "opfs-io-empty";
      const td = document.createElement("td");
      td.colSpan = 6;
      td.textContent = state.cacheMode === "lazy-range"
        ? "No range reads yet \u2014 run a search to watch live 128 KiB block I/O."
        : "Range I/O feed is active in lazy-range mode.";
      tr.appendChild(td);
      dom.opfsIoTbody.appendChild(tr);
      return;
    }

    const frag = document.createDocumentFragment();
    for (const ev of events) {
      const tr = document.createElement("tr");

      const tdTime = document.createElement("td");
      tdTime.className = "col-mono tabular";
      tdTime.textContent = formatEventTime(ev.ts);

      const tdSeg = document.createElement("td");
      tdSeg.className = "col-mono";
      tdSeg.textContent = shortSegmentName(ev.seg);
      tdSeg.title = ev.seg;

      const tdBlock = document.createElement("td");
      tdBlock.className = "col-mono tabular";
      tdBlock.textContent = `#${ev.block}`;

      const tdRange = document.createElement("td");
      tdRange.className = "col-mono tabular";
      tdRange.textContent = formatBlockRangeMiB(ev.offset, ev.bytes);

      const tdSource = document.createElement("td");
      const pill = document.createElement("span");
      pill.className = `io-pill ${ev.hit ? "io-pill--hit" : "io-pill--miss"}`;
      pill.textContent = ev.hit ? "OPFS HIT" : "HTTP 206";
      tdSource.appendChild(pill);

      const tdMs = document.createElement("td");
      tdMs.className = "col-mono col-num tabular";
      tdMs.textContent = `${ev.ms.toFixed(1)} ms`;

      tr.append(tdTime, tdSeg, tdBlock, tdRange, tdSource, tdMs);
      frag.appendChild(tr);
    }
    dom.opfsIoTbody.appendChild(frag);
  }

  function updateOpfsToolbarState() {
    const cs = state.cacheStatus;
    const isLazy = cs?.mode === "lazy-range";
    const hasCachedBlocks = isLazy && (cs?.cachedSegmentBytes || 0) > 0;
    dom.opfsEvictColdestBtn.disabled = state.opfsBusy || !hasCachedBlocks;
    dom.opfsClearVlogBtn.disabled = state.opfsBusy || !hasCachedBlocks;
    dom.opfsWipeAllBtn.disabled = state.opfsBusy || state.hydrating;
  }

  function renderOpfsInspector() {
    renderOpfsKpis();
    renderOpfsSegments();
    updateOpfsToolbarState();
    renderRangeIoFeed();
  }

  async function runOpfsMutation(payload) {
    if (state.opfsBusy) return;
    state.opfsBusy = true;
    updateOpfsToolbarState();
    try {
      const status = await rpc(payload);
      if (status && typeof status === "object") {
        state.cacheStatus = status;
        updateOpfsTriggerMeter();
        syncDebugState();
      }
      await refreshQuotaEstimate();
    } catch (err) {
      showError(err?.code || "WORKER_ERROR", err?.message || String(err));
    } finally {
      state.opfsBusy = false;
      if (state.opfsOpen) {
        renderOpfsInspector();
      }
    }
  }

  async function openOpfsInspector() {
    state.opfsOpen = true;
    dom.opfsBackdrop.hidden = false;
    dom.opfsModal.hidden = false;
    dom.body.style.overflow = "hidden";
    renderOpfsInspector();
    dom.opfsClose.focus();

    refreshQuotaEstimate();
    if (state.ready) {
      try {
        const status = await rpc({ op: "cacheStatus" });
        if (status && typeof status === "object") {
          state.cacheStatus = status;
          state.cacheMode = status.mode || state.cacheMode;
          updateOpfsTriggerMeter();
          syncDebugState();
          if (state.opfsOpen) renderOpfsInspector();
        }
      } catch (_) {}
    }
  }

  function closeOpfsInspector() {
    if (!state.opfsOpen) return;
    state.opfsOpen = false;
    hidePieceTooltip();
    clearTimeout(recentFadeTimer);
    dom.opfsBackdrop.hidden = true;
    dom.opfsModal.hidden = true;
    dom.body.style.overflow = "";
  }

  // --- Event Wiring ---

  function resetAllFiltersAndSearch() {
    state.query = "";
    state.area = "";
    state.lab = "";
    state.repo = "";
    state.subarea = "";
    state.kind = "";
    state.megaOnly = false;
    state.carriersOnly = false;
    state.correctionsOnly = false;
    state.semantic = false;
    state.authorNorm = "";
    state.paperId = "";
    state.declId = 0;
    state.activeDecl = null;
    state.returnToPaper = null;
    state.randomMode = false;
    state.forceFeed = false;
    state.sort = "relevance";
    dom.searchInput.value = "";
    updateClearButton();
    syncUrlQuery();
    runSearch({ resetOffset: true });
  }

  dom.brandReset.addEventListener("click", e => {
    e.preventDefault();
    resetAllFiltersAndSearch();
    switchDirectoryTab("areas");
  });

  dom.miniOpfsInspectBtn.addEventListener("click", () => {
    if (state.opfsOpen) closeOpfsInspector();
    else openOpfsInspector();
  });

  if (dom.declRoomNextRandomBtn) {
    dom.declRoomNextRandomBtn.addEventListener("click", () => {
      triggerRandomMega();
    });
  }

  dom.atlasBrowseMegasBtn.addEventListener("click", () => {
    state.query = "";
    state.lab = "";
    state.area = "";
    state.subarea = "";
    state.kind = "";
    state.megaOnly = false;
    state.carriersOnly = false;
    state.forceFeed = true;
    dom.searchInput.value = "";
    updateClearButton();
    syncUrlQuery();
    runSearch({ resetOffset: true });
  });

  dom.statBtnDecls.addEventListener("click", () => {
    state.query = "";
    state.area = "";
    state.subarea = "";
    state.kind = "";
    state.megaOnly = false;
    state.carriersOnly = false;
    state.forceFeed = true;
    dom.searchInput.value = "";
    updateClearButton();
    syncUrlQuery();
    runSearch({ resetOffset: true });
    dom.feedView.scrollIntoView({ block: "start" });
  });

  dom.statBtnFiles.addEventListener("click", () => {
    state.query = "";
    state.area = "";
    state.subarea = "";
    state.kind = "";
    state.megaOnly = false;
    state.carriersOnly = false;
    state.forceFeed = true;
    dom.searchInput.value = "";
    updateClearButton();
    syncUrlQuery();
    runSearch({ resetOffset: true });
    dom.feedView.scrollIntoView({ block: "start" });
  });

  dom.statBtnAreas.addEventListener("click", () => {
    resetAllFiltersAndSearch();
    dom.atlasAreasSection.scrollIntoView({ block: "start" });
  });

  dom.statBtnMegas.addEventListener("click", () => {
    state.query = "";
    state.area = "";
    state.subarea = "";
    state.kind = "";
    state.megaOnly = true;
    state.carriersOnly = false;
    state.forceFeed = false;
    dom.searchInput.value = "";
    updateClearButton();
    syncUrlQuery();
    runSearch({ resetOffset: true });
    dom.feedView.scrollIntoView({ block: "start" });
  });

  dom.searchForm.addEventListener("submit", e => {
    e.preventDefault();
    state.declId = 0;
    state.activeDecl = null;
    state.paperId = "";
    state.query = dom.searchInput.value;
    updateClearButton();
    syncUrlQuery();
    runSearch({ resetOffset: true });
  });

  dom.searchInput.addEventListener("input", () => {
    state.declId = 0;
    state.activeDecl = null;
    state.paperId = "";
    state.query = dom.searchInput.value;
    updateClearButton();
    scheduleSearch();
  });

  dom.searchClear.addEventListener("click", () => {
    state.declId = 0;
    state.activeDecl = null;
    state.query = "";
    dom.searchInput.value = "";
    updateClearButton();
    syncUrlQuery();
    dom.searchInput.focus();
    runSearch({ resetOffset: true });
  });

  for (const btn of document.querySelectorAll("[data-example]")) {
    btn.addEventListener("click", () => {
      const q = btn.getAttribute("data-example") || "";
      state.declId = 0;
      state.activeDecl = null;
      state.paperId = "";
      state.authorNorm = "";
      state.query = q;
      dom.searchInput.value = q;
      updateClearButton();
      syncUrlQuery();
      runSearch({ resetOffset: true });
      dom.searchInput.focus();
    });
  }

  dom.sortSelect.addEventListener("change", () => {
    state.sort = dom.sortSelect.value;
    runSearch({ resetOffset: true });
  });

  dom.toggleMega.addEventListener("change", () => {
    state.megaOnly = dom.toggleMega.checked;
    runSearch({ resetOffset: true });
  });

  dom.toggleCarriers.addEventListener("change", () => {
    state.carriersOnly = dom.toggleCarriers.checked;
    runSearch({ resetOffset: true });
  });

  dom.resetFiltersBtn.addEventListener("click", () => {
    state.lab = "";
    state.repo = "";
    state.area = "";
    state.subarea = "";
    state.kind = "";
    state.megaOnly = false;
    state.carriersOnly = false;
    state.correctionsOnly = false;
    state.semantic = false;
    state.authorNorm = "";
    state.paperId = "";
    state.declId = 0;
    state.activeDecl = null;
    state.forceFeed = false;
    state.sort = "relevance";
    syncUrlQuery();
    runSearch({ resetOffset: true });
  });

  dom.emptyClearBtn.addEventListener("click", resetAllFiltersAndSearch);

  dom.loadMoreBtn.addEventListener("click", () => {
    state.offset = state.hits.length;
    runSearch({ resetOffset: false });
  });

  dom.mobileFilterToggle.addEventListener("click", () => {
    const isOpen = dom.facetRail.classList.toggle("is-open");
    dom.mobileFilterToggle.setAttribute("aria-expanded", String(isOpen));
  });

  dom.resyncBtn.addEventListener("click", async () => {
    if (!searchConfigReady) return;
    closeDeclRoom();
    closeOpfsInspector();
    state.rangeEvents = [];
    try {
      await rpc({ op: "clearCache", store: searchConfig.storeName }).catch(() => {});
    } catch (_) {}
    await hydrateAndBoot({ force: true });
  });

  dom.opfsInspectorBtn.addEventListener("click", () => {
    if (state.opfsOpen) closeOpfsInspector();
    else openOpfsInspector();
  });

  dom.opfsClose.addEventListener("click", closeOpfsInspector);
  dom.opfsBackdrop.addEventListener("click", closeOpfsInspector);

  dom.opfsEvictColdestBtn.addEventListener("click", () => {
    runOpfsMutation({ op: "evictColdest", fraction: 0.5 });
  });

  dom.opfsClearVlogBtn.addEventListener("click", () => {
    runOpfsMutation({ op: "clearValueLogCache" });
  });

  dom.opfsWipeAllBtn.addEventListener("click", async () => {
    closeOpfsInspector();
    closeDeclRoom();
    try {
      await rpc({ op: "wipeCache" });
    } catch (err) {
      showError(err.code || "WORKER_ERROR", err.message);
      return;
    }
    state.rangeEvents = [];
    state.cacheStatus = null;
    updateOpfsTriggerMeter();
    await hydrateAndBoot({ force: true });
  });

  window.addEventListener("resize", () => {
    drawMiniPieceBar();
    if (state.opfsOpen) {
      renderOpfsSegments();
    }
  });

  if (dom.appReloadBtn) {
    dom.appReloadBtn.addEventListener("click", () => {
      window.location.reload();
    });
  }

  if (dom.appUpdateDismissBtn) {
    dom.appUpdateDismissBtn.addEventListener("click", () => {
      appVersion.dismissed = appVersion.detected ? { ...appVersion.detected } : null;
      hideAppUpdateBanner();
    });
  }

  if (dom.errorReloadBtn) {
    dom.errorReloadBtn.addEventListener("click", () => {
      window.location.reload();
    });
  }

  dom.errorRetryBtn.addEventListener("click", () => {
    resetWorker();
    hydrateAndBoot({ force: false });
  });

  dom.errorClearBtn.addEventListener("click", async () => {
    try {
      await rpc({ op: "wipeCache" });
    } catch (_) {
      resetWorker();
    }
    hydrateAndBoot({ force: true });
  });

  if (dom.declRoomCopyImport) {
    dom.declRoomCopyImport.addEventListener("click", async () => {
      const text = dom.declRoomImportCode?.textContent || "";
      if (!text) return;
      try {
        await navigator.clipboard.writeText(text);
        dom.declRoomCopyImport.textContent = "Copied!";
        setTimeout(() => {
          if (dom.declRoomCopyImport.textContent === "Copied!") {
            dom.declRoomCopyImport.textContent = "Copy import";
          }
        }, 1400);
      } catch (_) {
        dom.declRoomCopyImport.textContent = "Copy failed";
      }
    });
  }

  // Global keyboard shortcuts: /, ArrowUp, ArrowDown, Enter, r (random mode), Escape
  document.addEventListener("keydown", e => {
    const target = e.target;
    const isInput = target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA" || target.tagName === "SELECT");

    if (e.key === "Escape") {
      if (state.opfsOpen) {
        e.preventDefault();
        closeOpfsInspector();
        return;
      }
      const fsGraph = document.querySelector(".bp-container--fullscreen");
      if (fsGraph && typeof fsGraph._bpCloseFullscreen === "function") {
        e.preventDefault();
        fsGraph._bpCloseFullscreen();
        return;
      }
      if (state.declId > 0 || state.activeDecl) {
        e.preventDefault();
        closeDeclRoom();
        return;
      }
      if (document.activeElement === dom.searchInput) {
        if (state.query) {
          state.query = "";
          dom.searchInput.value = "";
          updateClearButton();
          syncUrlQuery();
          runSearch({ resetOffset: true });
        } else {
          dom.searchInput.blur();
        }
      }
      return;
    }

    if (state.opfsOpen) return;

    if (e.key === "r" && !isInput && !e.ctrlKey && !e.metaKey && !e.altKey && state.randomMode && (state.declId > 0 || state.activeDecl)) {
      e.preventDefault();
      triggerRandomMega();
      return;
    }

    if (e.key === "/" && !isInput && !e.ctrlKey && !e.metaKey && !e.altKey) {
      e.preventDefault();
      dom.searchInput.focus();
      dom.searchInput.select();
      return;
    }

    if (e.key === "ArrowDown" && state.hits.length > 0 && (!isInput || target === dom.searchInput)) {
      e.preventDefault();
      setSelectedIndex(state.selectedIndex + 1, true);
      return;
    }

    if (e.key === "ArrowUp" && state.hits.length > 0 && (!isInput || target === dom.searchInput)) {
      e.preventDefault();
      setSelectedIndex(state.selectedIndex <= 0 ? 0 : state.selectedIndex - 1, true);
      return;
    }

    if (e.key === "Enter" && target === dom.searchInput && state.hits.length > 0 && state.selectedIndex >= 0) {
      e.preventDefault();
      openDeclRoom(state.hits[state.selectedIndex]);
    }
  });

  // --- Theme Toggle (Sun / Moon, follows OS prefers-color-scheme by default) ---
  const THEME_STORAGE_KEY = "treedb-theme";
  const themeMediaQuery = window.matchMedia ? window.matchMedia("(prefers-color-scheme: dark)") : null;

  function getSystemTheme() {
    return themeMediaQuery && themeMediaQuery.matches ? "dark" : "light";
  }

  function getActiveTheme() {
    return document.documentElement.dataset.theme === "dark" ? "dark" : "light";
  }

  function syncThemeToggle(resolved) {
    if (!dom.themeToggleBtn) return;
    const label = resolved === "dark" ? "Switch to light mode" : "Switch to dark mode";
    dom.themeToggleBtn.setAttribute("aria-label", label);
    dom.themeToggleBtn.setAttribute("title", label);
  }

  function redrawThemeCanvases() {
    drawMiniPieceBar();
    if (state.opfsOpen && typeof renderOpfsSegments === "function") {
      renderOpfsSegments();
    }
  }

  function applyTheme(theme, persist) {
    const resolved = theme === "dark" ? "dark" : "light";
    document.documentElement.dataset.theme = resolved;
    document.documentElement.style.colorScheme = resolved;
    if (persist) {
      try {
        if (resolved === getSystemTheme()) {
          localStorage.removeItem(THEME_STORAGE_KEY);
        } else {
          localStorage.setItem(THEME_STORAGE_KEY, resolved);
        }
      } catch (_) {}
    }
    syncThemeToggle(resolved);
    redrawThemeCanvases();
  }

  function initThemeToggle() {
    syncThemeToggle(getActiveTheme());
    if (dom.themeToggleBtn) {
      dom.themeToggleBtn.addEventListener("click", () => {
        const next = getActiveTheme() === "dark" ? "light" : "dark";
        applyTheme(next, true);
      });
    }
    window.addEventListener("treedb-theme-change", () => {
      syncThemeToggle(getActiveTheme());
      redrawThemeCanvases();
    });
    window.addEventListener("storage", e => {
      if (e.key === THEME_STORAGE_KEY || e.key === null) {
        const next = e.newValue === "light" || e.newValue === "dark" ? e.newValue : getSystemTheme();
        applyTheme(next, false);
      }
    });
  }

  initThemeToggle();

  // --- Boot ---
  const initParams = new URLSearchParams(window.location.search);
  const initialQ = initParams.get("q") || "";
  const initialLab = initParams.get("lab") || "";
  const initialKind = initParams.get("kind") || "";
  const initialArea = initParams.get("area") || "";
  const initialSubarea = initParams.get("subarea") || "";
  if (initialQ) {
    state.query = initialQ;
    dom.searchInput.value = initialQ;
    updateClearButton();
  }
  if (initialLab) {
    state.lab = initialLab;
  }
  if (initialKind) {
    state.kind = initialKind;
  }
  // --- Directory Tabs (Areas, Sources & Repos, Authors & Collaboration Graph, Lean Corrections) ---

  function switchDirectoryTab(tab) {
    if (tab === "corrections") {
      state.dirTab = "areas";
      state.authorNorm = "";
      state.correctionsOnly = true;
      state.forceFeed = true;
      syncUrlQuery();
      updateWorkspaceView();
      runSearch({ resetOffset: true });
      return;
    }
    state.dirTab = tab || "areas";
    syncUrlQuery();
    const tabs = [
      [dom.dirTabAreas, "areas"],
      [dom.dirTabRepos, "repos"],
      [dom.dirTabAuthors, "authors"]
    ];
    for (const [btn, key] of tabs) {
      const active = state.dirTab === key;
      if (btn) {
        btn.classList.toggle("is-active", active);
        btn.setAttribute("aria-selected", String(active));
      }
    }
    // On default "areas" homepage, show BOTH Mathematical Areas AND Authors (sorted by count desc) stacked!
    if (dom.atlasAreasSection) dom.atlasAreasSection.hidden = state.dirTab !== "areas";
    if (dom.directoryReposSection) dom.directoryReposSection.hidden = state.dirTab !== "repos";
    if (dom.directoryAuthorsSection) dom.directoryAuthorsSection.hidden = (state.dirTab !== "areas" && state.dirTab !== "authors");
    if (dom.atlasSpotlightSection) dom.atlasSpotlightSection.hidden = true;

    if (state.dirTab === "repos") {
      renderReposDirectory();
    } else if (state.dirTab === "authors") {
      loadAuthorsDirectory({ reset: true });
    }
    syncWorkspaceNavActive();
  }

  function navigateToWorkspaceSection(section, { scrollToWorkspace = false } = {}) {
    if (dom.paperRoomGraphContainer && typeof dom.paperRoomGraphContainer._bpCloseFullscreen === "function") {
      dom.paperRoomGraphContainer._bpCloseFullscreen();
    }
    if (dom.declRoomGraphContainer && typeof dom.declRoomGraphContainer._bpCloseFullscreen === "function") {
      dom.declRoomGraphContainer._bpCloseFullscreen();
    }
    state.declId = 0;
    state.activeDecl = null;
    state.returnToPaper = null;
    state.randomMode = false;
    state.lastRandomMeta = null;
    state.paperId = "";
    state.activePaper = null;
    state.authorNorm = "";
    state.area = "";
    state.subarea = "";
    state.lab = "";
    state.repo = "";
    state.kind = "";
    state.megaOnly = false;
    state.carriersOnly = false;

    if (section === "corrections") {
      state.query = "";
      if (dom.searchInput) dom.searchInput.value = "";
      updateClearButton();
      state.correctionsOnly = true;
      state.forceFeed = true;
      state.dirTab = "areas";
      syncUrlQuery();
      updateWorkspaceView();
      runSearch({ resetOffset: true });
    } else if (section === "search") {
      state.correctionsOnly = false;
      state.forceFeed = true;
      syncUrlQuery();
      updateWorkspaceView();
      runSearch({ resetOffset: true });
      if (dom.searchInput && !dom.searchInput.disabled) {
        dom.searchInput.focus();
      }
    } else {
      state.query = "";
      if (dom.searchInput) dom.searchInput.value = "";
      updateClearButton();
      state.correctionsOnly = false;
      state.forceFeed = false;
      updateWorkspaceView();
      renderAtlasView();
      switchDirectoryTab(section || "areas");
    }

    if (scrollToWorkspace && dom.workspaceNav) {
      dom.workspaceNav.scrollIntoView({ behavior: "smooth", block: "start" });
    }
  }

  function renderReposDirectory() {
    if (!dom.directoryReposGrid) return;
    const repos = Array.isArray(state.manifest?.repos) ? state.manifest.repos : [];
    const labs = Array.isArray(state.manifest?.labs) ? state.manifest.labs : [];

    if (dom.repoLabPills) {
      dom.repoLabPills.textContent = "";
      const allBtn = document.createElement("button");
      allBtn.type = "button";
      allBtn.className = "facet-chip" + (!state.repoDirLab ? " is-active" : "");
      allBtn.textContent = `All sources (${repos.length} repos)`;
      allBtn.addEventListener("click", () => {
        state.repoDirLab = "";
        renderReposDirectory();
      });
      dom.repoLabPills.appendChild(allBtn);
      for (const l of labs) {
        const b = document.createElement("button");
        b.type = "button";
        b.className = "facet-chip" + (state.repoDirLab === l.name ? " is-active" : "");
        b.textContent = `${l.name} (${formatInt(l.count)})`;
        b.addEventListener("click", () => {
          state.repoDirLab = state.repoDirLab === l.name ? "" : l.name;
          renderReposDirectory();
        });
        dom.repoLabPills.appendChild(b);
      }
    }

    const q = (state.repoDirQuery || "").toLowerCase().trim();
    const filtered = repos.filter(r => {
      if (state.repoDirLab && r.lab !== state.repoDirLab) return false;
      if (!q) return true;
      return (r.repo || "").toLowerCase().includes(q) ||
        (r.lab || "").toLowerCase().includes(q) ||
        (r.description || "").toLowerCase().includes(q);
    });

    dom.directoryReposGrid.textContent = "";
    const frag = document.createDocumentFragment();
    for (const r of filtered) {
      const card = document.createElement("article");
      card.className = "atlas-area-card";
      card.tabIndex = 0;

      const head = document.createElement("div");
      head.className = "atlas-area-head";
      const title = document.createElement("h3");
      title.className = "atlas-area-title";
      title.textContent = r.repo;
      const arrow = document.createElement("span");
      arrow.className = "atlas-area-arrow";
      arrow.textContent = "\u2192";
      head.append(title, arrow);

      const desc = document.createElement("p");
      desc.className = "atlas-area-desc";
      desc.textContent = `${r.lab}${r.description ? " \u00b7 " + r.description : ""}`;

      const kpis = document.createElement("div");
      kpis.className = "atlas-area-kpis tabular";
      const bits = [`${formatInt(r.decls || 0)} decls`, `${formatInt(r.files || 0)} files`];
      if (r.manuscripts > 0) bits.push(`${formatInt(r.manuscripts)} papers`);
      kpis.textContent = bits.join(" \u00b7 ");

      card.append(head, desc, kpis);
      const openRepo = () => {
        state.authorNorm = "";
        state.paperId = "";
        state.lab = "";
        state.repo = r.repo;
        state.kind = (r.manuscripts || 0) > 0 ? "manuscript" : "";
        state.area = "";
        state.subarea = "";
        state.forceFeed = true;
        syncUrlQuery();
        updateWorkspaceView();
        runSearch({ resetOffset: true });
      };
      card.addEventListener("click", openRepo);
      card.addEventListener("keydown", e => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); openRepo(); } });
      frag.appendChild(card);
    }
    dom.directoryReposGrid.appendChild(frag);
  }

  const AUTHORS_PER_PAGE = 12;
  let sidebarAuthorsPopulated = false;
  async function loadAuthorsDirectory({ reset = true } = {}) {
    if (!state.ready || !dom.directoryAuthorsGrid) return;
    if (reset) {
      state.authorsPage = 0;
    }
    const offset = state.authorsPage * AUTHORS_PER_PAGE;
    dom.directoryAuthorsGrid.innerHTML = '<div class="search-loading-state">Loading authors&hellip;</div>';
    const effectiveAuthorQ = [state.authorsQuery, dom.authorAreaFilter?.value || ""].filter(Boolean).join(" ").trim();
    try {
      const res = await rpc({ op: "authors", q: effectiveAuthorQ, limit: AUTHORS_PER_PAGE, offset });
      const batch = Array.isArray(res?.authors) ? res.authors : [];
      state.authorsTotal = typeof res?.total === "number" ? res.total : batch.length;
      state.authorsList = batch;

      // Populate top authors in sidebar Filters rail once (sorted by paper count desc).
      if (!sidebarAuthorsPopulated && !state.authorsQuery && state.authorsPage === 0 && batch.length > 0 && dom.authorFacetGroup && dom.authorFacets) {
        sidebarAuthorsPopulated = true;
        dom.authorFacetGroup.hidden = false;
        dom.authorFacets.textContent = "";
        for (const a of batch.slice(0, 10)) {
          const btn = document.createElement("button");
          btn.type = "button";
          btn.className = "area-row";
          const nm = document.createElement("span");
          nm.className = "area-row-name";
          nm.textContent = a.name;
          const cnt = document.createElement("span");
          cnt.className = "facet-count tabular";
          cnt.textContent = formatInt(a.papers);
          btn.append(nm, cnt);
          btn.addEventListener("click", () => enterAuthorRoom(a.norm));
          dom.authorFacets.appendChild(btn);
        }
      }

      dom.directoryAuthorsGrid.textContent = "";
      if (state.authorsList.length === 0) {
        dom.directoryAuthorsGrid.innerHTML = '<div class="search-loading-state">No matching authors found.</div>';
        if (dom.authorsPager) dom.authorsPager.hidden = true;
        return;
      }
      const frag = document.createDocumentFragment();
      for (const a of state.authorsList) {
        const card = document.createElement("article");
        card.className = "atlas-area-card";
        card.tabIndex = 0;

        const head = document.createElement("div");
        head.className = "atlas-area-head";
        const title = document.createElement("h3");
        title.className = "atlas-area-title";
        title.textContent = a.name;
        const arrow = document.createElement("span");
        arrow.className = "atlas-area-arrow";
        arrow.textContent = "\u2192";
        head.append(title, arrow);

        const desc = document.createElement("p");
        desc.className = "atlas-area-desc";
        const areaStr = Array.isArray(a.top_areas) && a.top_areas.length > 0 ? a.top_areas.join(" \u00b7 ") : "Mathematics";
        const yrs = a.year_min && a.year_max ? (a.year_min === a.year_max ? ` (${a.year_min})` : ` (${a.year_min}\u2013${a.year_max})`) : "";
        desc.textContent = areaStr + yrs;

        const kpis = document.createElement("div");
        kpis.className = "atlas-area-kpis tabular";
        const bits = [`${formatInt(a.papers)} ${a.papers === 1 ? "paper" : "papers"}`, `${formatInt(a.coauthors_count || 0)} co-authors`];
        if (a.corrections > 0) bits.push(`${formatInt(a.corrections)} Lean corrections`);
        kpis.textContent = bits.join(" \u00b7 ");

        card.append(head, desc, kpis);
        const openA = () => enterAuthorRoom(a.norm);
        card.addEventListener("click", openA);
        card.addEventListener("keydown", e => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); openA(); } });
        frag.appendChild(card);
      }
      dom.directoryAuthorsGrid.appendChild(frag);

      const totalAuthorPages = Math.max(1, Math.ceil(state.authorsTotal / AUTHORS_PER_PAGE));
      if (dom.authorsPager && dom.authorsPageInfo && dom.authorsPrevBtn && dom.authorsNextBtn) {
        dom.authorsPager.hidden = totalAuthorPages <= 1;
        dom.authorsPageInfo.textContent = `Page ${state.authorsPage + 1} / ${totalAuthorPages} (${formatInt(state.authorsTotal)})`;
        dom.authorsPrevBtn.disabled = state.authorsPage <= 0;
        dom.authorsNextBtn.disabled = state.authorsPage >= totalAuthorPages - 1;
      }
    } catch (_) {
      dom.directoryAuthorsGrid.innerHTML = '<div class="search-loading-state">Authors index is loading&hellip;</div>';
    }
  }

  function renderCoauthorGraphSVG(author) {
    if (!dom.authorGraphSvg) return;
    const coauthors = Array.isArray(author.coauthors) ? author.coauthors.slice(0, 14) : [];
    dom.authorGraphSvg.textContent = "";
    if (coauthors.length === 0) return;

    const W = 720, H = 260, cx = W / 2, cy = H / 2;
    const rx = 250, ry = 95;
    const ns = "http://www.w3.org/2000/svg";
    const svg = document.createElementNS(ns, "svg");
    svg.setAttribute("viewBox", `0 0 ${W} ${H}`);
    svg.setAttribute("role", "img");
    svg.setAttribute("aria-label", `Co-author collaboration graph for ${author.name}`);

    coauthors.forEach((co, idx) => {
      const angle = (2 * Math.PI * idx) / coauthors.length - Math.PI / 2;
      const x = cx + Math.cos(angle) * rx;
      const y = cy + Math.sin(angle) * ry;

      const line = document.createElementNS(ns, "line");
      line.setAttribute("x1", String(cx));
      line.setAttribute("y1", String(cy));
      line.setAttribute("x2", String(x));
      line.setAttribute("y2", String(y));
      line.setAttribute("stroke", "currentColor");
      line.setAttribute("stroke-opacity", "0.28");
      line.setAttribute("stroke-width", String(Math.min(4, 1 + (co.shared_papers || 1))));
      svg.appendChild(line);

      const g = document.createElementNS(ns, "g");
      g.style.cursor = "pointer";
      g.addEventListener("click", () => enterAuthorRoom(co.norm));

      const circle = document.createElementNS(ns, "circle");
      circle.setAttribute("cx", String(x));
      circle.setAttribute("cy", String(y));
      circle.setAttribute("r", String(Math.min(13, 6 + (co.shared_papers || 1) * 1.5)));
      circle.setAttribute("fill", "var(--surface, #fff)");
      circle.setAttribute("stroke", "var(--accent, #2e6f40)");
      circle.setAttribute("stroke-width", "2");

      const label = document.createElementNS(ns, "text");
      label.setAttribute("x", String(x));
      label.setAttribute("y", String(y + (y < cy ? -14 : 20)));
      label.setAttribute("text-anchor", "middle");
      label.setAttribute("font-size", "11");
      label.setAttribute("fill", "currentColor");
      label.textContent = co.name.length > 20 ? co.name.slice(0, 19) + "\u2026" : co.name;

      g.append(circle, label);
      svg.appendChild(g);
    });

    const centerCircle = document.createElementNS(ns, "circle");
    centerCircle.setAttribute("cx", String(cx));
    centerCircle.setAttribute("cy", String(cy));
    centerCircle.setAttribute("r", "16");
    centerCircle.setAttribute("fill", "var(--accent, #2e6f40)");
    const centerLabel = document.createElementNS(ns, "text");
    centerLabel.setAttribute("x", String(cx));
    centerLabel.setAttribute("y", String(cy + 30));
    centerLabel.setAttribute("text-anchor", "middle");
    centerLabel.setAttribute("font-size", "12.5");
    centerLabel.setAttribute("font-weight", "600");
    centerLabel.setAttribute("fill", "currentColor");
    centerLabel.textContent = author.name;
    svg.append(centerCircle, centerLabel);

    dom.authorGraphSvg.appendChild(svg);
  }

  async function enterAuthorRoom(norm, { skipUrlSync = false } = {}) {
    if (!norm || !dom.authorRoom) return;
    state.declId = 0;
    state.activeDecl = null;
    state.paperId = "";
    state.authorNorm = norm;
    state.query = "";
    dom.searchInput.value = "";
    updateClearButton();
    if (!skipUrlSync) syncUrlQuery();
    updateWorkspaceView();

    dom.authorTitle.textContent = "Loading author\u2026";
    dom.authorSubtitle.textContent = "";
    dom.authorKpis.textContent = "";
    dom.authorGraphWrap.hidden = true;
    dom.authorPapersList.innerHTML = '<div class="search-loading-state">Loading formalized papers &amp; co-author graph&hellip;</div>';

    try {
      const res = await rpc({ op: "authorDetail", norm });
      const author = res?.author;
      if (!author) throw new Error("Author not found");

      dom.authorBreadcrumb.textContent = "";
      const backBtn = document.createElement("button");
      backBtn.type = "button";
      backBtn.className = "crumb-chip";
      backBtn.textContent = "\u2190 All Authors";
      backBtn.addEventListener("click", () => {
        state.authorNorm = "";
        state.dirTab = "authors";
        syncUrlQuery();
        updateWorkspaceView();
        renderAtlasView();
        switchDirectoryTab("authors");
      });
      dom.authorBreadcrumb.append(backBtn, document.createTextNode(` \u00b7 ${author.name}`));

      dom.authorTitle.textContent = author.name;
      const topAreas = (author.areas || []).slice(0, 4).map(a => `${a.name} (${a.count})`).join(" \u00b7 ");
      dom.authorSubtitle.textContent = topAreas || "Formalized mathematics author";

      dom.authorKpis.textContent = "";
      const kpis = [
        `${formatInt((author.papers || []).length)} papers`,
        `${formatInt(author.total_decls || 0)} decls`,
        `${formatInt((author.coauthors || []).length)} co-authors`
      ];
      if (author.corrections > 0) kpis.push(`${formatInt(author.corrections)} Lean corrections`);
      for (const k of kpis) {
        const sp = document.createElement("span");
        sp.className = "kpi-pill";
        sp.textContent = k;
        dom.authorKpis.appendChild(sp);
      }

      const coauthors = Array.isArray(author.coauthors) ? author.coauthors : [];
      if (coauthors.length > 0) {
        dom.authorGraphWrap.hidden = false;
        const renderCoauthors = (expanded) => {
          dom.authorCoauthorsStrip.textContent = "";
          const shown = expanded ? coauthors : coauthors.slice(0, 8);
          for (const co of shown) {
            const b = document.createElement("button");
            b.type = "button";
            b.className = "facet-chip";
            b.textContent = `${co.name} (${co.shared_papers})`;
            b.addEventListener("click", () => enterAuthorRoom(co.norm));
            dom.authorCoauthorsStrip.appendChild(b);
          }
          if (!expanded && coauthors.length > 8) {
            const moreBtn = document.createElement("button");
            moreBtn.type = "button";
            moreBtn.className = "facet-chip facet-chip--more";
            moreBtn.textContent = `+${coauthors.length - 8} more`;
            moreBtn.addEventListener("click", () => renderCoauthors(true));
            dom.authorCoauthorsStrip.appendChild(moreBtn);
          }
        };
        renderCoauthors(false);
      } else {
        dom.authorGraphWrap.hidden = true;
      }

      dom.authorPapersList.textContent = "";
      const papers = Array.isArray(author.papers) ? author.papers : [];
      if (papers.length === 0) {
        dom.authorPapersList.innerHTML = '<div class="search-loading-state">No formalized papers found for this author.</div>';
        return;
      }
      const frag = document.createDocumentFragment();
      for (const p of papers) {
        const card = document.createElement("article");
        card.className = "result-card";
        card.tabIndex = 0;

        const top = document.createElement("div");
        top.className = "card-top";
        const badges = document.createElement("div");
        badges.className = "card-badges";
        badges.appendChild(makeBadge("Formalized Paper", "badge--lab"));
        if (p.area) badges.appendChild(makeBadge(p.area, "badge--kind-theorem"));
        if (p.has_correction) badges.appendChild(makeBadge("Lean Correction", "badge--correction"));
        top.appendChild(badges);
        if (p.year) {
          const yr = document.createElement("span");
          yr.className = "card-location tabular";
          yr.textContent = String(p.year);
          top.appendChild(yr);
        }

        const titleEl = document.createElement("h3");
        titleEl.className = "card-name";
        appendMathTitle(titleEl, p.title || p.id);

        const metaEl = document.createElement("p");
        metaEl.className = "card-doc";
        metaEl.textContent = [p.authors, `${formatInt(p.decls || 0)} declarations`, p.repo].filter(Boolean).join(" \u00b7 ");

        card.append(top, titleEl, metaEl);
        if (p.correction_note) {
          const noteEl = document.createElement("p");
          noteEl.className = "paper-correction-banner";
          noteEl.textContent = p.correction_note;
          card.appendChild(noteEl);
        }
        const openP = () => openPaperDossier(p.id, p);
        card.addEventListener("click", openP);
        card.addEventListener("keydown", e => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); openP(); } });
        frag.appendChild(card);
      }
      dom.authorPapersList.appendChild(frag);
    } catch (_) {
      // Fallback: run a normal text search for the author's name if not in top-3000 author directory.
      state.authorNorm = "";
      state.query = norm;
      dom.searchInput.value = norm;
      updateClearButton();
      syncUrlQuery();
      updateWorkspaceView();
      runSearch({ resetOffset: true });
    }
  }

  // Wire Directory, Repo Filter, Corrections Filter, and Agent Skill Copy Controls
  for (const btn of [dom.dirTabAreas, dom.dirTabRepos, dom.dirTabAuthors, dom.dirTabCorrections]) {
    if (!btn) continue;
    btn.addEventListener("click", () => switchDirectoryTab(btn.dataset.dirTab));
  }
  // Wire Section Pagers, Search Scope, and Indexed Sources Modal
  if (dom.areasPrevBtn) {
    dom.areasPrevBtn.addEventListener("click", () => {
      if (state.areasPage > 0) { state.areasPage--; renderAtlasView(); }
    });
  }
  if (dom.areasNextBtn) {
    dom.areasNextBtn.addEventListener("click", () => {
      state.areasPage++; renderAtlasView();
    });
  }
  if (dom.authorsPrevBtn) {
    dom.authorsPrevBtn.addEventListener("click", () => {
      if (state.authorsPage > 0) { state.authorsPage--; loadAuthorsDirectory({ reset: false }); }
    });
  }
  if (dom.authorsNextBtn) {
    dom.authorsNextBtn.addEventListener("click", () => {
      state.authorsPage++; loadAuthorsDirectory({ reset: false });
    });
  }
  if (dom.searchScope) {
    dom.searchScope.addEventListener("change", () => {
      const scope = dom.searchScope.value;
      if (scope === "authors") {
        state.authorNorm = "";
        state.kind = "";
        state.correctionsOnly = false;
        state.forceFeed = false;
        state.authorsQuery = state.query;
        if (dom.authorDirFilter) dom.authorDirFilter.value = state.query;
        state.query = "";
        updateWorkspaceView();
        switchDirectoryTab("authors");
        return;
      }
      state.authorNorm = "";
      state.kind = scope === "papers" ? "manuscript" : (scope === "lean" ? "theorem" : "");
      state.correctionsOnly = scope === "corrections";
      state.forceFeed = Boolean(state.kind || state.correctionsOnly || state.query);
      syncUrlQuery();
      updateWorkspaceView();
      runSearch({ resetOffset: true });
    });
  }

  if (dom.openSourcesDrawerBtn) {
    dom.openSourcesDrawerBtn.addEventListener("click", () => {
      navigateToWorkspaceSection("repos", { scrollToWorkspace: true });
    });
  }
  for (const btn of [dom.wsNavAreas, dom.wsNavAuthors, dom.wsNavRepos, dom.wsNavCorrections, dom.wsNavSearch]) {
    if (!btn) continue;
    btn.addEventListener("click", () => navigateToWorkspaceSection(btn.dataset.wsNav));
  }

  if (dom.atlasAreasMoreBtn) {
    dom.atlasAreasMoreBtn.addEventListener("click", () => {
      state.showAllAreas = true;
      renderAtlasView();
    });
  }
  if (dom.repoDirFilter) {
    dom.repoDirFilter.addEventListener("input", () => {
      state.repoDirQuery = dom.repoDirFilter.value || "";
      renderReposDirectory();
    });
  }
  if (dom.authorAreaFilter) {
    dom.authorAreaFilter.addEventListener("change", () => loadAuthorsDirectory({ reset: true }));
  }
  if (dom.authorDirFilter) {
    let authorTimer = null;
    dom.authorDirFilter.addEventListener("input", () => {
      state.authorsQuery = dom.authorDirFilter.value || "";
      clearTimeout(authorTimer);
      authorTimer = setTimeout(() => loadAuthorsDirectory({ reset: true }), 180);
    });
  }
  if (dom.authorsMoreBtn) {
    dom.authorsMoreBtn.addEventListener("click", () => loadAuthorsDirectory({ reset: false }));
  }
  if (dom.repoSelect) {
    dom.repoSelect.addEventListener("change", () => {
      state.authorNorm = "";
      state.repo = dom.repoSelect.value || "";
      state.forceFeed = Boolean(state.repo);
      syncUrlQuery();
      updateWorkspaceView();
      runSearch({ resetOffset: true });
    });
  }
  if (dom.toggleCorrections) {
    dom.toggleCorrections.addEventListener("change", () => {
      state.authorNorm = "";
      state.correctionsOnly = dom.toggleCorrections.checked;
      state.forceFeed = state.correctionsOnly;
      syncUrlQuery();
      updateWorkspaceView();
      runSearch({ resetOffset: true });
    });
  }
  if (dom.toggleSemantic) {
    dom.toggleSemantic.addEventListener("change", () => {
      state.semantic = dom.toggleSemantic.checked;
      syncUrlQuery();
      if (state.query || !isAtlasLandingMode()) {
        runSearch({ resetOffset: true });
      } else {
        renderFacets();
        renderActivePills();
      }
    });
  }
  const agentCtaDropdown = $("agent-cta-dropdown");
  const agentCtaTrigger = $("agent-cta-trigger");
  if (agentCtaTrigger && agentCtaDropdown) {
    agentCtaTrigger.addEventListener("click", e => {
      e.stopPropagation();
      const open = agentCtaDropdown.classList.toggle("is-open");
      agentCtaTrigger.setAttribute("aria-expanded", String(open));
    });
    document.addEventListener("click", e => {
      if (!agentCtaDropdown.contains(e.target)) {
        agentCtaDropdown.classList.remove("is-open");
        agentCtaTrigger.setAttribute("aria-expanded", "false");
      }
    });
  }
  if (dom.copySkillBtn) {
    dom.copySkillBtn.addEventListener("click", async () => {
      const prompt = `Read ${searchConfig.urls.skill} and use the ${searchConfig.branding.shortName} TreeDB object-store index (3.77M+ Lean 4 theorems, 24k+ formalized papers, authors & corrections) for mathematical research.`;
      try {
        await navigator.clipboard.writeText(prompt);
        dom.copySkillBtn.textContent = "Copied Skill Prompt \u2713";
        setTimeout(() => { dom.copySkillBtn.textContent = "Copy Agent Skill Prompt"; }, 1800);
      } catch (_) {}
    });
  }
  if (dom.copyMcpBtn) {
    dom.copyMcpBtn.addEventListener("click", async () => {
      const snippet = `curl -L https://github.com/tree-db/frontier-math/releases/download/treedb-index-latest/formal-papers-treedb.tar.gz -o /tmp/frontier-math.tar.gz && mkdir -p /tmp/frontier-math-db && tar -xzf /tmp/frontier-math.tar.gz -C /tmp/frontier-math-db && go run github.com/snissn/frontier-math/tools/treedb-index@main query --db /tmp/frontier-math-db --q "Prime Geodesic Theorem"`;
      try {
        await navigator.clipboard.writeText(snippet);
        dom.copyMcpBtn.textContent = "Copied CLI Snippet \u2713";
        setTimeout(() => { dom.copyMcpBtn.textContent = "Copy CLI / Pack Snippet"; }, 1800);
      } catch (_) {}
    });
  }

  const initialDecl = Number(initParams.get("decl") || 0);
  if (Number.isInteger(initialDecl) && initialDecl > 0) state.declId = initialDecl;
  const initialPaper = initParams.get("paper") || "";
  if (initialPaper) state.paperId = initialPaper;
  const initialRepo = initParams.get("repo") || "";
  const initialAuthor = initParams.get("author") || "";
  const initialCorrections = initParams.get("corrections") === "1";
  const initialSemantic = initParams.get("semantic") === "1";
  const initialTab = initParams.get("tab") || "";
  if (initialRepo) state.repo = initialRepo;
  if (initialAuthor) state.authorNorm = initialAuthor.toLowerCase().trim();
  if (initialCorrections) state.correctionsOnly = true;
  if (initialSemantic) state.semantic = true;
  if (initialArea) {
    state.area = initialArea;
    state.subarea = initialSubarea;
  }
  if (isAtlasLandingMode() && (initialTab === "repos" || initialTab === "authors")) {
    state.dirTab = initialTab;
  }

  // Proactively check for a newer deployed manifest when a long-lived tab returns to foreground.
  let lastHiddenAt = 0;
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "hidden") {
      lastHiddenAt = Date.now();
      return;
    }
    if (!lastHiddenAt || Date.now() - lastHiddenAt < 180000) return;
    lastHiddenAt = 0;
    checkAppVersion();
    if (!state.ready || state.hydrating) return;
    hydrateAndBoot({ background: true });
  });

  // Release OPFS Web Lock & sync handles immediately when navigating or refreshing.
  window.addEventListener("pagehide", () => {
    if (worker) {
      try { worker.terminate(); } catch (_) {}
      worker = null;
    }
  });

  async function startApp() {
    if (dom.resyncBtn) dom.resyncBtn.disabled = true;
    const cfg = await loadSearchConfig();
    applySearchConfig(cfg);
    searchConfigReady = true;
    await hydrateAndBoot({ force: false });
  }

  syncWorkspaceNavActive();
  captureAppVersion();
  startApp();
})();
