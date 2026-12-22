# Extending Object-Storage Search to Non-Math Corpora

This guide documents how to configure, feed, and migrate any static corpus (docs, sites, public corpora, codebases, blog posts, legal codes, complexity proofs, etc.) onto TreeDB's **Object-Storage Search** (*Object-Storage-Backed Search*) contract defined in [`tools/internal/objsearch`](../tools/internal/objsearch) and [`web/search.config.json`](../web/search.config.json).

`objsearch` is intentionally domain-agnostic and uses only the Go standard library (zero `leanparse` dependency). A working non-math reference fixture lives at [`tools/internal/objsearch/testdata/mini_corpus/`](../tools/internal/objsearch/testdata/mini_corpus) and is exercised end-to-end by [`tools/internal/objsearch/fixture_test.go`](../tools/internal/objsearch/fixture_test.go).

## 1. Configuration files (`search.config.json`)

Object-Storage Search uses two distinct JSON configs with separate responsibilities:

1. **Corpus / ingest config** (`tools/internal/objsearch.SearchConfig`) — consumed by Go tools and adapters.
2. **Frontend runtime config** (`web/search.config.json`) — fetched at runtime by `web/app.js` via `loadSearchConfig("./search.config.json")`.

### 1.1 Go ingest config (`objsearch.SearchConfig`)

Parsed strictly via `objsearch.LoadConfig` / `objsearch.ParseConfig` (`DisallowUnknownFields()` and trailing-token rejection apply).

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `id` | `string` | Yes | Identifier starting with lowercase ASCII letter or digit; allowed chars: `a-z`, `0-9`, `-`, `_`, `.`. |
| `name` | `string` | Yes | Non-empty human-readable corpus name. |
| `description` | `string` | No | Short corpus summary. |
| `site_url` | `string` | No | Absolute `http(s)` URL for the deployed site. |
| `repo_url` | `string` | No | Absolute `http(s)` URL for the source repository. |
| `url_template` | `string` | No | No whitespace; must contain `{id}` or `{slug}`; must be an absolute `http(s)` URL or root-relative path (not `//...`). |
| `manifest_url` | `string` | No | Absolute `http(s)` URL for the published manifest. |
| `facets` | `[]FacetDef` | No | Array of `{id, label, description?, multi?}` with unique valid `id`s and non-empty `label`s. |
| `tabs` | `[]TabDef` | No | Array of `{id, label, kind?, path?}` with unique valid `id`s and non-empty `label`s. |

### 1.2 Web runtime config (`web/search.config.json`)

Loaded by `web/app.js` and merged over `DEFAULT_SEARCH_CONFIG`. Missing or unreachable configs fall back gracefully to defaults.

| Field | Type | Purpose |
| --- | --- | --- |
| `schemaVersion` | `number` | Schema version (currently `1`). |
| `id` | `string` | Corpus / search instance identifier (e.g. `"frontier-math"`). |
| `storeName` | `string` | OPFS / browser snapshot store name (e.g. `"formal-papers-snapshots-v2"`). |
| `branding` | `object` | `{title, shortName, ariaLabel, poweredBy, description}` applied to `<title>`, meta description, and header controls. |
| `urls` | `object` | `{site, parent, repo, releaseTag, releaseApi, manifest, skill}`. **`urls.manifest` defaults to the relative path `"./release/v1/manifest.json"`** and is resolved against `window.location.href` via `resolveManifestUrl`. |
| `facets` | `object` | UI labels for `{searchMode, lab, repo, corrections, area, author, kind, sort}`. |
| `plugins` | `string[]` | Optional frontend plugin identifiers (e.g. `["lean-proof-graph"]`). Omitting `plugins` inherits the default `["lean-proof-graph"]` list; non-Lean deployments must explicitly set `"plugins": []`. |

## 2. Feeding documents: `documents.jsonl` or custom `Adapter`

### 2.1 Exporting `documents.jsonl`

The built-in `objsearch.JSONLAdapter` reads newline-delimited JSON objects decoded strictly into `objsearch.Document`:

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `id` | `string` | Yes | Must be non-blank and unique within the file. |
| `title` | `string` | Yes | Must be non-blank. |
| `kind` | `string` | No | Record type (e.g. `"article"`, `"statute"`, `"theorem"`). |
| `summary` | `string` | No | Short summary / excerpt. |
| `body` | `string` | No | Full searchable body text. |
| `url` | `string` | No | Explicit canonical URL. If empty and `URLTemplate` is set, `RenderURL` populates it using component-aware escaping. |
| `tags` | `string[]` | No | Freeform tags. |
| `author` | `string` | No | Author attribution. |
| `source` | `string` | No | Upstream source or exporter identifier. |
| `facets` | `map[string][]string` | No | Facet ID → values map matching `facets[].id` in `search.config.json`. |
| `links` | `string[]` | No | Cross-references to related document IDs. |
| `extra` | `map[string]any` | No | Arbitrary metadata. Decoded with `UseNumber()` to preserve integer precision. |

