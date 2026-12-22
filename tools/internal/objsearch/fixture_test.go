package objsearch_test

import (
	"context"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/snissn/frontier-math/tools/internal/objsearch"
)

func TestMiniCorpusFixtureEndToEnd(t *testing.T) {
	fixtureDir := filepath.Join("testdata", "mini_corpus")
	cfgPath := filepath.Join(fixtureDir, "search.config.json")
	docsPath := filepath.Join(fixtureDir, "documents.jsonl")

	cfg, err := objsearch.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig(%q): %v", cfgPath, err)
	}
	if cfg.ID != "treedb-blog-mini" {
		t.Fatalf("cfg.ID = %q, want %q", cfg.ID, "treedb-blog-mini")
	}
	if cfg.URLTemplate != "https://treedb.dev/blog/{slug}" {
		t.Fatalf("cfg.URLTemplate = %q, want %q", cfg.URLTemplate, "https://treedb.dev/blog/{slug}")
	}

	adapter := objsearch.NewJSONLAdapter(cfg.URLTemplate)
	docs, err := adapter.Load(context.Background(), docsPath)
	if err != nil {
		t.Fatalf("adapter.Load(%q): %v", docsPath, err)
	}
	if len(docs) != 3 {
		t.Fatalf("len(docs) = %d, want 3", len(docs))
	}

	// Verify deterministic sort order (fixture file is intentionally unsorted: 003, 001, 002).
	wantIDs := []string{"POST-001", "POST-002", "POST-003"}
	gotIDs := []string{docs[0].ID, docs[1].ID, docs[2].ID}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("sorted IDs = %v, want %v", gotIDs, wantIDs)
	}

	// Verify explicit URL preservation and URL template rendering.
	wantURLs := map[string]string{
		"POST-001": "https://treedb.dev/blog/welcome",
		"POST-002": "https://treedb.dev/blog/post-002",
		"POST-003": "https://treedb.dev/blog/post-003",
	}
	for _, doc := range docs {
		if err := doc.Validate(); err != nil {
			t.Fatalf("doc %s Validate(): %v", doc.ID, err)
		}
		if doc.URL != wantURLs[doc.ID] {
			t.Fatalf("doc %s URL = %q, want %q", doc.ID, doc.URL, wantURLs[doc.ID])
		}
		if doc.Author == "" || doc.Summary == "" || doc.Body == "" {
			t.Fatalf("doc %s missing author, summary, or body: %+v", doc.ID, doc)
		}
		if len(doc.Tags) == 0 || len(doc.Links) == 0 {
			t.Fatalf("doc %s missing tags or links: %+v", doc.ID, doc)
		}
	}

	// Verify facet extraction against facets declared in search.config.json.
	facetCounts := make(map[string]map[string]int, len(cfg.Facets))
	for _, f := range cfg.Facets {
		facetCounts[f.ID] = make(map[string]int)
	}
	for _, doc := range docs {
		for facetID, counts := range facetCounts {
			for _, val := range doc.Facets[facetID] {
				counts[val]++
			}
		}
	}

	if got := facetCounts["category"]["storage"]; got != 2 {
		t.Fatalf("category=storage count = %d, want 2", got)
	}
	if got := facetCounts["category"]["announcements"]; got != 1 {
		t.Fatalf("category=announcements count = %d, want 1", got)
	}
	if got := facetCounts["series"]["zero-server"]; got != 3 {
		t.Fatalf("series=zero-server count = %d, want 3", got)
	}
	if got := facetCounts["series"]["indexing"]; got != 1 {
		t.Fatalf("series=indexing count = %d, want 1", got)
	}
}

func TestObjSearchHasNoLeanParseImport(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob *.go: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("expected Go source files in objsearch package")
	}

	fset := token.NewFileSet()
	checked := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		checked++
		parsed, err := parser.ParseFile(fset, file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse imports of %s: %v", file, err)
		}
		for _, imp := range parsed.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote import %s in %s: %v", imp.Path.Value, file, err)
			}
			if strings.Contains(path, "leanparse") {
				t.Fatalf("objsearch file %s must not import leanparse (found %q)", file, path)
			}
		}
	}
	if checked == 0 {
		t.Fatal("expected at least one non-test Go file in objsearch")
	}
}
