// Zero-dependency interactive Blueprint-style Proof Dependency DAG visualizer
// Inspired by Lean 4 Blueprint (Terry Tao's PFR) & Navier-Stokes Lean proof graphs.
(function (global) {
  "use strict";

  const SVG_NS = "http://www.w3.org/2000/svg";
  const IDENT_RE = /[A-Za-z_][A-Za-z0-9_']*/g;
  let svgInstanceCounter = 0;

  function shortLabel(decl) {
    const raw = String(decl?.short || decl?.name || "");
    const dot = raw.lastIndexOf(".");
    return dot >= 0 ? raw.slice(dot + 1) : raw;
  }

  function stripLeanComments(src) {
    if (!src) return "";
    return src.replace(/\/-[\s\S]*?-\//g, " ").replace(/--[^\n]*/g, " ");
  }

  function tokenizeIdents(text) {
    const set = new Set();
    if (!text) return set;
    const matches = text.match(IDENT_RE);
    if (!matches) return set;
    for (let i = 0; i < matches.length; i++) {
      const tok = matches[i];
      if (tok.length >= 3) set.add(tok);
    }
    return set;
  }

  function declKey(d) {
    return d && d.id ? String(d.id) : `${d?.name || d?.short || ""}:${d?.line || 0}`;
  }

  function kindCategory(kind) {
    const k = String(kind || "").toLowerCase();
    if (k === "megatheorem" || k === "theorem") return "theorem";
    if (k === "lemma") return "lemma";
    return "def";
  }

  // Split a long symbol name into clean 1-3 wrapped lines on `_`, `.`, or camelCase
  // boundaries. NEVER truncates with "..." so every identifier remains 100% readable.
  function wrapSymbolLabel(raw) {
    const str = String(raw || "");
    if (str.length <= 24) return [str];

    function splitOnce(s) {
      const len = s.length;
      const mid = len / 2;
      const minIdx = Math.max(4, Math.floor(len * 0.25));
      const maxIdx = Math.min(len - 4, Math.ceil(len * 0.75));
      let best = -1;
      let bestDist = Infinity;

      for (let i = minIdx; i <= maxIdx; i++) {
        const prev = s[i - 1];
        const curr = s[i];
        const isDelim = prev === "_" || prev === ".";
        const isCamel = /[a-z0-9]/.test(prev) && /[A-Z]/.test(curr);
        if (isDelim || isCamel) {
          const dist = Math.abs(i - mid);
          if (dist < bestDist) {
            bestDist = dist;
            best = i;
          }
        }
      }
      if (best < 0) best = Math.ceil(mid);
      return [s.slice(0, best), s.slice(best)];
    }

    const firstPass = splitOnce(str);
    const out = [];
    for (const part of firstPass) {
      if (part.length > 30) {
        const sub = splitOnce(part);
        out.push(sub[0], sub[1]);
      } else {
        out.push(part);
      }
    }
    return out;
  }

  // Infer culminating Main Theorem node(s) when viewing older packs without explicit `mainIds`.
  // Prefers sink theorems / megatheorems / Main.lean declarations with the deepest upstream cone.
  function inferMainIds(nodes, edges) {
    if (!Array.isArray(nodes) || nodes.length === 0 || !Array.isArray(edges) || edges.length === 0) {
      return [];
    }
    const inAdj = new Map();
    const outAdj = new Map();
    for (const n of nodes) {
      inAdj.set(n.key, []);
      outAdj.set(n.key, []);
    }
    for (const e of edges) {
      if (!inAdj.has(e.from) || !inAdj.has(e.to) || e.from === e.to) continue;
      outAdj.get(e.from).push(e.to);
      inAdj.get(e.to).push(e.from);
    }

    const upstreamCount = (startKey) => {
      const seen = new Set();
      const stack = [startKey];
      while (stack.length > 0) {
        const cur = stack.pop();
        for (const p of (inAdj.get(cur) || [])) {
          if (!seen.has(p)) {
            seen.add(p);
            stack.push(p);
          }
        }
      }
      return seen.size;
    };

    const memoDepth = new Map();
    const upstreamDepth = (k, visiting = new Set()) => {
      if (memoDepth.has(k)) return memoDepth.get(k);
      if (visiting.has(k)) return 0;
      visiting.add(k);
      let best = 0;
      for (const p of (inAdj.get(k) || [])) {
        best = Math.max(best, 1 + upstreamDepth(p, visiting));
      }
      visiting.delete(k);
      memoDepth.set(k, best);
      return best;
    };

    const scored = nodes.map(n => {
      const d = n.decl || {};
      const k = String(d.kind || "").toLowerCase();
      const isMega = Boolean(d.mega) || k === "megatheorem";
      const isThm = k === "theorem";
      const isLemma = k === "lemma";
      const isSink = (outAdj.get(n.key) || []).length === 0;
      const pathStr = String(d.file || d.module || "");
      const isMainFile = /(^|[./\\])Main(\.lean)?$/i.test(pathStr);
      const lbl = shortLabel(d);
      const isMainName = /main_?theorem|mainresult|main_result/i.test(lbl);
      const reach = upstreamCount(n.key);
      const depth = upstreamDepth(n.key);

      let score = reach * 18 + depth * 28;
      if (isMega) score += 500;
      else if (isThm) score += 220;
      else if (isLemma) score += 70;
      if (isMainFile) score += 160;
      if (isMainName) score += 60;
      if (isSink) score += 140;

      return { key: n.key, score, isMega, isSink, isThm, reach };
    });

    const sinks = scored.filter(s => s.isSink);
    const pool = sinks.length > 0 ? sinks : scored;
    pool.sort((a, b) => b.score - a.score || b.reach - a.reach);
    if (pool.length === 0) return [];

    const top = pool[0];
    const picked = [top.key];
    for (let i = 1; i < pool.length && picked.length < 3; i++) {
      const c = pool[i];
      if ((c.isMega && c.isSink) || (c.isSink && c.isThm && c.score >= top.score * 0.92 && c.reach > 0)) {
        picked.push(c.key);
      }
    }
    return picked;
  }

  // Normalize a build-time PaperProofGraph ({ nodes, edges, mainIds, totalDecls }) from TreeDB.
  // Returns null if there are zero valid edges.
  function fromPrecomputedPaperGraph(paperGraph, paperDecls) {
    if (!paperGraph || !Array.isArray(paperGraph.nodes) || !Array.isArray(paperGraph.edges)) {
      return null;
    }
    if (paperGraph.edges.length === 0) return null;

    const declById = new Map();
    if (Array.isArray(paperDecls)) {
      for (const d of paperDecls) {
        if (d && d.id != null) declById.set(String(d.id), d);
      }
    }

    const nodesByKey = new Map();
    for (const n of paperGraph.nodes) {
      if (!n || n.id == null) continue;
      const k = String(n.id);
      const full = declById.get(k);
      const merged = full ? Object.assign({}, n, full) : n;
      nodesByKey.set(k, { key: k, decl: merged });
    }

    const edges = [];
    const edgeSet = new Set();
    const connected = new Set();
    for (const e of paperGraph.edges) {
      if (!e || e.from == null || e.to == null) continue;
      const from = String(e.from);
      const to = String(e.to);
      if (from === to || !nodesByKey.has(from) || !nodesByKey.has(to)) continue;
      const ek = `${from}->${to}`;
      if (edgeSet.has(ek)) continue;
      edgeSet.add(ek);
      edges.push({ from, to });
      connected.add(from);
      connected.add(to);
    }

    if (edges.length === 0) return null;

    const nodes = [];
    for (const k of connected) {
      nodes.push(nodesByKey.get(k));
    }

    const rawMainIds = Array.isArray(paperGraph.mainIds)
      ? paperGraph.mainIds
      : (Array.isArray(paperGraph.main_ids) ? paperGraph.main_ids : []);
    const explicitMainIds = rawMainIds.map(id => String(id)).filter(k => connected.has(k));
    const mainIds = explicitMainIds.length > 0 ? explicitMainIds : inferMainIds(nodes, edges);

    return {
      nodes,
      edges,
      mainIds,
      focusKey: null,
      totalInFile: paperGraph.totalDecls || nodes.length,
      directDeps: 0,
      directUsers: 0
    };
  }

  // Extract a focused local dependency DAG around `focusDecl` from a Lean 4 source file
  // and its module declarations. Returns null if zero edges exist.
  function extractModuleProofGraph(sourceText, moduleDecls, focusDecl) {
    if (!Array.isArray(moduleDecls) || moduleDecls.length < 2 || !focusDecl) {
      return null;
    }
    const sorted = moduleDecls
      .filter(d => d && (d.name || d.short))
      .slice()
      .sort((a, b) => (Number(a.line) || 0) - (Number(b.line) || 0));

    const lines = typeof sourceText === "string" && sourceText.length > 0
      ? sourceText.split(/\r?\n/)
      : null;

    const nodesByKey = new Map();
    const shortToKeys = new Map();
    const bodyTokens = new Map();

    for (let i = 0; i < sorted.length; i++) {
      const d = sorted[i];
      const k = declKey(d);
      nodesByKey.set(k, d);
      const s = shortLabel(d);
      if (s.length >= 3) {
        if (!shortToKeys.has(s)) shortToKeys.set(s, []);
        shortToKeys.get(s).push(k);
      }

      let body = `${d.sig || ""} ${d.doc || ""}`;
      if (lines) {
        const startLine = Math.max(0, (Number(d.line) || 1) - 1);
        const nextLine = i + 1 < sorted.length
          ? Math.max(startLine + 1, (Number(sorted[i + 1].line) || lines.length) - 1)
          : Math.min(lines.length, startLine + 140);
        body = stripLeanComments(lines.slice(startLine, Math.min(lines.length, nextLine)).join("\n"));
      }
      bodyTokens.set(k, tokenizeIdents(body));
    }

    // Directed edges: depKey -> userKey (depKey is used in userKey's statement/proof)
    const parents = new Map();
    const children = new Map();
    for (const k of nodesByKey.keys()) {
      parents.set(k, new Set());
      children.set(k, new Set());
    }

    for (let i = 0; i < sorted.length; i++) {
      const user = sorted[i];
      const uk = declKey(user);
      const uLine = Number(user.line) || 0;
      const toks = bodyTokens.get(uk);
      if (!toks || toks.size === 0) continue;

      for (const tok of toks) {
        const cands = shortToKeys.get(tok);
        if (!cands) continue;
        for (const ck of cands) {
          if (ck === uk) continue;
          const cand = nodesByKey.get(ck);
          const cLine = Number(cand?.line) || 0;
          if (uLine > 0 && cLine > 0 && cLine > uLine) continue;
          parents.get(uk).add(ck);
          children.get(ck).add(uk);
        }
      }
    }

    let focusKey = declKey(focusDecl);
    if (!nodesByKey.has(focusKey)) {
      const match = sorted.find(d => d.name === focusDecl.name || (d.line && d.line === focusDecl.line));
      if (!match) return null;
      focusKey = declKey(match);
    }

    // BFS up to 3 hops upstream (prerequisites) and 2 hops downstream (dependents)
    const keep = new Set([focusKey]);
    const MAX_NODES = 24;

    let frontier = [focusKey];
    for (let depth = 0; depth < 3 && keep.size < MAX_NODES - 6 && frontier.length > 0; depth++) {
      const next = [];
      for (const k of frontier) {
        for (const p of (parents.get(k) || [])) {
          if (!keep.has(p) && keep.size < MAX_NODES - 6) {
            keep.add(p);
            next.push(p);
          }
        }
      }
      frontier = next;
    }

    frontier = [focusKey];
    for (let depth = 0; depth < 2 && keep.size < MAX_NODES && frontier.length > 0; depth++) {
      const next = [];
      for (const k of frontier) {
        for (const c of (children.get(k) || [])) {
          if (!keep.has(c) && keep.size < MAX_NODES) {
            keep.add(c);
            next.push(c);
          }
        }
      }
      frontier = next;
    }

    const nodes = [];
    const edges = [];
    for (const k of keep) {
      nodes.push({ key: k, decl: nodesByKey.get(k) });
      for (const c of (children.get(k) || [])) {
        if (keep.has(c)) edges.push({ from: k, to: c });
      }
    }

    // HARD RULE: Never return an edgeless graph.
    if (edges.length === 0) return null;

    return {
      nodes,
      edges,
      focusKey,
      totalInFile: sorted.length,
      directDeps: (parents.get(focusKey) || new Set()).size,
      directUsers: (children.get(focusKey) || new Set()).size
    };
  }

  // Fallback paper-level Blueprint Dependency DAG from signatures/docstrings
  // when older packs lack build-time `paper_graph:<id>`. Returns null if zero edges exist.
  function extractPaperBlueprintGraph(decls) {
    if (!Array.isArray(decls) || decls.length < 2) return null;
    const cap = decls.slice(0, 48);
    const nodesByKey = new Map();
    const shortToKey = new Map();
    for (const d of cap) {
      const k = declKey(d);
      nodesByKey.set(k, d);
      const s = shortLabel(d);
      if (s.length >= 3 && !shortToKey.has(s)) shortToKey.set(s, k);
    }

    const edges = [];
    const edgeSet = new Set();
    const connected = new Set();
    for (const user of cap) {
      const uk = declKey(user);
      const toks = tokenizeIdents(`${user.sig || ""} ${user.doc || ""}`);
      for (const tok of toks) {
        const ck = shortToKey.get(tok);
        if (!ck || ck === uk) continue;
        const ek = `${ck}->${uk}`;
        if (!edgeSet.has(ek)) {
          edgeSet.add(ek);
          edges.push({ from: ck, to: uk });
          connected.add(ck);
          connected.add(uk);
        }
      }
    }

    // HARD RULE: Never return an edgeless disconnected pill grid.
    if (edges.length === 0) return null;

    const nodes = [];
    for (const k of connected) {
      nodes.push({ key: k, decl: nodesByKey.get(k) });
    }
    return {
      nodes,
      edges,
      mainIds: inferMainIds(nodes, edges),
      focusKey: null,
      totalInFile: decls.length,
      directDeps: 0,
      directUsers: 0
    };
  }

  // Hierarchical Sugiyama layered DAG + crisp tactile SVG renderer.
  // Returns true if rendered, false if skipped (e.g. 0 edges).
  function renderBlueprintDAG(containerEl, graph, opts = {}) {
    if (!containerEl || !graph || !Array.isArray(graph.nodes) || graph.nodes.length === 0) return false;
    if (!Array.isArray(graph.edges) || graph.edges.length === 0) return false;
    const { onSelectNode } = opts;

    const nodes = graph.nodes;
    const edges = graph.edges;
    const focusKey = graph.focusKey || null;

    const inDeg = new Map();
    const outAdj = new Map();
    const inAdj = new Map();
    for (const n of nodes) {
      inDeg.set(n.key, 0);
      outAdj.set(n.key, []);
      inAdj.set(n.key, []);
    }
    const validEdges = [];
    for (const e of edges) {
      if (!inDeg.has(e.from) || !inDeg.has(e.to) || e.from === e.to) continue;
      validEdges.push(e);
      outAdj.get(e.from).push(e.to);
      inAdj.get(e.to).push(e.from);
      inDeg.set(e.to, inDeg.get(e.to) + 1);
    }
    if (validEdges.length === 0) return false;

    const rawMainIds = Array.isArray(graph.mainIds)
      ? graph.mainIds
      : (Array.isArray(graph.main_ids) ? graph.main_ids : []);
    let mainIds = rawMainIds.map(id => String(id)).filter(k => inDeg.has(k));
    if (mainIds.length === 0 && !focusKey) {
      mainIds = inferMainIds(nodes, validEdges);
    }
    const mainIdSet = new Set(mainIds);

    // 1. Kahn's topological layering (longest path from roots)
    const layerOf = new Map();
    const degWork = new Map(inDeg);
    const q = [];
    for (const n of nodes) {
      if (degWork.get(n.key) === 0) {
        q.push(n.key);
        layerOf.set(n.key, 0);
      }
    }
    let head = 0;
    while (head < q.length) {
      const u = q[head++];
      const lu = layerOf.get(u) || 0;
      for (const v of outAdj.get(u)) {
        const nextL = Math.max(layerOf.get(v) || 0, lu + 1);
        layerOf.set(v, nextL);
        degWork.set(v, degWork.get(v) - 1);
        if (degWork.get(v) === 0) q.push(v);
      }
    }
    for (const n of nodes) {
      if (!layerOf.has(n.key)) layerOf.set(n.key, 1);
    }

    // Place culminating sink Main Theorem(s) on the bottom target layer
    if (mainIdSet.size > 0) {
      let maxL = 0;
      for (const l of layerOf.values()) {
        if (l > maxL) maxL = l;
      }
      const sinkMainKeys = Array.from(mainIdSet).filter(k => (outAdj.get(k) || []).length === 0);
      if (sinkMainKeys.length > 0) {
        const nonMainAtMax = nodes.some(n => !mainIdSet.has(n.key) && layerOf.get(n.key) === maxL);
        const targetLayer = nonMainAtMax ? maxL + 1 : maxL;
        for (const k of sinkMainKeys) {
          layerOf.set(k, targetLayer);
        }
      }
    }

    // Pull intermediate nodes closer to their immediate dependents to eliminate long-span edge crossings
    const revTopo = q.slice().reverse();
    for (const u of revTopo) {
      if (mainIdSet.has(u)) continue;
      const children = outAdj.get(u) || [];
      if (children.length === 0) continue;
      let minChildLayer = Infinity;
      for (const v of children) {
        const lv = layerOf.get(v);
        if (lv != null && lv < minChildLayer) minChildLayer = lv;
      }
      const curL = layerOf.get(u) || 0;
      if (Number.isFinite(minChildLayer) && minChildLayer - 1 > curL) {
        layerOf.set(u, minChildLayer - 1);
      }
    }

    // Group into layers
    const layersMap = new Map();
    for (const n of nodes) {
      const l = layerOf.get(n.key) || 0;
      if (!layersMap.has(l)) layersMap.set(l, []);
      layersMap.get(l).push(n);
    }
    const layerKeys = Array.from(layersMap.keys()).sort((a, b) => a - b);

    // 2. Barycenter crossing minimization (2 top-down + bottom-up sweeps)
    const orderIdx = new Map();
    const refreshOrder = () => {
      for (const lk of layerKeys) {
        const arr = layersMap.get(lk);
        arr.forEach((n, idx) => orderIdx.set(n.key, idx));
      }
    };
    refreshOrder();
    for (let sweep = 0; sweep < 2; sweep++) {
      for (let li = 1; li < layerKeys.length; li++) {
        const arr = layersMap.get(layerKeys[li]);
        arr.sort((a, b) => {
          const avg = k => {
            const ps = inAdj.get(k) || [];
            if (ps.length === 0) return orderIdx.get(k) ?? 0;
            let sum = 0;
            for (const p of ps) sum += (orderIdx.get(p) ?? 0);
            return sum / ps.length;
          };
          return avg(a.key) - avg(b.key);
        });
        refreshOrder();
      }
      for (let li = layerKeys.length - 2; li >= 0; li--) {
        const arr = layersMap.get(layerKeys[li]);
        arr.sort((a, b) => {
          const avg = k => {
            const cs = outAdj.get(k) || [];
            if (cs.length === 0) return orderIdx.get(k) ?? 0;
            let sum = 0;
            for (const c of cs) sum += (orderIdx.get(c) ?? 0);
            return sum / cs.length;
          };
          return avg(a.key) - avg(b.key);
        });
        refreshOrder();
      }
    }

    // 3. Dynamic node sizing (12.5px mono, zero truncation!)
    const CHAR_W = 7.7;
    const LINE_H = 16;
    const PAD_X = 18;
    const PAD_Y = 10;
    const GAP_X = 28;
    const GAP_Y = 64;
    const CANVAS_PAD = 32;
    const MAX_ROW_W = 1080;

    const metrics = new Map();
    for (const n of nodes) {
      const rawLbl = shortLabel(n.decl);
      const lines = wrapSymbolLabel(rawLbl);
      const maxLen = Math.max(...lines.map(l => l.length));
      const isMain = mainIdSet.has(n.key);
      const minW = isMain ? 168 : 124;
      const w = Math.max(minW, Math.ceil(maxLen * CHAR_W) + PAD_X * 2);
      const h = isMain
        ? Math.max(58, 28 + lines.length * LINE_H + 12)
        : (lines.length === 1 ? 38 : (PAD_Y * 2 + lines.length * LINE_H));
      metrics.set(n.key, { w, h, lines, rawLbl, isMain });
    }

    // Wrap ultra-wide layers into balanced sub-rows
    const flatRows = [];
    for (const lk of layerKeys) {
      const layerNodes = layersMap.get(lk);
      let curRow = [];
      let curW = 0;
      for (const n of layerNodes) {
        const m = metrics.get(n.key);
        const nextW = curRow.length === 0 ? m.w : curW + GAP_X + m.w;
        if (curRow.length > 0 && nextW > MAX_ROW_W) {
          flatRows.push(curRow);
          curRow = [n];
          curW = m.w;
        } else {
          curRow.push(n);
          curW = nextW;
        }
      }
      if (curRow.length > 0) flatRows.push(curRow);
    }

    const rowWidths = flatRows.map(row =>
      row.reduce((acc, n, i) => acc + metrics.get(n.key).w + (i > 0 ? GAP_X : 0), 0)
    );
    const rowHeights = flatRows.map(row =>
      Math.max(...row.map(n => metrics.get(n.key).h))
    );

    const W = Math.max(480, Math.ceil(Math.max(...rowWidths) + CANVAS_PAD * 2));
    const totalRowsH = rowHeights.reduce((a, b) => a + b, 0) + Math.max(0, flatRows.length - 1) * GAP_Y;
    const H = Math.max(180, Math.ceil(totalRowsH + CANVAS_PAD * 2));

    const pos = new Map();
    let curY = CANVAS_PAD;
    flatRows.forEach((row, rIdx) => {
      const rw = rowWidths[rIdx];
      const rh = rowHeights[rIdx];
      let x = (W - rw) / 2;
      for (const n of row) {
        const m = metrics.get(n.key);
        const y = curY + (rh - m.h) / 2;
        pos.set(n.key, { x, y, w: m.w, h: m.h, cx: x + m.w / 2, cy: y + m.h / 2 });
        x += m.w + GAP_X;
      }
      curY += rh + GAP_Y;
    });

    if (typeof containerEl._bpCloseFullscreen === "function") {
      containerEl._bpCloseFullscreen();
    }
    containerEl.textContent = "";
    containerEl.classList.remove("bp-container--fullscreen");

    // Toolbar with Main Theorem callout + controls
    const bar = document.createElement("div");
    bar.className = "bp-toolbar";

    const barLeft = document.createElement("div");
    barLeft.className = "bp-toolbar-left";

    const mainNodes = nodes.filter(n => mainIdSet.has(n.key));
    if (mainNodes.length > 0) {
      const callout = document.createElement("div");
      callout.className = "bp-main-callout";

      const badge = document.createElement("span");
      badge.className = "bp-main-callout-badge";
      badge.textContent = "MAIN THEOREM";

      const primaryName = shortLabel(mainNodes[0].decl);
      const extraSuffix = mainNodes.length > 1 ? ` (+${mainNodes.length - 1} more)` : "";

      const prereqSet = new Set();
      for (const mn of mainNodes) {
        const stack = [mn.key];
        while (stack.length > 0) {
          const cur = stack.pop();
          for (const p of (inAdj.get(cur) || [])) {
            if (!prereqSet.has(p) && !mainIdSet.has(p)) {
              prereqSet.add(p);
              stack.push(p);
            }
          }
        }
      }
      const prereqCount = prereqSet.size > 0 ? prereqSet.size : Math.max(0, nodes.length - mainNodes.length);
      const layerCount = layerKeys.length;

      const textWrap = document.createElement("span");
      textWrap.className = "bp-main-callout-text tabular";
      const provingLabel = document.createElement("span");
      provingLabel.textContent = "Proving: ";
      const codeName = document.createElement("code");
      codeName.className = "bp-main-callout-name";
      codeName.textContent = primaryName + extraSuffix;
      const metaSpan = document.createElement("span");
      metaSpan.className = "bp-main-callout-meta";
      metaSpan.textContent = ` \u00b7 ${prereqCount} prerequisite${prereqCount === 1 ? "" : "s"} \u2192 ${layerCount} layer${layerCount === 1 ? "" : "s"}`;

      textWrap.append(provingLabel, codeName, metaSpan);
      callout.append(badge, textWrap);
      barLeft.appendChild(callout);
    } else {
      const summary = document.createElement("span");
      summary.className = "bp-summary tabular";
      const edgeWord = validEdges.length === 1 ? "dependency" : "dependencies";
      summary.textContent = focusKey
        ? `${nodes.length} nodes \u00b7 ${validEdges.length} ${edgeWord} (${graph.directDeps} prereqs \u00b7 ${graph.directUsers} dependents)`
        : `${nodes.length} declarations \u00b7 ${validEdges.length} ${edgeWord}`;
      barLeft.appendChild(summary);
    }

    const controls = document.createElement("div");
    controls.className = "bp-controls";
    let zoom = 1;
    let isFullscreen = false;

    const zoomOutBtn = document.createElement("button");
    zoomOutBtn.type = "button";
    zoomOutBtn.className = "tactile-btn tactile-btn--secondary tactile-btn--xs";
    zoomOutBtn.textContent = "\u2212";
    zoomOutBtn.title = "Zoom out";

    const zoomResetBtn = document.createElement("button");
    zoomResetBtn.type = "button";
    zoomResetBtn.className = "tactile-btn tactile-btn--secondary tactile-btn--xs";
    zoomResetBtn.textContent = "Fit";
    zoomResetBtn.title = "Fit graph to viewport";

    const zoomInBtn = document.createElement("button");
    zoomInBtn.type = "button";
    zoomInBtn.className = "tactile-btn tactile-btn--secondary tactile-btn--xs";
    zoomInBtn.textContent = "+";
    zoomInBtn.title = "Zoom in";

    const expandBtn = document.createElement("button");
    expandBtn.type = "button";
    expandBtn.className = "tactile-btn tactile-btn--secondary tactile-btn--xs";
    expandBtn.textContent = "Expand";
    expandBtn.title = "Toggle fullscreen graph view";

    controls.append(zoomOutBtn, zoomResetBtn, zoomInBtn, expandBtn);
    bar.append(barLeft, controls);

    const hoverBox = document.createElement("div");
    hoverBox.className = "bp-hover-readout";
    hoverBox.textContent = "Hover any node to trace prerequisites & dependents \u00b7 Drag to pan \u00b7 Click any node to open proof";

    const viewport = document.createElement("div");
    viewport.className = "bp-viewport";

    const svg = document.createElementNS(SVG_NS, "svg");
    svg.setAttribute("viewBox", `0 0 ${W} ${H}`);
    svg.setAttribute("width", String(W));
    svg.setAttribute("height", String(H));
    svg.classList.add("bp-svg");

    const markerId = `bp-arrow-${++svgInstanceCounter}`;
    const markerActiveId = `bp-arrow-active-${svgInstanceCounter}`;

    const makeArrowMarker = (id, fillClass) => {
      const m = document.createElementNS(SVG_NS, "marker");
      m.setAttribute("id", id);
      m.setAttribute("viewBox", "0 0 10 10");
      m.setAttribute("refX", "9");
      m.setAttribute("refY", "5");
      m.setAttribute("markerWidth", "7");
      m.setAttribute("markerHeight", "7");
      m.setAttribute("orient", "auto-start-reverse");
      const ap = document.createElementNS(SVG_NS, "path");
      ap.setAttribute("d", "M 0 1.2 L 9.5 5 L 0 8.8 z");
      ap.setAttribute("fill", "currentColor");
      if (fillClass) ap.classList.add(fillClass);
      m.appendChild(ap);
      return m;
    };

    const defs = document.createElementNS(SVG_NS, "defs");
    defs.appendChild(makeArrowMarker(markerId, "bp-arrow-head"));
    defs.appendChild(makeArrowMarker(markerActiveId, "bp-arrow-head--active"));
    svg.appendChild(defs);

    const edgesLayer = document.createElementNS(SVG_NS, "g");
    const nodesLayer = document.createElementNS(SVG_NS, "g");
    svg.append(edgesLayer, nodesLayer);

    // Draw directed edges
    const edgeEls = [];
    for (const e of validEdges) {
      const p1 = pos.get(e.from);
      const p2 = pos.get(e.to);
      if (!p1 || !p2) continue;
      let dAttr;
      if (p2.y >= p1.y + p1.h - 4) {
        // Normal top-to-bottom edge
        const x1 = p1.cx;
        const y1 = p1.y + p1.h;
        const x2 = p2.cx;
        const y2 = p2.y - 2;
        const dy = Math.max(24, (y2 - y1) * 0.5);
        dAttr = `M ${x1} ${y1} C ${x1} ${y1 + dy}, ${x2} ${y2 - dy}, ${x2} ${y2}`;
      } else {
        // Same-row or back edge: arc smoothly underneath/side to avoid crossing text
        const x1 = p1.cx;
        const y1 = p1.y + p1.h;
        const x2 = p2.cx;
        const y2 = p2.y + p2.h;
        const dropY = Math.max(y1, y2) + 28;
        dAttr = `M ${x1} ${y1} C ${x1} ${dropY}, ${x2} ${dropY}, ${x2} ${y2 + 2}`;
      }
      const path = document.createElementNS(SVG_NS, "path");
      path.setAttribute("d", dAttr);
      path.setAttribute("fill", "none");
      path.setAttribute("stroke", "currentColor");
      path.setAttribute("stroke-width", "1.75");
      path.setAttribute("marker-end", `url(#${markerId})`);
      path.classList.add("bp-edge");
      path.dataset.from = e.from;
      path.dataset.to = e.to;
      edgesLayer.appendChild(path);
      edgeEls.push(path);
    }

    // Helper: collect all upstream ancestors or downstream descendants for hover highlighting
    const collectReach = (startKey, adjMap) => {
      const seen = new Set();
      const stack = [startKey];
      while (stack.length > 0) {
        const cur = stack.pop();
        for (const nxt of (adjMap.get(cur) || [])) {
          if (!seen.has(nxt)) {
            seen.add(nxt);
            stack.push(nxt);
          }
        }
      }
      return seen;
    };

    const nodeEls = new Map();
    for (const n of nodes) {
      const p = pos.get(n.key);
      const m = metrics.get(n.key);
      if (!p || !m) continue;
      const cat = kindCategory(n.decl.kind);
      const isFocus = n.key === focusKey;
      const isMain = mainIdSet.has(n.key);

      const g = document.createElementNS(SVG_NS, "g");
      g.classList.add("bp-node", `bp-node--${cat}`);
      if (isFocus) g.classList.add("bp-node--focus");
      if (isMain) g.classList.add("bp-node--main");
      g.style.cursor = "pointer";
      g.setAttribute("tabindex", "0");
      g.setAttribute("role", "button");
      g.setAttribute("aria-label", `${isMain ? "Main theorem " : ""}${n.decl.kind || "declaration"} ${n.decl.name || m.rawLbl}`);

      const titleEl = document.createElementNS(SVG_NS, "title");
      titleEl.textContent = `${isMain ? "MAIN THEOREM · " : ""}${String(n.decl.kind || "decl").toUpperCase()} ${n.decl.name || m.rawLbl}${n.decl.line ? ` (L${n.decl.line})` : ""}`;
      g.appendChild(titleEl);

      const rx = isMain ? 12 : (cat === "def" ? 6 : 12);

      if (isMain) {
        const halo = document.createElementNS(SVG_NS, "rect");
        halo.setAttribute("x", String(p.x - 4.5));
        halo.setAttribute("y", String(p.y - 4.5));
        halo.setAttribute("width", String(p.w + 9));
        halo.setAttribute("height", String(p.h + 9));
        halo.setAttribute("rx", String(rx + 3));
        halo.setAttribute("fill", "none");
        halo.classList.add("bp-node-halo");
        g.appendChild(halo);
      }

      const rect = document.createElementNS(SVG_NS, "rect");
      rect.setAttribute("x", String(p.x));
      rect.setAttribute("y", String(p.y));
      rect.setAttribute("width", String(p.w));
      rect.setAttribute("height", String(p.h));
      rect.setAttribute("rx", String(rx));
      rect.classList.add("bp-node-box");
      g.appendChild(rect);

      if (isMain) {
        const pillW = 98;
        const pillH = 16;
        const pillRect = document.createElementNS(SVG_NS, "rect");
        pillRect.setAttribute("x", String(p.cx - pillW / 2));
        pillRect.setAttribute("y", String(p.y + 7));
        pillRect.setAttribute("width", String(pillW));
        pillRect.setAttribute("height", String(pillH));
        pillRect.setAttribute("rx", "8");
        pillRect.classList.add("bp-main-pill-bg");
        g.appendChild(pillRect);

        const pillText = document.createElementNS(SVG_NS, "text");
        pillText.setAttribute("x", String(p.cx));
        pillText.setAttribute("y", String(p.y + 18));
        pillText.setAttribute("text-anchor", "middle");
        pillText.setAttribute("font-size", "9.2");
        pillText.classList.add("bp-main-pill-text");
        pillText.textContent = "MAIN THEOREM";
        g.appendChild(pillText);
      } else if (cat === "theorem" && !isFocus) {
        const inner = document.createElementNS(SVG_NS, "rect");
        inner.setAttribute("x", String(p.x + 3.5));
        inner.setAttribute("y", String(p.y + 3.5));
        inner.setAttribute("width", String(p.w - 7));
        inner.setAttribute("height", String(p.h - 7));
        inner.setAttribute("rx", String(Math.max(3, rx - 3)));
        inner.setAttribute("fill", "none");
        inner.classList.add("bp-node-inner");
        g.appendChild(inner);
      }

      const text = document.createElementNS(SVG_NS, "text");
      text.setAttribute("x", String(p.cx));
      text.setAttribute("text-anchor", "middle");
      text.setAttribute("font-size", "12.5");
      text.classList.add("bp-node-label");

      const labelCenterY = isMain ? (p.y + 26 + (p.h - 26) / 2) : p.cy;
      const firstBaseline = labelCenterY - ((m.lines.length - 1) * LINE_H) / 2 + 4.5;
      m.lines.forEach((lineText, idx) => {
        const tspan = document.createElementNS(SVG_NS, "tspan");
        tspan.setAttribute("x", String(p.cx));
        tspan.setAttribute("y", String(firstBaseline + idx * LINE_H));
        tspan.textContent = lineText;
        text.appendChild(tspan);
      });
      g.appendChild(text);

      const highlightNeighborhood = (active) => {
        if (!active) {
          for (const el of nodeEls.values()) el.classList.remove("is-dim", "is-related", "is-upstream", "is-downstream");
          for (const el of edgeEls) {
            el.classList.remove("is-dim", "is-active");
            el.setAttribute("marker-end", `url(#${markerId})`);
          }
          hoverBox.textContent = "Hover any node to trace prerequisites & dependents \u00b7 Drag to pan \u00b7 Click any node to open proof";
          return;
        }
        const upstream = collectReach(n.key, inAdj);
        const downstream = collectReach(n.key, outAdj);
        const related = new Set([n.key, ...upstream, ...downstream]);
        for (const [k, el] of nodeEls.entries()) {
          el.classList.toggle("is-dim", !related.has(k));
          el.classList.toggle("is-related", related.has(k) && k !== n.key);
          el.classList.toggle("is-upstream", upstream.has(k));
          el.classList.toggle("is-downstream", downstream.has(k));
        }
        for (const el of edgeEls) {
          const hit = (el.dataset.from === n.key || el.dataset.to === n.key) ||
            (related.has(el.dataset.from) && related.has(el.dataset.to) &&
             ((upstream.has(el.dataset.from) && (upstream.has(el.dataset.to) || el.dataset.to === n.key)) ||
              ((downstream.has(el.dataset.from) || el.dataset.from === n.key) && downstream.has(el.dataset.to))));
          el.classList.toggle("is-dim", !hit);
          el.classList.toggle("is-active", hit);
          el.setAttribute("marker-end", hit ? `url(#${markerActiveId})` : `url(#${markerId})`);
        }
        const directIn = (inAdj.get(n.key) || []).length;
        const directOut = (outAdj.get(n.key) || []).length;
        hoverBox.textContent = `${String(n.decl.kind || "decl").toUpperCase()} ${n.decl.name || m.rawLbl}${n.decl.line ? ` (L${n.decl.line})` : ""} \u00b7 ${directIn} prereq${directIn === 1 ? "" : "s"} \u00b7 ${directOut} dependent${directOut === 1 ? "" : "s"}`;
      };

      g.addEventListener("mouseenter", () => highlightNeighborhood(true));
      g.addEventListener("mouseleave", () => highlightNeighborhood(false));
      g.addEventListener("focus", () => highlightNeighborhood(true));
      g.addEventListener("blur", () => highlightNeighborhood(false));

      const select = () => {
        if (isFullscreen) toggleFullscreen(false);
        if (typeof onSelectNode === "function") onSelectNode(n.decl);
      };
      g.addEventListener("click", e => {
        if (viewport.dataset.dragMoved === "1") return;
        e.stopPropagation();
        select();
      });
      g.addEventListener("keydown", e => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          select();
        }
      });

      nodesLayer.appendChild(g);
      nodeEls.set(n.key, g);
    }

    // Zoom & Fit controls
    const applyZoom = () => {
      svg.style.width = `${Math.round(W * zoom)}px`;
      svg.style.height = `${Math.round(H * zoom)}px`;
    };
    const fitToViewport = () => {
      zoom = 1;
      svg.style.width = `${W}px`;
      svg.style.height = "auto";
      svg.style.maxWidth = W > 880 ? "none" : "100%";
      if (viewport.clientWidth > 0 && W <= viewport.clientWidth - 16) {
        svg.style.width = `${W}px`;
        svg.style.maxWidth = "100%";
      }
    };
    const toggleFullscreen = (nextState) => {
      isFullscreen = typeof nextState === "boolean" ? nextState : !isFullscreen;
      containerEl.classList.toggle("bp-container--fullscreen", isFullscreen);
      expandBtn.textContent = isFullscreen ? "Close Fullscreen" : "Expand";
      const opfsModal = document.getElementById("opfs-modal");
      const opfsOpen = Boolean(opfsModal && !opfsModal.hidden);
      document.body.style.overflow = (isFullscreen || opfsOpen) ? "hidden" : "";
    };
    containerEl._bpCloseFullscreen = () => {
      if (isFullscreen) toggleFullscreen(false);
    };

    zoomInBtn.addEventListener("click", () => {
      zoom = Math.min(2.25, zoom + 0.25);
      svg.style.maxWidth = "none";
      applyZoom();
    });
    zoomOutBtn.addEventListener("click", () => {
      zoom = Math.max(0.5, zoom - 0.25);
      svg.style.maxWidth = "none";
      applyZoom();
    });
    zoomResetBtn.addEventListener("click", fitToViewport);
    expandBtn.addEventListener("click", () => toggleFullscreen());

    // Drag-to-pan on viewport (bind window listeners only while dragging to avoid leaks)
    let startX = 0;
    let startY = 0;
    let startScrollLeft = 0;
    let startScrollTop = 0;
    const onMouseMove = e => {
      const dx = e.clientX - startX;
      const dy = e.clientY - startY;
      if (Math.abs(dx) > 4 || Math.abs(dy) > 4) {
        viewport.dataset.dragMoved = "1";
      }
      viewport.scrollLeft = startScrollLeft - dx;
      viewport.scrollTop = startScrollTop - dy;
    };
    const onMouseUp = () => {
      viewport.classList.remove("is-dragging");
      window.removeEventListener("mousemove", onMouseMove);
      window.removeEventListener("mouseup", onMouseUp);
      setTimeout(() => { viewport.dataset.dragMoved = "0"; }, 0);
    };
    viewport.addEventListener("mousedown", e => {
      if (e.button !== 0) return;
      viewport.dataset.dragMoved = "0";
      viewport.classList.add("is-dragging");
      startX = e.clientX;
      startY = e.clientY;
      startScrollLeft = viewport.scrollLeft;
      startScrollTop = viewport.scrollTop;
      window.addEventListener("mousemove", onMouseMove);
      window.addEventListener("mouseup", onMouseUp);
    });

    viewport.appendChild(svg);
    fitToViewport();

    const legend = document.createElement("div");
    legend.className = "bp-legend";
    const items = [
      ["bp-leg-swatch--main", "Main Theorem"],
      ["bp-leg-swatch--thm", "Theorem"],
      ["bp-leg-swatch--lemma", "Lemma"],
      ["bp-leg-swatch--def", "Def / Struct"]
    ];
    if (focusKey) {
      items.push(["bp-leg-swatch--focus", "Active"]);
    }
    for (const [cls, textLabel] of items) {
      const item = document.createElement("span");
      item.className = "bp-leg-item";
      const sw = document.createElement("span");
      sw.className = `bp-leg-swatch ${cls}`;
      item.append(sw, document.createTextNode(textLabel));
      legend.appendChild(item);
    }

    containerEl.append(bar, hoverBox, viewport, legend);
    return true;
  }

  global.ProofBlueprintGraph = {
    fromPrecomputedPaperGraph,
    extractModuleProofGraph,
    extractPaperBlueprintGraph,
    renderBlueprintDAG
  };
})(window);
