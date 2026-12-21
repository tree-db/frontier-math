//go:build !(js && wasm)

package remotestore

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/snissn/frontier-math/tools/internal/searchdb"
)

type packedFixture struct {
	workDir  string
	outDir   string
	manifest *searchdb.Manifest
}

func buildPackedFixture(t *testing.T) packedFixture {
	t.Helper()

	repoDir := filepath.Join(t.TempDir(), "formal-papers")
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(repoDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("scripts/canonical_l2_taxonomy.json", `{
  "schema_version": 1,
  "areas": {"Algebra": {}, "Topology": {}}
}`)

	mustWrite("PaperLib/Algebra/Lie/Bialgebra.lean", `module
namespace PaperLib.Algebra.Lie

/-- A Lie bialgebra structure over a commutative ring. -/
structure LieBialgebra (R L : Type*) where
  cobracket : L → L

/-- Drinfeld's coboundary criterion for semisimple Lie algebras. -/
theorem isCoboundary_of_isKilling (R L : Type*) : True := by
  trivial

/-- Kac-Roan-Wakimoto minimal quantum Hamiltonian reduction. -/
megatheorem kac_roan_wakimoto_minimal_qhr (x : Nat) : x = x

end PaperLib.Algebra.Lie
`)

	mustWrite("PaperLib/Topology/MetricSpace/Complete.lean", `module
namespace PaperLib.Topology.MetricSpace

/-- A complete metric space carrier. -/
class CompleteSpace (X : Type*) where
  complete : True

/-- Banach fixed point theorem. -/
lemma banach_fixed_point (X : Type*) : True := trivial

end PaperLib.Topology.MetricSpace
`)

	mustWrite("annotations/PaperLib/Algebra/Lie/Bialgebra.jsonl",
		`{"relation":"exactMatch","object":[{"location":{"module":"PaperLib.Algebra.Lie.Bialgebra"}}],"subject":[{"uri":"https://doi.org/10.1007/drinfeld","citation":{"title":"Quantum Groups and Lie Bialgebras","author":[{"family":"Drinfeld","given":"Vladimir"},{"family":"Kontsevich","given":"Maxim"}],"issued":{"date-parts":[[1987]]},"DOI":"10.1007/drinfeld"}}]}
`)

	workDir := filepath.Join(t.TempDir(), "workdb")
	outDir := filepath.Join(t.TempDir(), "releaseout")

	m, err := searchdb.BuildIndex(searchdb.BuildOptions{
		RepoDir:   repoDir,
		WorkDir:   workDir,
		CommitSHA: "abcdef1234567890",
		Workers:   2,
	})
	if err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}
	packed, err := searchdb.PackDir(workDir, outDir, m, searchdb.DefaultMaxPackMB)
	if err != nil {
		t.Fatalf("PackDir: %v", err)
	}
	if len(packed.RemoteSegments) == 0 {
		t.Fatal("expected PackDir to produce at least one remote segment")
	}

	return packedFixture{
		workDir:  workDir,
		outDir:   outDir,
		manifest: packed,
	}
}

