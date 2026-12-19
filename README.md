# Frontier AI Lab Formal Math Atlas (`math.treedb.dev`)

The Atlas builds a searchable TreeDB snapshot of formal-math papers. The CLI,
MCP server and browser share the upstream remote reader. The browser runs
Go WASM in a worker and caches requested ranges in OPFS.

This branch is a staging candidate. See [release checks](STAGING.md) before using it.

## Indexed Frontier AI Lab Sources (`repos.json`)

- **Google DeepMind** — [`google-deepmind/formal-papers`](https://github.com/google-deepmind/formal-papers) (`PaperLib/`) + all 43 `google-deepmind/formal-papers-*` era repositories (`pre1500`–`2026`)
- **OpenAI** — [`openai/math`](https://github.com/openai/math) (736 manuscripts / 376 result families from `CONTENTS.md` with PDF links & abstracts + `lean/` Lean 4 formalizations)
- **Anthropic** — [`anthropics/formal-math`](https://github.com/anthropics/formal-math) (`3sum-apsp`, `eth`, `isp-hilbert-spaces`, `lattices`, `vp-vnp`, `zeta23`)
- **Axiom** — [`AxiomMath`](https://github.com/AxiomMath) (auto-discovered Lean 4 & TeX formal-math paper repositories: `CFSG`, `Stacks`, `erh-totally-real`, `Weil`, `Mordell`, `RamanujanPetersson`, `PrimeGapsLib`, etc.)
