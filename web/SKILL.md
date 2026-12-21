---
name: frontier-math-treedb
description: Search 3,564,572 indexed Lean 4 records (2,768,891 theorems, 223,338 lemmas, 546,347 defs/types, 25,807 manuscripts across 114 frontier math repositories) using the static TreeDB index at https://math.treedb.dev.
---

# Frontier Math TreeDB Index (`https://math.treedb.dev`)

This static TreeDB B+Tree + value-log index packages **parsed Lean 4 declarations**, **formalized paper manuscripts** (with `formalization.yaml` authors, arXiv/DOI links, and Lean correction/discrepancy notes), and a **first-class Author & Co-Author Collaboration Graph** across frontier AI lab formal-math repositories (Google DeepMind, OpenAI, Anthropic, Axiom, and Alpöge / Claude).

> **Indexed Records vs. Compiled Proofs:** Every count below measures **indexed records** extracted statically from upstream `.lean` source files, annotations, and `README.md`/`formalization.yaml` metadata (including theorems, lemmas, definitions, structures, and manuscript overview entries). The index does **not** run `lake build` or re-verify `sorry`/axiom freedom at query time—always inspect and type-check the upstream Lean source before treating a record as a freshly compiled proof.

## Live Corpus Snapshot

<!-- MANIFEST_STATS:START -->
| Metric | Count / Value |
| --- | --- |
| Total indexed records | **3,564,572** |
| Theorems (`kind=theorem`) | **2,768,891** |
| Lemmas (`kind=lemma`) | **223,338** |
| Defs & types (`def`, `abbrev`, `structure`, `inductive`, `class`) | **546,347** |
| Manuscripts (`kind=manuscript`) | **25,807** |
| Indexed repositories | **114** |
| Snapshot commit | `9db49283a52a` |
| Built at (UTC) | `2026-12-09T06:28:48Z` |
<!-- MANIFEST_STATS:END -->

### Selective Per-File Indexing & Coverage Caveat

- Production release packs are built with `--max-decls-per-file 7`: landmark megatheorems, carriers (`structure`/`class`/`inductive`), and top declarations per file are prioritized, while auxiliary lemmas in very large files may be omitted from the static index.
- **Zero search hits does NOT prove a theorem or definition is absent upstream.** Treat `math.treedb.dev` as a fast discovery, triage, and citation-navigation index, then confirm absence or exact proof details directly in the upstream GitHub repository.

## 1. Deep-Link & Explore in Browser

- Search anything (lexical + Potion-8M hybrid fallback): `https://math.treedb.dev/?q=<query>`
- Filter by source lab: `https://math.treedb.dev/?lab=Anthropic&q=GRH`
- Filter by specific repository: `https://math.treedb.dev/?repo=google-deepmind/formal-papers-2023`
- Browse papers with Lean-caught corrections/discrepancies: `https://math.treedb.dev/?corrections=1`
- Explore an author's papers & co-author graph: `https://math.treedb.dev/?author=ikuya+kaneko`

## 2. Run Locally with the `treedb-index` CLI (Zero Server Required)

Install or run directly from `@main` (prefer unpacking the release archive once and passing `--db` for millisecond queries; use `--pack` for one-off queries directly against the `.tar.gz` archive). `--db` and `--pack` are mutually exclusive; every read subcommand prints indented JSON to stdout.

```sh
# 1. Fetch and unpack the latest TreeDB release pack once (fast repeated queries via --db)
curl -fsSL https://github.com/tree-db/frontier-math/releases/download/treedb-index-latest/formal-papers-treedb.tar.gz \
  -o /tmp/formal-papers-treedb.tar.gz
mkdir -p /tmp/frontier-math-db
tar -xzf /tmp/formal-papers-treedb.tar.gz -C /tmp/frontier-math-db

# Optional: install the CLI binary once from @main
go install github.com/snissn/frontier-math/tools/treedb-index@main
```

### Search (`query`)

Supported filters: `--q`, `--lab`, `--repo`, `--area`, `--subarea` (requires `--area`), `--kind`, `--mega`, `--carriers`, `--corrections`, `--semantic`, `--sort relevance|name|area`, `--limit`, `--offset`.

```sh
# Query the unpacked directory (--db) with lexical + semantic ranking
go run github.com/snissn/frontier-math/tools/treedb-index@main query \
  --db /tmp/frontier-math-db \
  --q "Prime Geodesic Theorem" \
  --semantic \
  --limit 10

# Filter by lab, repository, area+subarea, kind, or Lean-caught corrections
treedb-index query --db /tmp/frontier-math-db --lab Anthropic --q GRH --limit 10
treedb-index query --db /tmp/frontier-math-db --repo google-deepmind/formal-papers-2023 --corrections --limit 20
treedb-index query --db /tmp/frontier-math-db --area Algebra --subarea Lie --kind theorem --sort name --limit 15

# One-off query directly against the tarball (--pack unpacks to a temporary directory and cleans up)
treedb-index query --pack /tmp/formal-papers-treedb.tar.gz --mega --limit 10
```

### Detail & Graph Subcommands (`decl`, `module`, `paper`, `authors`, `author`, `stats`)

