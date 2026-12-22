package searchdb

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/snissn/frontier-math/tools/internal/leanparse"
)

func TestLoadSearchConfig_CanonicalAndWebEnvelope(t *testing.T) {
	// 1. Canonical objsearch.SearchConfig JSON
	canonPath := filepath.Join(t.TempDir(), "canon.json")
	canonJSON := `{
		"id": "custom-corpus",
		"name": "Custom Corpus",
		"description": "Canonical objsearch config.",
		"site_url": "https://example.org",
		"repo_url": "https://github.com/example/corpus",
		"manifest_url": "https://example.org/release/v1/manifest.json",
		"facets": [{"id": "topic", "label": "Topic"}],
		"tabs": [{"id": "browse", "label": "Browse"}]
	}`
	if err := os.WriteFile(canonPath, []byte(canonJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadSearchConfig(canonPath)
	if err != nil {
		t.Fatalf("LoadSearchConfig canonical: %v", err)
	}
	if cfg.ID != "custom-corpus" || cfg.Name != "Custom Corpus" || cfg.ManifestURL != "https://example.org/release/v1/manifest.json" {
		t.Fatalf("unexpected canonical config: %+v", cfg)
	}
	if len(cfg.Facets) != 1 || cfg.Facets[0].ID != "topic" || len(cfg.Tabs) != 1 || cfg.Tabs[0].ID != "browse" {
		t.Fatalf("unexpected facets/tabs: %+v", cfg)
	}

	// 2. Real web/search.config.json envelope
	webCfgPath := filepath.Join("..", "..", "..", "web", "search.config.json")
	webCfg, err := LoadSearchConfig(webCfgPath)
	if err != nil {
		t.Fatalf("LoadSearchConfig web/search.config.json: %v", err)
	}
	if webCfg.ID != "frontier-math" || webCfg.Name != "Frontier Math" {
		t.Fatalf("unexpected web config: %+v", webCfg)
	}
	if webCfg.SiteURL != "https://math.treedb.dev" || webCfg.RepoURL != "https://github.com/tree-db/frontier-math" {
		t.Fatalf("unexpected web config URLs: %+v", webCfg)
	}
	// Relative ./release/v1/manifest.json is omitted from absolute ManifestURL.
	if webCfg.ManifestURL != "" {
		t.Fatalf("expected empty ManifestURL for relative web manifest, got %q", webCfg.ManifestURL)
	}
	if len(webCfg.Facets) == 0 || len(webCfg.Tabs) == 0 {
		t.Fatalf("expected facets and tabs from web config, got facets=%d tabs=%d", len(webCfg.Facets), len(webCfg.Tabs))
	}

	// 3. Invalid config fails loudly
	badPath := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(badPath, []byte(`{"unknown_field": true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSearchConfig(badPath); err == nil {
		t.Fatal("expected error for invalid search config")
	}

	// 4. Malformed web urls.manifest fails loudly during CLI validation
	badManifestPath := filepath.Join(t.TempDir(), "bad-manifest.json")
	badManifestJSON := `{
		"schemaVersion": 1,
		"id": "custom-corpus",
		"branding": {"shortName": "Custom"},
		"urls": {"manifest": "https://[::1/manifest.json"}
	}`
	if err := os.WriteFile(badManifestPath, []byte(badManifestJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSearchConfig(badManifestPath); err == nil {
		t.Fatal("expected error for malformed urls.manifest")
	} else if !strings.Contains(err.Error(), "urls.manifest") {
		t.Fatalf("expected error mentioning urls.manifest, got: %v", err)
	}
}

func TestDeclToDocument_IsolatesLeanparseRef(t *testing.T) {
	decl := DeclRecord{
		ID:             42,
		Name:           "PaperLib.Algebra.Lie.LieBialgebra",
		Short:          "LieBialgebra",
		Kind:           "structure",
		Area:           "Algebra",
		Subarea:        "Lie",
		Module:         "PaperLib.Algebra.Lie.Bialgebra",
		File:           "PaperLib/Algebra/Lie/Bialgebra.lean",
		Line:           10,
		Sig:            "structure LieBialgebra (R L : Type*)",
		Doc:            "A Lie bialgebra structure.",
		Mega:           true,
		HasCorrection:  true,
		CorrectionNote: "Strengthened hypothesis.",
		Lab:            "Google DeepMind",
		Repo:           "google-deepmind/formal-papers",
		URL:            "https://github.com/google-deepmind/formal-papers/blob/main/PaperLib/Algebra/Lie/Bialgebra.lean#L10",
		Refs: []leanparse.Ref{
			{
				URL:     "https://doi.org/10.1007/drinfeld",
				Authors: "Vladimir Drinfeld",
			},
		},
	}

	doc := DeclToDocument(decl)
	if err := doc.Validate(); err != nil {
		t.Fatalf("doc.Validate(): %v", err)
	}
	if doc.ID != "42" || doc.Title != "LieBialgebra" || doc.Kind != "structure" {
		t.Fatalf("unexpected doc identity: %+v", doc)
	}
	if doc.Author != "Vladimir Drinfeld" || len(doc.Links) != 1 || doc.Links[0] != "https://doi.org/10.1007/drinfeld" {
		t.Fatalf("unexpected doc author/links: %+v", doc)
	}
	if doc.Facets["area"][0] != "Algebra" || doc.Facets["lab"][0] != "Google DeepMind" {
		t.Fatalf("unexpected doc facets: %+v", doc.Facets)
	}
}