func TestOpenEngine_SubpathRangeStreamingAndCaching(t *testing.T) {
	fx := buildPackedFixture(t)

	var (
		mu             sync.Mutex
		manifestHits   int
		metaHits       int
		segHits        int
		metaVParams    []string
		segVParams     []string
		segRanges      []string
		segAcceptEncs  []string
		unexpectedURLs []string
	)

	const mountPrefix = "/subpath/release/"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, mountPrefix) {
			mu.Lock()
			unexpectedURLs = append(unexpectedURLs, r.URL.String())
			mu.Unlock()
			http.NotFound(w, r)
			return
		}
		rel := strings.TrimPrefix(r.URL.Path, mountPrefix)
		mu.Lock()
		switch {
		case rel == "manifest.json":
			manifestHits++
		case rel == fx.manifest.MetaFile:
			metaHits++
			metaVParams = append(metaVParams, r.URL.Query().Get("v"))
		case strings.HasPrefix(rel, "segments/"):
			segHits++
			segVParams = append(segVParams, r.URL.Query().Get("v"))
			segRanges = append(segRanges, r.Header.Get("Range"))
			segAcceptEncs = append(segAcceptEncs, r.Header.Get("Accept-Encoding"))
		default:
			unexpectedURLs = append(unexpectedURLs, r.URL.String())
		}
		mu.Unlock()

		fullPath := filepath.Join(fx.outDir, filepath.FromSlash(rel))
		http.ServeFile(w, r, fullPath)
	}))
	defer srv.Close()

	cacheDir := filepath.Join(t.TempDir(), "cache")
	manifestURL := srv.URL + mountPrefix + "manifest.json"

	// Open local baseline engine for exact result parity checks.
	localEng, err := searchdb.OpenEngine(fx.workDir)
	if err != nil {
		t.Fatalf("OpenEngine(local): %v", err)
	}
	defer func() { _ = localEng.Close() }()

	// First OpenEngine: downloads manifest, meta pack, and lazy Range blocks.
	eng1, err := OpenEngine(context.Background(), OpenOptions{
		ManifestURL: manifestURL,
		CacheDir:    cacheDir,
		Transport:   srv.Client().Transport,
	})
	if err != nil {
		t.Fatalf("OpenEngine(1): %v", err)
	}

	if !reflect.DeepEqual(eng1.Stats(), localEng.Stats()) {
		t.Fatalf("Stats mismatch:\nremote=%+v\nlocal=%+v", eng1.Stats(), localEng.Stats())
	}

	queries := []searchdb.SearchQuery{
		{Q: "bialgebra", Limit: 10},
		{Q: "drinfeld", Limit: 10},
		{Area: "Topology", CarriersOnly: true, Limit: 10},
	}
	for _, q := range queries {
		got, err := eng1.Search(q)
		if err != nil {
			t.Fatalf("eng1.Search(%+v): %v", q, err)
		}
		want, err := localEng.Search(q)
		if err != nil {
			t.Fatalf("localEng.Search(%+v): %v", q, err)
		}
		got.ElapsedMs = 0
		want.ElapsedMs = 0
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Search(%+v) mismatch:\nremote=%+v\nlocal=%+v", q, got, want)
		}
	}

	mu.Lock()
	if len(unexpectedURLs) > 0 {
		t.Fatalf("unexpected HTTP URLs requested (subpath resolution bug): %v", unexpectedURLs)
	}
	if manifestHits != 1 || metaHits != 1 {
		t.Fatalf("expected 1 manifest hit and 1 meta hit, got manifest=%d meta=%d", manifestHits, metaHits)
	}
	if segHits == 0 {
		t.Fatalf("expected at least 1 HTTP Range segment fetch, got 0")
	}
	wantMetaV := fx.manifest.MetaSHA256[:12]
	if len(metaVParams) != 1 || metaVParams[0] != wantMetaV {
		t.Fatalf("expected meta ?v=%s, got %v", wantMetaV, metaVParams)
	}
	validSegV := make(map[string]bool)
	for _, s := range fx.manifest.RemoteSegments {
		if len(s.SHA256) >= 12 {
			validSegV[s.SHA256[:12]] = true
		}
	}
	for i, v := range segVParams {
		if !validSegV[v] {
			t.Fatalf("segment request %d missing/invalid ?v=%q (valid=%v)", i, v, validSegV)
		}
		if !strings.HasPrefix(segRanges[i], "bytes=") {
			t.Fatalf("segment request %d missing Range header: %q", i, segRanges[i])
		}
		if segAcceptEncs[i] != "identity" {
			t.Fatalf("segment request %d expected Accept-Encoding=identity, got %q", i, segAcceptEncs[i])
		}
	}
	segHitsAfterFirstRun := segHits
	mu.Unlock()

	// Repeat queries on the same engine: 0 additional HTTP requests (LRU cache hit).
	for _, q := range queries {
		if _, err := eng1.Search(q); err != nil {
			t.Fatalf("eng1 repeat Search(%+v): %v", q, err)
		}
	}
	mu.Lock()
	if segHits != segHitsAfterFirstRun {
		t.Fatalf("expected 0 HTTP segment requests on in-memory cache hit, got %d new", segHits-segHitsAfterFirstRun)
	}
	mu.Unlock()

	if err := eng1.Close(); err != nil {
		t.Fatalf("eng1.Close: %v", err)
	}

	// Reopen a brand new Engine against the same CacheDir:
	// - manifest.json is fetched once
	// - the verified metadata cache supplies the new staging directory
	// - previously cached segment blocks are served from disk with 0 HTTP requests.
	eng2, err := OpenEngine(context.Background(), OpenOptions{
		ManifestURL: manifestURL,
		CacheDir:    cacheDir,
		Transport:   srv.Client().Transport,
	})
	if err != nil {
		t.Fatalf("OpenEngine(2): %v", err)
	}
	defer func() { _ = eng2.Close() }()

	for _, q := range queries {
		got, err := eng2.Search(q)
		if err != nil {
			t.Fatalf("eng2.Search(%+v): %v", q, err)
		}
		if got.Total == 0 {
			t.Fatalf("eng2.Search(%+v) returned 0 hits", q)
		}
	}

	mu.Lock()
	if manifestHits != 2 {
		t.Fatalf("expected 2 total manifest hits after reopen, got %d", manifestHits)
	}
	if metaHits != 1 {
		t.Fatalf("expected metadata cache reuse on reopen, got %d fetches", metaHits)
	}
	if segHits != segHitsAfterFirstRun {
		t.Fatalf("expected 0 HTTP segment requests on disk-cached reopen, got %d new", segHits-segHitsAfterFirstRun)
	}
	mu.Unlock()
}