```sh
# Inspect corpus manifest & top-level lab/area/kind counts
treedb-index stats --db /tmp/frontier-math-db

# Hydrate a single declaration by positive uint32 ID plus sibling declarations in its module
treedb-index decl --db /tmp/frontier-math-db --id 1

# Fetch all indexed declarations in a Lean module (exits non-zero if module is not found)
treedb-index module --db /tmp/frontier-math-db --name PaperLib.Algebra.Lie.Bialgebra

# Inspect a cited paper's metadata, prioritized declarations, and intra-paper proof dependency DAG
treedb-index paper --db /tmp/frontier-math-db --id p_0123456789 --limit 60

# Search the extracted Authors directory and inspect an author's papers + co-author graph
treedb-index authors --db /tmp/frontier-math-db --q kaneko --limit 20 --offset 0
treedb-index author --db /tmp/frontier-math-db --norm "ikuya kaneko"
```

## 3. Zero-Download Streaming MCP Server & Direct Static Assets

`math.treedb.dev` remains a 100% static TreeDB object store (static JSON + ~500 KiB metadata pack + immutable 128 KiB HTTP `206 Range` segments + `TreeDB/readonly` WASM). Instead of downloading the full release tarball, `treedb-index mcp --remote` (and `--remote` on every read CLI subcommand) streams only the needed 128 KiB Range blocks on demand and caches them locally.

### MCP Client Configuration (`mcp_config.json`)

Install the binary once (`go install github.com/snissn/frontier-math/tools/treedb-index@main`) and register the stdio MCP server in Claude Code, Codex, Cursor, or Antigravity:

```json
{
  "mcpServers": {
    "frontier-math-treedb": {
      "command": "treedb-index",
      "args": [
        "mcp",
        "--remote",
        "https://math.treedb.dev/release/v1/manifest.json"
      ]
    }
  }
}
```

Exposed MCP tools: `frontier_math_search`, `frontier_math_get_decl`, `frontier_math_get_module`, `frontier_math_get_paper`, `frontier_math_search_authors`, `frontier_math_get_author`, and `frontier_math_stats`.

### Zero-Download `--remote` CLI Quickstart

```sh
# Start the stdio MCP server directly over HTTP 206 Range streaming (defaults to math.treedb.dev)
treedb-index mcp --remote https://math.treedb.dev/release/v1/manifest.json

# Query or inspect corpus stats without downloading the full release pack (--remote caches blocks locally)
treedb-index stats --remote https://math.treedb.dev/release/v1/manifest.json
treedb-index query --remote https://math.treedb.dev/release/v1/manifest.json --q "Prime Geodesic Theorem" --semantic --limit 10
treedb-index author --remote https://math.treedb.dev/release/v1/manifest.json --norm "ikuya kaneko"
```

### Direct Static Object-Store, Manifest & WASM Assets

- Live Manifest JSON: `https://math.treedb.dev/release/v1/manifest.json`
- B+Tree Metadata Pack (~440 KiB, zstd): `https://math.treedb.dev/release/v1/snapshots/<snapshot_id>/meta.tar.zst` (named by `meta_file` in `manifest.json`)
- Range-Served Value/Leaf Segments: `https://math.treedb.dev/release/v1/objects/<prefix>/<sha256>/<file>` (named by `object_key` under `remote_segments` in `manifest.json`)
- SHA-256 Checksums: inline `meta_sha256` and per-segment `sha256` fields in `manifest.json`
- Browser WASM Engine: `https://math.treedb.dev/wasm/treedb.wasm`
- Upstream Index Repository: `https://github.com/tree-db/frontier-math`

## 4. Seven-Step Mathematical Research Workflow

1. **Baseline the corpus snapshot:** Run `treedb-index stats --db <dir>` (or read `manifest.json`) to verify snapshot freshness, labs, areas, and declaration kinds before citing counts.
2. **Cast a wide lexical + semantic net:** Run `treedb-index query --db <dir> --q "<concept>" --semantic --limit 25` to surface both exact Lean identifiers and conceptually related manuscripts/theorems.
3. **Narrow with structured facets:** Slice candidates with `--lab`, `--repo`, `--area` + `--subarea`, `--kind`, `--mega`, `--carriers`, or `--corrections` to isolate target results or formalization discrepancies.
4. **Hydrate the declaration & sibling context:** Run `treedb-index decl --db <dir> --id <id>` on promising hits to inspect full signatures, docstrings, attached `refs` (`paper_id`), and `moduleDecls`.
5. **Inspect the full indexed Lean module:** Run `treedb-index module --db <dir> --name <module>` to map surrounding definitions, helper lemmas, and the upstream `file` path.
6. **Follow the cited paper & proof graph:** Use `paper_id` from step 4 with `treedb-index paper --db <dir> --id <paperID>` to examine the prioritized declaration list and intra-paper proof dependency DAG, and pivot via `authors` / `author --norm "<name>"` to discover related works and collaborators.
7. **Verify against upstream Lean source:** Open the upstream `url`/`repo`/`file` directly to read any declarations omitted by `--max-decls-per-file`, check for `sorry`/custom axioms, and verify compilation under the upstream repository's Lean 4 toolchain.