Behavior guarantees in `JSONLAdapter`:
- Rejects unknown fields, malformed JSON, trailing tokens, duplicate IDs, blank `id`/`title`, and canceled contexts.
- Sorts loaded records deterministically via `SortDocuments` (`ID`, then `Kind`, then `Title`, then `URL`).
- Skips blank lines.

### 2.2 Implementing a custom `Adapter`

> **Note (Go `internal/` package restriction):** `tools/internal/objsearch` lives under an `internal/` path inside the `github.com/snissn/frontier-math/tools` Go module (`tools/go.mod`). Go restricts importing it to packages within that module tree. Custom Go adapters importing `objsearch` must currently live inside `frontier-math/tools`. **For sibling repositories, export `documents.jsonl` (Section 2.1)** until a public shared package is available.

When your corpus does not start as JSONL (and your adapter lives inside `frontier-math/tools`), implement the `objsearch.Adapter` interface:

```go
package mycorpus

import (
    "context"

    "github.com/snissn/frontier-math/tools/internal/objsearch"
)

type MyAdapter struct {
    URLTemplate string
}

func (a *MyAdapter) Name() string { return "mycorpus" }

func (a *MyAdapter) Load(ctx context.Context, src string) ([]objsearch.Document, error) {
    var docs []objsearch.Document
    // 1. Parse source records and map them into objsearch.Document values.
    // 2. Call doc.Validate() and check for duplicate doc.ID values.
    // 3. Fill missing doc.URL with objsearch.RenderURL(a.URLTemplate, doc).
    // 4. Call objsearch.SortDocuments(docs) before returning.
    return docs, nil
}
```

### 2.3 Verifying with the non-math fixture

```bash
cd tools
go vet ./internal/objsearch/...
go test -race -v ./internal/objsearch/...
go list -f '{{.Imports}}' ./internal/objsearch
```

## 3. Migration checklists

Keep changes to sibling repositories in their own PRs; do not push cross-repo edits from `tree-db/frontier-math`.

### 3.1 `tree-db/lean-us-law-index`

1. Add a repo-local `search.config.json` (matching `objsearch.SearchConfig`) with:
   - `id` (e.g. `"lean-us-law-index"`), `name`, `site_url`, `repo_url`, and a `url_template` targeting statute pages (e.g. `"/statute/{slug}"`).
   - `facets` covering statutory dimensions (e.g. `title`, `chapter`, `topic`).
   - `tabs` for search and browse views.
2. Export statutes as `documents.jsonl` (or wrap the existing parser in an `objsearch.Adapter` within `frontier-math/tools` due to Go `internal/` visibility):
   - Map canonical citation to `id`, heading to `title`, section text to `body`, summary/snippet to `summary`, statutory hierarchy to `facets`, and cross-citations to `links`.
   - Keep Lean-specific metadata in `extra`.
3. Update the static `web/search.config.json` with US Law branding, `storeName`, `urls` (keeping `urls.manifest` at `"./release/v1/manifest.json"` unless hosting the manifest externally), and facet labels.
4. Set `plugins` explicitly (include `"lean-proof-graph"` only if shipping Lean proof-graph artifacts).
5. Run strict config/JSONL validation in CI so malformed records, unknown fields, and duplicate IDs fail closed.

### 3.2 `tree-db/pequalnp-index`

1. Add a repo-local `search.config.json` (matching `objsearch.SearchConfig`) with:
   - `id` (e.g. `"pequalnp-index"`), `name`, `site_url`, `repo_url`, and a `url_template` targeting proof/paper entries (e.g. `"/entry/{slug}"`).
   - `facets` for domain-specific filters (e.g. `category`, `status`, `author`, `year`).
   - `tabs` matching the site navigation.
2. Export entries to `documents.jsonl` (or implement an `objsearch.Adapter` within `frontier-math/tools` due to Go `internal/` visibility):
   - Populate `id`, `title`, `kind`, `summary`, `body`, `tags`, `author`, `source`, `facets`, and `links` for citation/dependency edges.
   - Store complexity-specific or proof-status fields in `extra`.
3. Update `web/search.config.json` with project branding, a unique `storeName` (to avoid OPFS cache collisions with other Object-Storage Search deployments), `urls` (retaining `"./release/v1/manifest.json"` default when co-hosted), and domain facet labels.
4. Configure `plugins` (`[]` if no Lean proof graph is used, or `["lean-proof-graph"]` if Lean artifacts are published).
5. Add a fixture-style smoke test verifying config load, deterministic document ordering, URL rendering, and facet counts before deploying.