func TestOpenEngine_MetaSHA256TamperRejectedBeforeUnpack(t *testing.T) {
	fx := buildPackedFixture(t)

	const mountPrefix = "/subpath/release/"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimPrefix(r.URL.Path, mountPrefix)
		if rel == fx.manifest.MetaFile {
			raw, err := os.ReadFile(filepath.Join(fx.outDir, fx.manifest.MetaFile))
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			// Flip a byte in the meta archive to simulate tampering.
			raw[len(raw)-1] ^= 0xff
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(raw)
			return
		}
		http.ServeFile(w, r, filepath.Join(fx.outDir, filepath.FromSlash(rel)))
	}))
	defer srv.Close()

	cacheDir := filepath.Join(t.TempDir(), "cache")
	_, err := OpenEngine(context.Background(), OpenOptions{
		ManifestURL: srv.URL + mountPrefix + "manifest.json",
		CacheDir:    cacheDir,
		Transport:   srv.Client().Transport,
	})
	if err == nil || !strings.Contains(err.Error(), "digest mismatch") {
		t.Fatalf("expected meta SHA-256 mismatch error, got %v", err)
	}

	matches, err := filepath.Glob(filepath.Join(cacheDir, "snapshot-*"))
	if err != nil || len(matches) != 0 {
		t.Fatalf("tampered metadata left staging directories %v: %v", matches, err)
	}
}

func TestOpenEngine_ManifestValidationErrors(t *testing.T) {
	t.Run("non-200 manifest", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		}))
		defer srv.Close()
		if _, err := OpenEngine(context.Background(), OpenOptions{
			ManifestURL: srv.URL + "/manifest.json",
			CacheDir:    t.TempDir(),
			Transport:   srv.Client().Transport,
		}); err == nil {
			t.Fatal("expected error for 503 manifest")
		}
	})

	t.Run("invalid JSON manifest", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("{not json"))
		}))
		defer srv.Close()
		if _, err := OpenEngine(context.Background(), OpenOptions{
			ManifestURL: srv.URL + "/manifest.json",
			CacheDir:    t.TempDir(),
			Transport:   srv.Client().Transport,
		}); err == nil {
			t.Fatal("expected error for invalid JSON manifest")
		}
	})

	badManifests := []struct {
		name string
		m    searchdb.Manifest
	}{
		{
			name: "missing meta_file",
			m: searchdb.Manifest{
				RemoteSegments: []searchdb.RemoteSegmentMeta{{Path: "value_vlog/a.log", URL: "./release/segments/value_vlog/a.log", Size: 10}},
			},
		},
		{
			name: "empty remote_segments",
			m: searchdb.Manifest{
				MetaFile: "formal-papers-meta.tar.gz",
			},
		},
		{
			name: "path traversal segment",
			m: searchdb.Manifest{
				MetaFile:       "formal-papers-meta.tar.gz",
				RemoteSegments: []searchdb.RemoteSegmentMeta{{Path: "../escape.log", URL: "./a.log", Size: 10}},
			},
		},
		{
			name: "nested path traversal segment",
			m: searchdb.Manifest{
				MetaFile:       "formal-papers-meta.tar.gz",
				RemoteSegments: []searchdb.RemoteSegmentMeta{{Path: "value_vlog/../../escape.log", URL: "./a.log", Size: 10}},
			},
		},
		{
			name: "absolute segment path",
			m: searchdb.Manifest{
				MetaFile:       "formal-papers-meta.tar.gz",
				RemoteSegments: []searchdb.RemoteSegmentMeta{{Path: "/etc/passwd", URL: "./a.log", Size: 10}},
			},
		},
		{
			name: "backslash segment path",
			m: searchdb.Manifest{
				MetaFile:       "formal-papers-meta.tar.gz",
				RemoteSegments: []searchdb.RemoteSegmentMeta{{Path: `value_vlog\evil.log`, URL: "./a.log", Size: 10}},
			},
		},
	}

	for _, tc := range badManifests {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.m)
			if err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write(raw)
			}))
			defer srv.Close()
			if _, err := OpenEngine(context.Background(), OpenOptions{
				ManifestURL: srv.URL + "/release/manifest.json",
				CacheDir:    t.TempDir(),
				Transport:   srv.Client().Transport,
			}); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestDefaultManifestKeepsLiveEndpointDuringStaging(t *testing.T) {
	const live = "https://math.treedb.dev/release/v1/manifest.json"
	if DefaultManifestURL != live {
		t.Fatalf("default manifest URL must point to the canonical v1 endpoint: %s", DefaultManifestURL)
	}
}
