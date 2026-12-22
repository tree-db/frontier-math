# Frontier AI Lab Formal Math Search (`math.treedb.dev`)

**Object-Storage Search** for formal-math papers. This repository is a thin
domain wrapper over [`github.com/tree-db/objsearch@v0.1.0`](https://github.com/tree-db/objsearch)
and [`web/search.config.json`](web/search.config.json), using `leanparse` and
`proof_graph.js` as its math plugin. The CLI, MCP server, and browser share the
upstream remote reader; the browser runs Go WASM in a worker and caches
requested ranges in OPFS.

See [`docs/EXTENDING.md`](docs/EXTENDING.md) to adapt the same
Object-Storage Search contract to non-math corpora. Sibling wrappers include
[`pequalnp.treedb.dev`](https://pequalnp.treedb.dev) and
[`law.treedb.dev`](https://law.treedb.dev).

`math.treedb.dev` serves the web app and WASM assets from Cloudflare Workers
Static Assets (`cloudflare/site`, excluding `release/`, `test/`, and `CNAME`)
and serves snapshot data from R2 (`frontier-math-snapshots-prod`) at
`/release/v1/*`, with grace-window mark-and-sweep cleanup via
`scripts/gc_r2.py`. See [release checks](STAGING.md) for operational details.

## Indexed Frontier AI Lab Sources (`repos.json`)

- **Google DeepMind** — [`google-deepmind/formal-papers`](https://github.com/google-deepmind/formal-papers) (`PaperLib/`) + all 43 `google-deepmind/formal-papers-*` era repositories (`pre1500`–`2026`)
- **OpenAI** — [`openai/math`](https://github.com/openai/math) (736 manuscripts / 376 result families from `CONTENTS.md` with PDF links & abstracts + `lean/` Lean 4 formalizations)
- **Anthropic** — [`anthropics/formal-math`](https://github.com/anthropics/formal-math) (`3sum-apsp`, `eth`, `isp-hilbert-spaces`, `lattices`, `vp-vnp`, `zeta23`)
- **Axiom** — [`AxiomMath`](https://github.com/AxiomMath) (auto-discovered Lean 4 & TeX formal-math paper repositories: `CFSG`, `Stacks`, `erh-totally-real`, `Weil`, `Mordell`, `RamanujanPetersson`, `PrimeGapsLib`, etc.)

### Preparing an Atlas snapshot

Use a private work directory and an unpublished output directory. A direct
build prepares the database after its final checkpoint and close. For vector
indexes, use `build --no-pack` and then `embed-import --out`. Import without
`--out` leaves the build unpacked. The publishing step prepares once, using
a 32 MiB rotation target, and verifies the offline archive inputs and static
snapshot against one inventory. Individual frames can exceed the target.
Check destination limits before upload. If staging fails, discard the new
output and rebuild from a clean source. Keep the last verified release live.
