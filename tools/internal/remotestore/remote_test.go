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

func buildPackedFixtureForCommit(t *testing.T, commitSHA, extraTheorem string) packedFixture {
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

	extra := ""
	if extraTheorem != "" {
		extra = "\n/-- Refresh sentinel theorem. -/\ntheorem " + extraTheorem + " (x : Nat) : x = x := rfl\n"
	}

	mustWrite("PaperLib/Algebra/Lie/Bialgebra.lean", `module
namespace PaperLib.Algebra.Lie

/-- A Lie bialgebra structure over a commutative ring. -/
structure LieBialgebra (R L : Type*) where
  cobracket : L → L

/-- Drinfeld's coboundary criterion for semisimple Lie algebras. -/
theorem isCoboundary_of_isKilling (R L : Type*) : True := by
  trivial
`+extra+`
end PaperLib.Algebra.Lie
`)

	workDir := filepath.Join(t.TempDir(), "workdb")
	outDir := filepath.Join(t.TempDir(), "releaseout")

	m, err := searchdb.BuildIndex(searchdb.BuildOptions{
		RepoDir:   repoDir,
		WorkDir:   workDir,
		CommitSHA: commitSHA,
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

func TestSessionReaderRefreshesOn404(t *testing.T) {
	fx1 := buildPackedFixtureForCommit(t, "1111111111111111", "")
	fx2 := buildPackedFixtureForCommit(t, "2222222222222222", "sentinel_after_refresh")

	const mountPrefix = "/release/"
	var (
		mu             sync.Mutex
		active         = fx1
		evictedGen1    bool
		manifest503    bool
		manifestHits   int
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, mountPrefix) {
			http.NotFound(w, r)
			return
		}
		rel := strings.TrimPrefix(r.URL.Path, mountPrefix)
		mu.Lock()
		cur := active
		evict1 := evictedGen1
		failManifest := manifest503
		if rel == "manifest.json" {
			manifestHits++
		}
		mu.Unlock()

		if rel == "manifest.json" && failManifest {
			http.Error(w, "refresh unavailable", http.StatusServiceUnavailable)
			return
		}
		if rel == "manifest.json" {
			http.ServeFile(w, r, filepath.Join(cur.outDir, "manifest.json"))
			return
		}
		if evict1 && strings.HasPrefix(rel, "segments/") {
			// Serve 404 only for evicted gen1 segments.
			if _, err := os.Stat(filepath.Join(fx2.outDir, filepath.FromSlash(rel))); err != nil {
				http.NotFound(w, r)
				return
			}
			// Even if the relative path matches, check if it belongs to fx1 by checking query v=.
			v := r.URL.Query().Get("v")
			for _, s := range fx1.manifest.RemoteSegments {
				if len(s.SHA256) >= 12 && s.SHA256[:12] == v {
					http.NotFound(w, r)
					return
				}
			}
		}
		if _, err := os.Stat(filepath.Join(cur.outDir, filepath.FromSlash(rel))); err == nil {
			http.ServeFile(w, r, filepath.Join(cur.outDir, filepath.FromSlash(rel)))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	sr, err := OpenSessionReader(context.Background(), OpenOptions{
		ManifestURL: srv.URL + mountPrefix + "manifest.json",
		CacheDir:    filepath.Join(t.TempDir(), "cache"),
		Transport:   srv.Client().Transport,
	})
	if err != nil {
		t.Fatalf("OpenSessionReader: %v", err)
	}
	defer func() { _ = sr.Close() }()

	// Warm reads on unchanged snapshot must keep rebuild count == 1.
	for i := 0; i < 3; i++ {
		if err := sr.Read(context.Background(), func(eng *searchdb.Engine) error {
			stats := eng.Stats()
			if stats.Manifest.CommitSHA != "1111111111111111" {
				t.Fatalf("expected gen1 commit, got %q", stats.Manifest.CommitSHA)
			}
			return nil
		}); err != nil {
			t.Fatalf("warm Read %d: %v", i, err)
		}
	}
	sr.mu.Lock()
	rebuildsAfterWarm := sr.rebuilds
	sr.mu.Unlock()
	if rebuildsAfterWarm != 1 {
		t.Fatalf("expected 1 engine build across warm reads, got %d", rebuildsAfterWarm)
	}

	// Simulate R2 GC evicting gen1 segments and publishing gen2 manifest.
	if err := sr.session.Clear(context.Background()); err != nil {
		t.Fatalf("session.Clear: %v", err)
	}
	mu.Lock()
	active = fx2
	evictedGen1 = true
	manifestHitsBefore := manifestHits
	mu.Unlock()

	var gotCommit string
	var gotHits int
	if err := sr.Read(context.Background(), func(eng *searchdb.Engine) error {
		// Search for a term present in gen1 so hydrating hits the evicted
		// value_vlog segment (HTTP 404 -> rangehttp.ErrStale -> refresh to gen2).
		res, err := eng.Search(searchdb.SearchQuery{Q: "bialgebra", Limit: 5})
		if err != nil {
			return err
		}
		gotCommit = eng.Stats().Manifest.CommitSHA
		gotHits = res.Total
		return nil
	}); err != nil {
		t.Fatalf("Read after 404 eviction failed: %v", err)
	}
	if gotCommit != "2222222222222222" {
		t.Fatalf("expected refreshed gen2 commit, got %q", gotCommit)
	}
	if gotHits == 0 {
		t.Fatalf("expected bialgebra hit after refresh, got 0")
	}

	mu.Lock()
	manifestDelta := manifestHits - manifestHitsBefore
	mu.Unlock()
	if manifestDelta != 1 {
		t.Fatalf("expected exactly 1 manifest refresh, got %d", manifestDelta)
	}

	sr.mu.Lock()
	rebuildsAfterRefresh := sr.rebuilds
	sr.mu.Unlock()
	if rebuildsAfterRefresh != 2 {
		t.Fatalf("expected 2 engine builds after refresh, got %d", rebuildsAfterRefresh)
	}

	// Another warm read on gen2 must not rebuild again.
	if err := sr.Read(context.Background(), func(eng *searchdb.Engine) error {
		_ = eng.Stats()
		return nil
	}); err != nil {
		t.Fatalf("post-refresh warm Read: %v", err)
	}
	sr.mu.Lock()
	rebuildsAfterGen2Warm := sr.rebuilds
	sr.mu.Unlock()
	if rebuildsAfterGen2Warm != 2 {
		t.Fatalf("expected rebuild count to remain 2 on warm gen2 read, got %d", rebuildsAfterGen2Warm)
	}

	// Simulate failed refresh on a fresh SessionReader whose initial segment
	// read hits 404 while manifest.json returns 503.
	mu.Lock()
	active = fx2
	evictedGen1 = false
	manifest503 = false
	mu.Unlock()

	srFail, err := OpenSessionReader(context.Background(), OpenOptions{
		ManifestURL: srv.URL + mountPrefix + "manifest.json",
		CacheDir:    filepath.Join(t.TempDir(), "cache-fail"),
		Transport:   srv.Client().Transport,
	})
	if err != nil {
		t.Fatalf("OpenSessionReader(fail): %v", err)
	}
	defer func() { _ = srFail.Close() }()

	mu.Lock()
	manifest503 = true
	active = packedFixture{outDir: t.TempDir()} // segments now return 404
	manifestHitsBeforeFail := manifestHits
	mu.Unlock()

	err = srFail.Read(context.Background(), func(eng *searchdb.Engine) error {
		_, err := eng.Search(searchdb.SearchQuery{Q: "bialgebra", Limit: 5})
		return err
	})
	if err == nil {
		t.Fatal("expected error when segment returns 404 and manifest refresh returns 503")
	}
	mu.Lock()
	manifestHitsDeltaFail := manifestHits - manifestHitsBeforeFail
	mu.Unlock()
	if manifestHitsDeltaFail != 1 {
		t.Fatalf("expected 1 failed manifest refresh attempt, got %d", manifestHitsDeltaFail)
	}
}

func BenchmarkSessionReaderWarmRead(b *testing.B) {
	repoDir := filepath.Join(b.TempDir(), "formal-papers")
	mustWrite := func(rel, content string) {
		b.Helper()
		full := filepath.Join(repoDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	mustWrite("scripts/canonical_l2_taxonomy.json", `{"schema_version":1,"areas":{"Algebra":{}}}`)
	mustWrite("PaperLib/Algebra/Lie/Bialgebra.lean", `module
namespace PaperLib.Algebra.Lie
structure LieBialgebra (R L : Type*) where
  cobracket : L → L
end PaperLib.Algebra.Lie
`)
	workDir := filepath.Join(b.TempDir(), "workdb")
	outDir := filepath.Join(b.TempDir(), "releaseout")
	m, err := searchdb.BuildIndex(searchdb.BuildOptions{
		RepoDir:   repoDir,
		WorkDir:   workDir,
		CommitSHA: "benchcommit123456",
		Workers:   2,
	})
	if err != nil {
		b.Fatalf("BuildIndex: %v", err)
	}
	if _, err := searchdb.PackDir(workDir, outDir, m, searchdb.DefaultMaxPackMB); err != nil {
		b.Fatalf("PackDir: %v", err)
	}

	const mountPrefix = "/release/"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimPrefix(r.URL.Path, mountPrefix)
		http.ServeFile(w, r, filepath.Join(outDir, filepath.FromSlash(rel)))
	}))
	defer srv.Close()

	sr, err := OpenSessionReader(context.Background(), OpenOptions{
		ManifestURL: srv.URL + mountPrefix + "manifest.json",
		CacheDir:    filepath.Join(b.TempDir(), "cache"),
		Transport:   srv.Client().Transport,
	})
	if err != nil {
		b.Fatalf("OpenSessionReader: %v", err)
	}
	defer func() { _ = sr.Close() }()

	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := sr.Read(ctx, func(eng *searchdb.Engine) error {
			_ = eng.Stats()
			return nil
		}); err != nil {
			b.Fatalf("Read: %v", err)
		}
	}
	b.StopTimer()
	sr.mu.Lock()
	rebuilds := sr.rebuilds
	sr.mu.Unlock()
	if rebuilds != 1 {
		b.Fatalf("expected exactly 1 engine build during warm benchmark, got %d", rebuilds)
	}
}
