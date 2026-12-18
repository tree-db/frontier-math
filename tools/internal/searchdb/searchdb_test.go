package searchdb

import (
	"archive/tar"
	"compress/gzip"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/snissn/frontier-math/tools/internal/leanparse"
	"treedb.dev/engine/iterator"
	"treedb.dev/readonly"
)

func createSampleRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("scripts/canonical_l2_taxonomy.json", `{
  "schema_version": 1,
  "areas": {"Algebra": {}, "Topology": {}},
  "legacy_l2_redirects": {
    "Topology/BMetricSpace": {"target": "Topology/MetricSpace", "reason": "test"}
  }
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

private theorem secret_helper : True := trivial

end PaperLib.Algebra.Lie
`)

	mustWrite("PaperLib/Topology/BMetricSpace/Complete.lean", `module
namespace PaperLib.Topology.MetricSpace

/-- A complete metric space carrier. -/
class CompleteSpace (X : Type*) where
  complete : True

/-- Banach fixed point theorem. -/
lemma banach_fixed_point (X : Type*) : True := trivial

end PaperLib.Topology.MetricSpace
`)

	mustWrite("annotations/PaperLib/Algebra/Lie/Bialgebra.jsonl",
		`{"relation":"exactMatch","object":[{"location":{"module":"PaperLib.Algebra.Lie.Bialgebra","declaration":"Algebra.Lie.LieBialgebra"}}],"subject":[{"uri":"https://doi.org/10.1007/drinfeld","citation":{"title":"Quantum Groups and Lie Bialgebras","author":[{"family":"Drinfeld","given":"V."}],"issued":{"date-parts":[[1987]]},"DOI":"10.1007/drinfeld"}}]}
`)
	return repo
}

func TestEndToEnd_BuildPackUnpackReopenSearchAndFacets(t *testing.T) {
	repo := createSampleRepo(t)
	workDir := filepath.Join(t.TempDir(), "work")
	outDir := filepath.Join(t.TempDir(), "out")

	manifest, err := BuildIndex(BuildOptions{
		RepoDir:   repo,
		WorkDir:   workDir,
		CommitSHA: "deadbeef",
		Workers:   2,
	})
	if err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}
	if manifest.TotalFiles != 2 {
		t.Fatalf("expected 2 files, got %d", manifest.TotalFiles)
	}
	if manifest.TotalDecls != 5 {
		t.Fatalf("expected 5 public decls, got %d", manifest.TotalDecls)
	}
	if manifest.MegatheoremCount != 1 {
		t.Fatalf("expected 1 megatheorem, got %d", manifest.MegatheoremCount)
	}
	if manifest.AnnotatedCount != 1 {
		t.Fatalf("expected 1 annotated decl, got %d", manifest.AnnotatedCount)
	}

	packedManifest, err := PackDir(workDir, outDir, manifest, DefaultMaxPackMB)
	if err != nil {
		t.Fatalf("PackDir: %v", err)
	}
	if packedManifest.PackBytes <= 0 || packedManifest.PackSHA256 == "" {
		t.Fatalf("expected non-empty pack metadata: %+v", packedManifest)
	}
	for _, fn := range []string{DefaultPackFileName, "manifest.json", "SHA256SUMS"} {
		if _, err := os.Stat(filepath.Join(outDir, fn)); err != nil {
			t.Fatalf("expected output artifact %s: %v", fn, err)
		}
	}

	unpackDir := filepath.Join(t.TempDir(), "unpacked")
	packPath := filepath.Join(outDir, DefaultPackFileName)
	if err := UnpackTarGz(packPath, unpackDir, DefaultMaxPackMB); err != nil {
		t.Fatalf("UnpackTarGz: %v", err)
	}

	eng, err := OpenEngine(unpackDir)
	if err != nil {
		t.Fatalf("OpenEngine (ReadOnly): %v", err)
	}
	defer func() { _ = eng.Close() }()

	// Stats check.
	stats := eng.Stats()
	if stats.Manifest.TotalDecls != 5 {
		t.Fatalf("stats TotalDecls=%d, want 5", stats.Manifest.TotalDecls)
	}

	// Empty query (browse mode) with live facets.
	browse, err := eng.Search(SearchQuery{Limit: 10})
	if err != nil {
		t.Fatalf("browse Search: %v", err)
	}
	if browse.Total != 5 || len(browse.Hits) != 5 {
		t.Fatalf("browse expected 5 hits, got total=%d hits=%d", browse.Total, len(browse.Hits))
	}
	if browse.Facets.Megatheorems != 1 || browse.Facets.Carriers != 2 {
		t.Fatalf("unexpected browse facets: %+v", browse.Facets)
	}

	// Exact + citation search.
	res, err := eng.Search(SearchQuery{Q: "drinfeld"})
	if err != nil {
		t.Fatalf("search drinfeld: %v", err)
	}
	if res.Total < 1 {
		t.Fatalf("expected drinfeld hits, got 0")
	}

	// Identifier containing indexed stopwords (`of`) must match cleanly.
	stopRes, err := eng.Search(SearchQuery{Q: "isCoboundary_of_isKilling"})
	if err != nil {
		t.Fatalf("search isCoboundary_of_isKilling: %v", err)
	}
	if stopRes.Total != 1 || stopRes.Hits[0].Short != "isCoboundary_of_isKilling" {
		t.Fatalf("expected isCoboundary_of_isKilling hit, got %+v", stopRes)
	}

	// Prefix search for as-you-type responsiveness.
	pref, err := eng.Search(SearchQuery{Q: "bialg"})
	if err != nil {
		t.Fatalf("prefix search bialg: %v", err)
	}
	if pref.Total < 1 || pref.Hits[0].Short != "LieBialgebra" {
		t.Fatalf("expected LieBialgebra on prefix 'bialg', got %+v", pref.Hits)
	}
	if len(pref.Hits[0].Refs) != 1 || pref.Hits[0].Refs[0].Authors != "Drinfeld" {
		t.Fatalf("expected citation attached to LieBialgebra, got %+v", pref.Hits[0].Refs)
	}

	// Faceted filters: megaOnly, carriersOnly, area.
	megaRes, err := eng.Search(SearchQuery{MegaOnly: true})
	if err != nil {
		t.Fatalf("megaOnly search: %v", err)
	}
	if megaRes.Total != 1 || megaRes.Hits[0].Short != "kac_roan_wakimoto_minimal_qhr" {
		t.Fatalf("unexpected megaOnly result: %+v", megaRes)
	}

	carrierRes, err := eng.Search(SearchQuery{CarriersOnly: true, Area: "Topology"})
	if err != nil {
		t.Fatalf("carriers+area search: %v", err)
	}
	if carrierRes.Total != 1 || carrierRes.Hits[0].Short != "CompleteSpace" || carrierRes.Hits[0].Subarea != "MetricSpace" {
		t.Fatalf("unexpected topology carrier result (taxonomy redirect should apply): %+v", carrierRes.Hits)
	}

	// Module lookup.
	modRes, err := eng.Module("PaperLib.Algebra.Lie.Bialgebra")
	if err != nil {
		t.Fatalf("Module: %v", err)
	}
	if len(modRes.Decls) != 3 || modRes.File != "PaperLib/Algebra/Lie/Bialgebra.lean" {
		t.Fatalf("unexpected module result: %+v", modRes)
	}
}

func TestUnpackTarGz_RejectsPathTraversalAndCorruptArchive(t *testing.T) {
	// 1. Corrupt gzip.
	corruptPath := filepath.Join(t.TempDir(), "corrupt.tar.gz")
	if err := os.WriteFile(corruptPath, []byte("not-a-gzip"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := UnpackTarGz(corruptPath, filepath.Join(t.TempDir(), "d1"), 95); err == nil {
		t.Fatal("expected error for corrupt gzip")
	}

	// 2. Path traversal entry.
	travPath := filepath.Join(t.TempDir(), "traversal.tar.gz")
	f, err := os.Create(travPath)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	body := []byte("evil")
	if err := tw.WriteHeader(&tar.Header{
		Name:     "../escape.txt",
		Mode:     0o644,
		Size:     int64(len(body)),
		Typeflag: tar.TypeReg,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gz.Close()
	_ = f.Close()

	if err := UnpackTarGz(travPath, filepath.Join(t.TempDir(), "d2"), 95); err == nil {
		t.Fatal("expected error for path traversal tar entry")
	}

	// 3. Symlink entry.
	symPath := filepath.Join(t.TempDir(), "symlink.tar.gz")
	f2, err := os.Create(symPath)
	if err != nil {
		t.Fatal(err)
	}
	gz2 := gzip.NewWriter(f2)
	tw2 := tar.NewWriter(gz2)
	if err := tw2.WriteHeader(&tar.Header{
		Name:     "link",
		Linkname: "/etc/passwd",
		Typeflag: tar.TypeSymlink,
	}); err != nil {
		t.Fatal(err)
	}
	_ = tw2.Close()
	_ = gz2.Close()
	_ = f2.Close()

	if err := UnpackTarGz(symPath, filepath.Join(t.TempDir(), "d3"), 95); err == nil {
		t.Fatal("expected error for symlink tar entry")
	}
}

func TestPackDir_EnforcesBudget(t *testing.T) {
	work := t.TempDir()
	// Create a 2 MiB incompressible file to exceed a 1 MiB budget.
	data := make([]byte, 2<<20)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "payload.bin"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := PackDir(work, filepath.Join(t.TempDir(), "out"), &Manifest{SchemaVersion: SchemaVersion}, 1)
	if err == nil {
		t.Fatal("expected PackDir to fail when pack exceeds maxPackMB")
	}
}

func TestBlockPackingAndModuleRefHydration(t *testing.T) {
	repo := t.TempDir()
	var sb strings.Builder
	sb.WriteString("module\nnamespace PaperLib.Statistics.Survey\n")
	for i := 1; i <= 130; i++ {
		fmt.Fprintf(&sb, "theorem thm_%03d (x : Nat) : x = x := rfl\n", i)
	}
	sb.WriteString("end PaperLib.Statistics.Survey\n")

	leanPath := filepath.Join(repo, "PaperLib", "Statistics", "Survey", "Horvitz.lean")
	if err := os.MkdirAll(filepath.Dir(leanPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(leanPath, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	annPath := filepath.Join(repo, "annotations", "PaperLib", "Statistics", "Survey", "Horvitz.jsonl")
	if err := os.MkdirAll(filepath.Dir(annPath), 0o755); err != nil {
		t.Fatal(err)
	}
	jsonl := `{"relation":"relatedMatch","object":[{"location":{"module":"PaperLib.Statistics.Survey.Horvitz"}}],"subject":[{"uri":"https://doi.org/10.2307/ht","citation":{"title":"A Generalization of Sampling Without Replacement","author":[{"family":"Horvitz"},{"family":"Thompson"}],"issued":{"date-parts":[[1952]]},"DOI":"10.2307/ht"}}]}
`
	if err := os.WriteFile(annPath, []byte(jsonl), 0o644); err != nil {
		t.Fatal(err)
	}

	workDir := filepath.Join(t.TempDir(), "work")
	manifest, err := BuildIndex(BuildOptions{RepoDir: repo, WorkDir: workDir, Workers: 1})
	if err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}
	if manifest.TotalDecls != 130 || manifest.AnnotatedCount != 130 {
		t.Fatalf("expected 130 decls / 130 annotated, got %+v", manifest)
	}

	eng, err := OpenEngine(workDir)
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer func() { _ = eng.Close() }()

	// Verify searching module-level citation author finds results and lazily attaches modrefs.
	res, err := eng.Search(SearchQuery{Q: "horvitz thompson", Limit: 10})
	if err != nil {
		t.Fatalf("search horvitz thompson: %v", err)
	}
	if res.Total == 0 || len(res.Hits) == 0 {
		t.Fatalf("expected hits for module-level citation author, got %+v", res)
	}
	if len(res.Hits[0].Refs) != 1 || res.Hits[0].Refs[0].Authors != "Horvitz, Thompson" {
		t.Fatalf("expected lazily merged modrefs on search hit, got %+v", res.Hits[0].Refs)
	}

	// Verify pagination across the 3rd 64-decl block (ids 129..130).
	page3, err := eng.Search(SearchQuery{Offset: 128, Limit: 10})
	if err != nil {
		t.Fatalf("browse page 3: %v", err)
	}
	if len(page3.Hits) != 2 || page3.Hits[0].ID != 129 || page3.Hits[1].ID != 130 {
		t.Fatalf("expected IDs 129..130 from 3rd dblk, got %+v", page3.Hits)
	}
	if len(page3.Hits[1].Refs) != 1 || page3.Hits[1].Refs[0].Year != 1952 {
		t.Fatalf("expected modrefs on 3rd-block hit, got %+v", page3.Hits[1].Refs)
	}

	// Verify Module() returns all 130 decls with modrefs hydrated.
	mod, err := eng.Module("PaperLib.Statistics.Survey.Horvitz")
	if err != nil {
		t.Fatalf("Module: %v", err)
	}
	if len(mod.Decls) != 130 || len(mod.Decls[129].Refs) != 1 {
		t.Fatalf("expected 130 module decls with modrefs, got len=%d refs=%+v", len(mod.Decls), mod.Decls[len(mod.Decls)-1].Refs)
	}
}

type countingReaderAt struct {
	f     *os.File
	calls *atomic.Int64
	bytes *atomic.Int64
}

func (c *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.f.ReadAt(p, off)
	c.calls.Add(1)
	c.bytes.Add(int64(n))
	return n, err
}

func (c *countingReaderAt) Close() error {
	return c.f.Close()
}

func TestRemoteValueLogLazyOpenAndSearch(t *testing.T) {
	repo := createSampleRepo(t)
	workDir := filepath.Join(t.TempDir(), "work")
	outDir := filepath.Join(t.TempDir(), "out")

	manifest, err := BuildIndex(BuildOptions{
		RepoDir:   repo,
		WorkDir:   workDir,
		CommitSHA: "cafebabe",
		Workers:   2,
	})
	if err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}

	packed, err := PackDir(workDir, outDir, manifest, DefaultMaxPackMB)
	if err != nil {
		t.Fatalf("PackDir: %v", err)
	}
	if packed.MetaFile != DefaultMetaFileName || packed.MetaBytes <= 0 || packed.MetaSHA256 == "" {
		t.Fatalf("expected valid meta pack metadata, got %+v", packed)
	}
	if packed.BlockSize != DefaultRangeBlockSize {
		t.Fatalf("expected BlockSize=%d, got %d", DefaultRangeBlockSize, packed.BlockSize)
	}
	if len(packed.RemoteSegments) == 0 {
		t.Fatalf("expected len(RemoteSegments) > 0, got 0")
	}
	metaPackPath := filepath.Join(outDir, DefaultMetaFileName)
	if _, err := os.Stat(metaPackPath); err != nil {
		t.Fatalf("expected %s to exist: %v", DefaultMetaFileName, err)
	}

	var totalSegBytes int64
	for _, seg := range packed.RemoteSegments {
		if seg.Size <= 0 || seg.Blocks <= 0 || seg.SHA256 == "" {
			t.Fatalf("invalid remote segment metadata: %+v", seg)
		}
		if seg.URL != "./release/segments/"+seg.Path {
			t.Fatalf("unexpected remote segment URL %q for path %q", seg.URL, seg.Path)
		}
		segDiskPath := filepath.Join(outDir, "segments", filepath.FromSlash(seg.Path))
		st, err := os.Stat(segDiskPath)
		if err != nil {
			t.Fatalf("expected segment file %s: %v", segDiskPath, err)
		}
		if st.Size() != seg.Size {
			t.Fatalf("segment %s size mismatch: stat=%d manifest=%d", seg.Path, st.Size(), seg.Size)
		}
		totalSegBytes += seg.Size
	}
	t.Logf("pack_bytes=%d meta_bytes=%d remote_segments=%d total_segment_bytes=%d",
		packed.PackBytes, packed.MetaBytes, len(packed.RemoteSegments), totalSegBytes)

	// Unpack ONLY formal-papers-meta.tar.gz and assert 0 .log files exist on disk.
	metaUnpackDir := filepath.Join(t.TempDir(), "meta_unpacked")
	if err := UnpackTarGz(metaPackPath, metaUnpackDir, DefaultMaxPackMB); err != nil {
		t.Fatalf("UnpackTarGz(meta): %v", err)
	}
	var foundLogs []string
	if err := filepath.WalkDir(metaUnpackDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".log") {
			foundLogs = append(foundLogs, path)
		}
		return nil
	}); err != nil {
		t.Fatalf("walk metaUnpackDir: %v", err)
	}
	if len(foundLogs) != 0 {
		t.Fatalf("expected 0 .log files in meta unpack dir, found: %v", foundLogs)
	}

	// Unpack full pack for baseline parity comparison.
	fullUnpackDir := filepath.Join(t.TempDir(), "full_unpacked")
	if err := UnpackTarGz(filepath.Join(outDir, DefaultPackFileName), fullUnpackDir, DefaultMaxPackMB); err != nil {
		t.Fatalf("UnpackTarGz(full): %v", err)
	}
	fullEng, err := OpenEngine(fullUnpackDir)
	if err != nil {
		t.Fatalf("OpenEngine(full): %v", err)
	}
	defer func() { _ = fullEng.Close() }()

	// Open meta-only dir with counting io.ReaderAt remote segments.
	var readCalls atomic.Int64
	var readBytes atomic.Int64
	remoteSegs := make([]readonly.RemoteSegment, 0, len(packed.RemoteSegments))
	for _, seg := range packed.RemoteSegments {
		segDiskPath := filepath.Join(outDir, "segments", filepath.FromSlash(seg.Path))
		f, err := os.Open(segDiskPath)
		if err != nil {
			t.Fatalf("open remote segment %s: %v", segDiskPath, err)
		}
		r := &countingReaderAt{f: f, calls: &readCalls, bytes: &readBytes}
		var _ io.ReaderAt = r
		var _ io.Closer = r
		remoteSegs = append(remoteSegs, readonly.RemoteSegment{
			Path:   seg.Path,
			Size:   seg.Size,
			Reader: r,
			Closer: r,
		})
	}

	remoteEng, err := OpenEngineReadOnlyRemote(metaUnpackDir, remoteSegs)
	if err != nil {
		t.Fatalf("OpenEngineReadOnlyRemote: %v", err)
	}
	defer func() { _ = remoteEng.Close() }()

	if !reflect.DeepEqual(remoteEng.Stats(), fullEng.Stats()) {
		t.Fatalf("Stats mismatch:\nremote=%+v\nfull=%+v", remoteEng.Stats(), fullEng.Stats())
	}

	queries := []SearchQuery{
		{Limit: 10},
		{Q: "drinfeld"},
		{Q: "isCoboundary_of_isKilling"},
		{Q: "bialg"},
		{MegaOnly: true},
		{CarriersOnly: true, Area: "Topology"},
	}
	for _, q := range queries {
		got, err := remoteEng.Search(q)
		if err != nil {
			t.Fatalf("remoteEng.Search(%+v): %v", q, err)
		}
		want, err := fullEng.Search(q)
		if err != nil {
			t.Fatalf("fullEng.Search(%+v): %v", q, err)
		}
		got.ElapsedMs = 0
		want.ElapsedMs = 0
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Search(%+v) parity mismatch:\nremote=%+v\nfull=%+v", q, got, want)
		}
	}

	gotMod, err := remoteEng.Module("PaperLib.Algebra.Lie.Bialgebra")
	if err != nil {
		t.Fatalf("remoteEng.Module: %v", err)
	}
	wantMod, err := fullEng.Module("PaperLib.Algebra.Lie.Bialgebra")
	if err != nil {
		t.Fatalf("fullEng.Module: %v", err)
	}
	if !reflect.DeepEqual(gotMod, wantMod) {
		t.Fatalf("Module parity mismatch:\nremote=%+v\nfull=%+v", gotMod, wantMod)
	}

	if readCalls.Load() == 0 || readBytes.Load() == 0 {
		t.Fatalf("expected lazy remote ReadAt calls > 0, got calls=%d bytes=%d", readCalls.Load(), readBytes.Load())
	}
	t.Logf("lazy remote ReadAt calls=%d bytes=%d", readCalls.Load(), readBytes.Load())
}

func TestAtlasAreaPapersAndRandomMega(t *testing.T) {
	repo := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("scripts/canonical_l2_taxonomy.json", `{
  "schema_version": 1,
  "areas": {
    "Algebra": {"description": "Lie algebras, quantum groups, and commutative rings."},
    "Topology": {"description": "Metric and general topological spaces."}
  },
  "legacy_l2_redirects": {
    "Topology/BMetricSpace": {"target": "Topology/MetricSpace", "reason": "test"}
  }
}`)

	mustWrite("PaperLib/Algebra/Lie/Bialgebra.lean", `module
namespace PaperLib.Algebra.Lie

/-- Drinfeld's coboundary criterion for semisimple Lie algebras. -/
theorem isCoboundary_of_isKilling (R L : Type*) : True := trivial

/-- A Lie bialgebra structure over a commutative ring. -/
structure LieBialgebra (R L : Type*) where
  cobracket : L → L

/-- Helper definition for the Lie bracket. -/
def lieBracketHelper (x : Nat) : Nat := x

/-- Kac-Roan-Wakimoto minimal quantum Hamiltonian reduction. -/
megatheorem kac_roan_wakimoto_minimal_qhr (x : Nat) : x = x

end PaperLib.Algebra.Lie
`)

	mustWrite("PaperLib/Algebra/Ring/Noetherian.lean", `module
namespace PaperLib.Algebra.Ring

/-- Hilbert basis theorem for polynomial rings. -/
megatheorem hilbert_basis_thm (x : Nat) : x = x

/-- A Noetherian ring predicate. -/
class IsNoetherian (R : Type*) where
  acc : True

end PaperLib.Algebra.Ring
`)

	mustWrite("PaperLib/Topology/BMetricSpace/Complete.lean", `module
namespace PaperLib.Topology.MetricSpace

/-- A complete metric space carrier. -/
class CompleteSpace (X : Type*) where
  complete : True

/-- Banach fixed point theorem. -/
lemma banach_fixed_point (X : Type*) : True := trivial

end PaperLib.Topology.MetricSpace
`)

	// Module-level citation on Bialgebra.lean so theorem, structure, def, and megatheorem all link to Drinfeld (1987).
	mustWrite("annotations/PaperLib/Algebra/Lie/Bialgebra.jsonl",
		`{"relation":"exactMatch","object":[{"location":{"module":"PaperLib.Algebra.Lie.Bialgebra"}}],"subject":[{"uri":"https://doi.org/10.1007/drinfeld","citation":{"title":"Quantum Groups and Lie Bialgebras","author":[{"family":"Drinfeld","given":"V."}],"issued":{"date-parts":[[1987]]},"DOI":"10.1007/drinfeld"}}]}
`)
	// Module-level citation on Noetherian.lean.
	mustWrite("annotations/PaperLib/Algebra/Ring/Noetherian.jsonl",
		`{"relation":"exactMatch","object":[{"location":{"module":"PaperLib.Algebra.Ring.Noetherian"}}],"subject":[{"uri":"https://doi.org/10.1007/hilbert","citation":{"title":"Ueber die Theorie der algebraischen Formen","author":[{"family":"Hilbert","given":"D."}],"issued":{"date-parts":[[1890]]},"DOI":"10.1007/hilbert"}}]}
`)

	workDir := filepath.Join(t.TempDir(), "work")
	outDir := filepath.Join(t.TempDir(), "out")
	manifest, err := BuildIndex(BuildOptions{
		RepoDir:   repo,
		WorkDir:   workDir,
		CommitSHA: "atlas123",
		Workers:   2,
	})
	if err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}
	packed, err := PackDir(workDir, outDir, manifest, DefaultMaxPackMB)
	if err != nil {
		t.Fatalf("PackDir: %v", err)
	}

	// Open local engine.
	fullUnpackDir := filepath.Join(t.TempDir(), "full_unpacked")
	if err := UnpackTarGz(filepath.Join(outDir, DefaultPackFileName), fullUnpackDir, DefaultMaxPackMB); err != nil {
		t.Fatalf("UnpackTarGz(full): %v", err)
	}
	localEng, err := OpenEngine(fullUnpackDir)
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer func() { _ = localEng.Close() }()

	// Open remote lazy-range engine.
	metaUnpackDir := filepath.Join(t.TempDir(), "meta_unpacked")
	if err := UnpackTarGz(filepath.Join(outDir, DefaultMetaFileName), metaUnpackDir, DefaultMaxPackMB); err != nil {
		t.Fatalf("UnpackTarGz(meta): %v", err)
	}
	var readCalls, readBytes atomic.Int64
	remoteSegs := make([]readonly.RemoteSegment, 0, len(packed.RemoteSegments))
	for _, seg := range packed.RemoteSegments {
		segDiskPath := filepath.Join(outDir, "segments", filepath.FromSlash(seg.Path))
		f, err := os.Open(segDiskPath)
		if err != nil {
			t.Fatalf("open remote segment: %v", err)
		}
		r := &countingReaderAt{f: f, calls: &readCalls, bytes: &readBytes}
		remoteSegs = append(remoteSegs, readonly.RemoteSegment{
			Path:   seg.Path,
			Size:   seg.Size,
			Reader: r,
			Closer: r,
		})
	}
	remoteEng, err := OpenEngineReadOnlyRemote(metaUnpackDir, remoteSegs)
	if err != nil {
		t.Fatalf("OpenEngineReadOnlyRemote: %v", err)
	}
	defer func() { _ = remoteEng.Close() }()

	verify := func(label string, eng *Engine) (*AtlasData, *AreaDetailResult, *AreaDetailResult, *AreaDetailResult, *PaperDetailResult, *RandomMegaResult, SearchResult) {
		t.Helper()

		atlas, err := eng.Atlas()
		if err != nil {
			t.Fatalf("%s Atlas: %v", label, err)
		}
		if len(atlas.Areas) != 2 {
			t.Fatalf("%s expected 2 atlas areas, got %d", label, len(atlas.Areas))
		}
		alg := atlas.Areas[0]
		if alg.Name != "Algebra" || alg.Description != "Lie algebras, quantum groups, and commutative rings." {
			t.Fatalf("%s unexpected Algebra atlas entry: %+v", label, alg)
		}
		if alg.Files != 2 || alg.Decls != 6 || alg.Megatheorems != 2 || alg.Papers != 2 {
			t.Fatalf("%s unexpected Algebra counts: %+v", label, alg)
		}
		if len(alg.Subareas) != 2 || alg.Subareas[0].Name != "Lie" || alg.Subareas[0].Decls != 4 || alg.Subareas[0].Megatheorems != 1 || alg.Subareas[0].Papers != 1 {
			t.Fatalf("%s unexpected Algebra subareas: %+v", label, alg.Subareas)
		}
		if len(atlas.Featured) != 2 {
			t.Fatalf("%s expected 2 featured megatheorems, got %d", label, len(atlas.Featured))
		}
		if len(atlas.Featured[0].Refs) == 0 || atlas.Featured[0].Refs[0].PaperID == "" {
			t.Fatalf("%s expected PaperID on featured ref: %+v", label, atlas.Featured[0].Refs)
		}

		// AreaDetail for Algebra (all subareas).
		algDetail, err := eng.AreaDetail("Algebra", "")
		if err != nil {
			t.Fatalf("%s AreaDetail(Algebra): %v", label, err)
		}
		if len(algDetail.Papers) != 2 {
			t.Fatalf("%s expected 2 Algebra papers, got %d", label, len(algDetail.Papers))
		}
		if algDetail.Papers[0].Authors != "Drinfeld" || algDetail.Papers[0].Decls != 4 || algDetail.Papers[0].Megatheorems != 1 {
			t.Fatalf("%s expected Drinfeld ranked first in Algebra papers, got %+v", label, algDetail.Papers)
		}
		if len(algDetail.Landmarks) != 2 {
			t.Fatalf("%s expected 2 Algebra landmark megatheorems, got %d", label, len(algDetail.Landmarks))
		}
		if len(algDetail.Landmarks[0].Refs) == 0 || algDetail.Landmarks[0].Refs[0].PaperID == "" {
			t.Fatalf("%s expected hydrated modrefs with PaperID on landmark: %+v", label, algDetail.Landmarks[0])
		}

		// AreaDetail for Algebra/Lie subarea filter.
		lieDetail, err := eng.AreaDetail("Algebra", "Lie")
		if err != nil {
			t.Fatalf("%s AreaDetail(Algebra, Lie): %v", label, err)
		}
		if len(lieDetail.Papers) != 1 || lieDetail.Papers[0].Authors != "Drinfeld" {
			t.Fatalf("%s expected 1 Drinfeld paper for Algebra/Lie, got %+v", label, lieDetail.Papers)
		}
		if len(lieDetail.Landmarks) != 1 || lieDetail.Landmarks[0].Short != "kac_roan_wakimoto_minimal_qhr" {
			t.Fatalf("%s expected 1 Lie megatheorem landmark, got %+v", label, lieDetail.Landmarks)
		}

		// AreaDetail for Topology (0 megatheorems -> falls back to carriers).
		topoDetail, err := eng.AreaDetail("Topology", "")
		if err != nil {
			t.Fatalf("%s AreaDetail(Topology): %v", label, err)
		}
		if len(topoDetail.Landmarks) != 1 || topoDetail.Landmarks[0].Short != "CompleteSpace" {
			t.Fatalf("%s expected carrier fallback for Topology landmarks, got %+v", label, topoDetail.Landmarks)
		}

		// PaperDetail for Drinfeld paper (sorted: megatheorem -> structure -> def -> theorem).
		drinfeldID := algDetail.Papers[0].ID
		paperDetail, err := eng.PaperDetail(drinfeldID, 20)
		if err != nil {
			t.Fatalf("%s PaperDetail(%s): %v", label, drinfeldID, err)
		}
		if paperDetail.Total != 4 || len(paperDetail.Decls) != 4 {
			t.Fatalf("%s expected 4 decls for Drinfeld paper, got total=%d len=%d", label, paperDetail.Total, len(paperDetail.Decls))
		}
		wantOrder := []string{
			"kac_roan_wakimoto_minimal_qhr",
			"LieBialgebra",
			"lieBracketHelper",
			"isCoboundary_of_isKilling",
		}
		for i, wantShort := range wantOrder {
			if paperDetail.Decls[i].Short != wantShort {
				t.Fatalf("%s PaperDetail decl[%d]=%q, want %q (full order: %+v)", label, i, paperDetail.Decls[i].Short, wantShort, paperDetail.Decls)
			}
		}

		// RandomMega deterministic pick with modrefs merged.
		rnd, err := eng.RandomMega("", 42)
		if err != nil {
			t.Fatalf("%s RandomMega: %v", label, err)
		}
		if rnd.TotalMegas != 2 || rnd.Decl == nil || !rnd.Decl.Mega {
			t.Fatalf("%s unexpected RandomMega result: %+v", label, rnd)
		}
		if len(rnd.Decl.Refs) == 0 || rnd.Decl.Refs[0].PaperID == "" {
			t.Fatalf("%s expected modrefs with PaperID on RandomMega decl: %+v", label, rnd.Decl)
		}

		// Search with Subarea filter.
		subSearch, err := eng.Search(SearchQuery{Area: "Algebra", Subarea: "Ring", Limit: 10})
		if err != nil {
			t.Fatalf("%s Search(Area=Algebra, Subarea=Ring): %v", label, err)
		}
		if subSearch.Total != 2 || len(subSearch.Hits) != 2 {
			t.Fatalf("%s expected 2 hits in Algebra/Ring, got total=%d hits=%d", label, subSearch.Total, len(subSearch.Hits))
		}
		for _, h := range subSearch.Hits {
			if h.Subarea != "Ring" {
				t.Fatalf("%s expected Subarea=Ring, got %+v", label, h)
			}
		}

		return atlas, algDetail, lieDetail, topoDetail, paperDetail, rnd, subSearch
	}

	lAtlas, lAlg, lLie, lTopo, lPaper, lRnd, lSub := verify("local", localEng)
	rAtlas, rAlg, rLie, rTopo, rPaper, rRnd, rSub := verify("remote", remoteEng)

	if !reflect.DeepEqual(lAtlas, rAtlas) {
		t.Fatalf("Atlas parity mismatch:\nlocal=%+v\nremote=%+v", lAtlas, rAtlas)
	}
	lAlg.ElapsedMS, rAlg.ElapsedMS = 0, 0
	if !reflect.DeepEqual(lAlg, rAlg) {
		t.Fatalf("AreaDetail(Algebra) parity mismatch:\nlocal=%+v\nremote=%+v", lAlg, rAlg)
	}
	lLie.ElapsedMS, rLie.ElapsedMS = 0, 0
	if !reflect.DeepEqual(lLie, rLie) {
		t.Fatalf("AreaDetail(Algebra, Lie) parity mismatch:\nlocal=%+v\nremote=%+v", lLie, rLie)
	}
	lTopo.ElapsedMS, rTopo.ElapsedMS = 0, 0
	if !reflect.DeepEqual(lTopo, rTopo) {
		t.Fatalf("AreaDetail(Topology) parity mismatch:\nlocal=%+v\nremote=%+v", lTopo, rTopo)
	}
	lPaper.ElapsedMS, rPaper.ElapsedMS = 0, 0
	if !reflect.DeepEqual(lPaper, rPaper) {
		t.Fatalf("PaperDetail parity mismatch:\nlocal=%+v\nremote=%+v", lPaper, rPaper)
	}
	lRnd.ElapsedMS, rRnd.ElapsedMS = 0, 0
	if !reflect.DeepEqual(lRnd, rRnd) {
		t.Fatalf("RandomMega parity mismatch:\nlocal=%+v\nremote=%+v", lRnd, rRnd)
	}
	lSub.ElapsedMs, rSub.ElapsedMs = 0, 0
	if !reflect.DeepEqual(lSub, rSub) {
		t.Fatalf("Search(Subarea) parity mismatch:\nlocal=%+v\nremote=%+v", lSub, rSub)
	}
}

func TestPaperProofGraphAndDeclDetail(t *testing.T) {
	repo := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(repo, filepath.FromSlash(rel))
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

	// Paper A (multi-hop proof-body chain, zero helper names in sig/doc) + same-module collision test.
	mustWrite("PaperLib/Algebra/Lie/ChainA.lean", `module
namespace PaperLib.Algebra.Lie.A

/-- Foundational identity. -/
lemma base_lemma (n : Nat) : n = n := by
  exact rfl

/-- Auxiliary step in module A. -/
lemma local_aux (n : Nat) : n = n := by
  exact base_lemma n

/-- Intermediate step. -/
lemma mid_lemma (n : Nat) : n = n := by
  have h1 := base_lemma n
  have h2 := local_aux n
  exact h1

/-- Main result of the paper. -/
megatheorem main_theorem (n : Nat) : n = n := by
  have h := mid_lemma n
  exact h

end PaperLib.Algebra.Lie.A
`)

	mustWrite("PaperLib/Algebra/Lie/ChainB.lean", `module
namespace PaperLib.Algebra.Lie.B

/-- Auxiliary step in module B with same short name as module A. -/
lemma local_aux (n : Nat) : n = n := by
  exact rfl

/-- Uses same-module local_aux (short) and module A base_lemma (qualified). -/
theorem cross_module_thm (n : Nat) : n = n := by
  have h1 := local_aux n
  have h2 := PaperLib.Algebra.Lie.A.base_lemma n
  exact h1

end PaperLib.Algebra.Lie.B
`)

	// Paper B: declarations with zero intra-paper dependencies -> paper_graph must be omitted.
	mustWrite("PaperLib/Topology/Metric/Isolated.lean", `module
namespace PaperLib.Topology.Metric

/-- Standalone result one. -/
theorem isolated_one (n : Nat) : n = n := rfl

/-- Standalone result two. -/
theorem isolated_two (n : Nat) : n = n := rfl

end PaperLib.Topology.Metric
`)

	mustWrite("annotations/PaperLib/Algebra/Lie/ChainA.jsonl",
		`{"relation":"exactMatch","object":[{"location":{"module":"PaperLib.Algebra.Lie.ChainA"}}],"subject":[{"uri":"https://doi.org/10.1000/chain","citation":{"title":"Multi-Hop Proof Chains","author":[{"family":"Noether","given":"E."}],"issued":{"date-parts":[[1921]]},"DOI":"10.1000/chain"}}]}
`)
	mustWrite("annotations/PaperLib/Algebra/Lie/ChainB.jsonl",
		`{"relation":"exactMatch","object":[{"location":{"module":"PaperLib.Algebra.Lie.ChainB"}}],"subject":[{"uri":"https://doi.org/10.1000/chain","citation":{"title":"Multi-Hop Proof Chains","author":[{"family":"Noether","given":"E."}],"issued":{"date-parts":[[1921]]},"DOI":"10.1000/chain"}}]}
`)
	mustWrite("annotations/PaperLib/Topology/Metric/Isolated.jsonl",
		`{"relation":"exactMatch","object":[{"location":{"module":"PaperLib.Topology.Metric.Isolated"}}],"subject":[{"uri":"https://doi.org/10.1000/isolated","citation":{"title":"Isolated Theorems","author":[{"family":"Hausdorff","given":"F."}],"issued":{"date-parts":[[1914]]},"DOI":"10.1000/isolated"}}]}
`)

	workDir := filepath.Join(t.TempDir(), "work")
	_, err := BuildIndex(BuildOptions{
		RepoDir:   repo,
		WorkDir:   workDir,
		CommitSHA: "graph123",
		Workers:   2,
	})
	if err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}

	eng, err := OpenEngine(workDir)
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer func() { _ = eng.Close() }()

	// Locate Paper A and Paper B IDs via AreaDetail.
	algDetail, err := eng.AreaDetail("Algebra", "")
	if err != nil || len(algDetail.Papers) != 1 {
		t.Fatalf("AreaDetail(Algebra): err=%v papers=%+v", err, algDetail)
	}
	chainPaperID := algDetail.Papers[0].ID

	topoDetail, err := eng.AreaDetail("Topology", "")
	if err != nil || len(topoDetail.Papers) != 1 {
		t.Fatalf("AreaDetail(Topology): err=%v papers=%+v", err, topoDetail)
	}
	isolatedPaperID := topoDetail.Papers[0].ID

	// 1. Verify Paper A has a real multi-hop PaperProofGraph.
	chainPaper, err := eng.PaperDetail(chainPaperID, 60)
	if err != nil {
		t.Fatalf("PaperDetail(chain): %v", err)
	}
	if chainPaper.Graph == nil {
		t.Fatalf("expected non-nil Graph for chain paper, got nil")
	}
	if chainPaper.Graph.TotalDecls != 6 {
		t.Fatalf("expected Graph.TotalDecls=6, got %d", chainPaper.Graph.TotalDecls)
	}

	idByName := make(map[string]uint32, len(chainPaper.Graph.Nodes))
	for _, n := range chainPaper.Graph.Nodes {
		idByName[n.Name] = n.ID
	}
	edgeSet := make(map[[2]uint32]bool, len(chainPaper.Graph.Edges))
	for _, e := range chainPaper.Graph.Edges {
		edgeSet[[2]uint32{e.From, e.To}] = true
	}

	wantEdges := [][2]string{
		{"PaperLib.Algebra.Lie.A.base_lemma", "PaperLib.Algebra.Lie.A.local_aux"},
		{"PaperLib.Algebra.Lie.A.base_lemma", "PaperLib.Algebra.Lie.A.mid_lemma"},
		{"PaperLib.Algebra.Lie.A.local_aux", "PaperLib.Algebra.Lie.A.mid_lemma"},
		{"PaperLib.Algebra.Lie.A.mid_lemma", "PaperLib.Algebra.Lie.A.main_theorem"},
		// Same-module preference on short-name collision: ChainB.cross_module_thm -> ChainB.local_aux (not ChainA.local_aux)
		{"PaperLib.Algebra.Lie.B.local_aux", "PaperLib.Algebra.Lie.B.cross_module_thm"},
		// Cross-module qualified ref: ChainB.cross_module_thm -> ChainA.base_lemma
		{"PaperLib.Algebra.Lie.A.base_lemma", "PaperLib.Algebra.Lie.B.cross_module_thm"},
	}
	for _, we := range wantEdges {
		fromID, okF := idByName[we[0]]
		toID, okT := idByName[we[1]]
		if !okF || !okT {
			t.Fatalf("missing node for edge %s -> %s (nodes: %+v)", we[0], we[1], chainPaper.Graph.Nodes)
		}
		if !edgeSet[[2]uint32{fromID, toID}] {
			t.Fatalf("expected edge %s (%d) -> %s (%d), got edges=%+v", we[0], fromID, we[1], toID, chainPaper.Graph.Edges)
		}
	}
	// Verify ChainA.local_aux did NOT falsely connect to ChainB.cross_module_thm.
	if edgeSet[[2]uint32{idByName["PaperLib.Algebra.Lie.A.local_aux"], idByName["PaperLib.Algebra.Lie.B.cross_module_thm"]}] {
		t.Fatalf("short-name collision should prefer same-module local_aux, got cross-module edge")
	}

	// 2. Verify Paper B (0 edges) omits paper_graph:<id> in TreeDB and returns Graph == nil.
	rawGraph, err := eng.db.Get(KeyPaperGraph(isolatedPaperID))
	if err != nil {
		t.Fatalf("db.Get(KeyPaperGraph(isolated)): %v", err)
	}
	if len(rawGraph) != 0 {
		t.Fatalf("expected paper_graph:%s to be omitted for 0-edge paper, got %d bytes", isolatedPaperID, len(rawGraph))
	}
	isoPaper, err := eng.PaperDetail(isolatedPaperID, 60)
	if err != nil {
		t.Fatalf("PaperDetail(isolated): %v", err)
	}
	if isoPaper.Graph != nil {
		t.Fatalf("expected nil Graph for 0-edge paper, got %+v", isoPaper.Graph)
	}

	// 3. Verify Engine.DeclDetail round-trip and error handling.
	mainID := idByName["PaperLib.Algebra.Lie.A.main_theorem"]
	if len(chainPaper.Graph.MainIDs) == 0 || chainPaper.Graph.MainIDs[0] != mainID {
		t.Fatalf("expected Graph.MainIDs[0]=%d (main_theorem), got %+v", mainID, chainPaper.Graph.MainIDs)
	}
	dd, err := eng.DeclDetail(mainID)
	if err != nil {
		t.Fatalf("DeclDetail(%d): %v", mainID, err)
	}
	if dd.Decl.ID != mainID || dd.Decl.Short != "main_theorem" || !dd.Decl.Mega {
		t.Fatalf("unexpected DeclDetail.Decl: %+v", dd.Decl)
	}
	if len(dd.Decl.Refs) != 1 || dd.Decl.Refs[0].PaperID != chainPaperID {
		t.Fatalf("expected hydrated modrefs on DeclDetail.Decl, got %+v", dd.Decl.Refs)
	}
	if len(dd.ModuleDecls) != 4 {
		t.Fatalf("expected 4 ModuleDecls in ChainA, got %d: %+v", len(dd.ModuleDecls), dd.ModuleDecls)
	}

	if _, err := eng.DeclDetail(0); err == nil {
		t.Fatal("expected error for DeclDetail(0)")
	}
	if _, err := eng.DeclDetail(uint32(eng.Manifest().TotalDecls + 1)); err == nil {
		t.Fatal("expected error for out-of-range DeclDetail(TotalDecls+1)")
	}
	if _, err := eng.DeclDetail(999999); err == nil {
		t.Fatal("expected error for missing-block DeclDetail(999999)")
	}
}

func TestMainTheoremGoalDirectedDAG_HaymanWu(t *testing.T) {
	repo := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("scripts/canonical_l2_taxonomy.json", `{
  "schema_version": 1,
  "areas": {"Analysis": {}}
}`)

	// AnalyticJordan.lean: >10 declarations (6 helper defs including disconnected pair CutCurve -> CutInv,
	// plus 6 lemmas/theorems culminating in analytic_jordan_length_bound at the bottom).
	mustWrite("PaperLib/Analysis/Complex/AnalyticJordan.lean", `module
namespace HaymanWu.AnalyticJordan

/-- Unrelated cut curve structure (always kept by selectFileDecls so buildPaperProofGraph must filter it). -/
structure CutCurve (n : Nat) where
  val : Nat

/-- Unrelated inverse cut curve referencing CutCurve. -/
abbrev CutInv (n : Nat) := CutCurve n

def helperDefA (n : Nat) : Nat := n
def helperDefB (n : Nat) : Nat := n
def helperDefC (n : Nat) : Nat := n
def helperDefD (n : Nat) : Nat := n

lemma early_aux_1 (n : Nat) : n = n := rfl
lemma early_aux_2 (n : Nat) : n = n := rfl
lemma early_aux_3 (n : Nat) : n = n := rfl

/-- Harmonic measure estimate on a Jordan domain. -/
lemma harmonic_measure_estimate (n : Nat) : n = n := rfl

/-- Decomposition of an analytic Jordan arc. -/
lemma jordan_arc_decomposition (n : Nat) : n = n := by
  exact harmonic_measure_estimate n

/-- Length bound for analytic Jordan curves. -/
theorem analytic_jordan_length_bound (n : Nat) : n = n := by
  exact jordan_arc_decomposition n

end HaymanWu.AnalyticJordan
`)

	// OymaLowerBound.lean: >10 declarations (6 helper defs including disconnected pair OymaGrid -> OymaCell,
	// plus 5 lemmas/theorems culminating in oyma_lower_bound at the bottom).
	mustWrite("PaperLib/Analysis/Complex/OymaLowerBound.lean", `module
namespace HaymanWu.OymaLowerBound

/-- Unrelated grid definition. -/
def OymaGrid (n : Nat) : Nat := n + 2

/-- Unrelated grid cell referencing OymaGrid. -/
def OymaCell (n : Nat) : Nat := OymaGrid n + 2

def oymaDefA (n : Nat) : Nat := n
def oymaDefB (n : Nat) : Nat := n
def oymaDefC (n : Nat) : Nat := n
def oymaDefD (n : Nat) : Nat := n

lemma oyma_aux_1 (n : Nat) : n = n := rfl
lemma oyma_aux_2 (n : Nat) : n = n := rfl
lemma oyma_aux_3 (n : Nat) : n = n := rfl

/-- Spiral domain lower bound estimate. -/
lemma oyma_spiral_estimate (n : Nat) : n = n := rfl

/-- Oyma lower bound for the Hayman-Wu constant. -/
theorem oyma_lower_bound (n : Nat) : n = n := by
  exact oyma_spiral_estimate n

end HaymanWu.OymaLowerBound
`)

	// Main.lean: >10 declarations (5 helper defs + 6 helper lemmas + 3 main theorems at the bottom).
	mustWrite("PaperLib/Analysis/Complex/Main.lean", `module
namespace HaymanWu.Main

def mainDef1 (n : Nat) : Nat := n
def mainDef2 (n : Nat) : Nat := n
def mainDef3 (n : Nat) : Nat := n
def mainDef4 (n : Nat) : Nat := n
def mainDef5 (n : Nat) : Nat := n

lemma main_setup_1 (n : Nat) : n = n := rfl
lemma main_setup_2 (n : Nat) : n = n := rfl
lemma main_setup_3 (n : Nat) : n = n := rfl
lemma main_setup_4 (n : Nat) : n = n := rfl
lemma main_setup_5 (n : Nat) : n = n := rfl
lemma main_setup_6 (n : Nat) : n = n := rfl

/-- Upper bound for the Hayman-Wu constant. -/
theorem haymanWu_upper_bound (n : Nat) : n = n := by
  exact analytic_jordan_length_bound n

/-- Exact value of the Hayman-Wu constant equals pi^2. -/
theorem haymanWuConstant_eq_pi_sq (n : Nat) : n = n := by
  have h1 := haymanWu_upper_bound n
  have h2 := oyma_lower_bound n
  exact h1

/-- Real-valued corollary for the Hayman-Wu constant. -/
theorem haymanWuConstant_toReal_eq_pi_sq (n : Nat) : n = n := by
  exact haymanWuConstant_eq_pi_sq n

end HaymanWu.Main
`)

	citationJSON := func(mod string) string {
		return fmt.Sprintf(`{"relation":"exactMatch","object":[{"location":{"module":"%s"}}],"subject":[{"uri":"https://arxiv.org/abs/2608.12844","citation":{"title":"The Hayman-Wu Constant is pi^2","author":[{"family":"Author","given":"A."}],"issued":{"date-parts":[[2026]]},"DOI":"10.48550/arXiv.2608.12844"}}]}`, mod) + "\n"
	}
	mustWrite("annotations/PaperLib/Analysis/Complex/AnalyticJordan.jsonl", citationJSON("PaperLib.Analysis.Complex.AnalyticJordan"))
	mustWrite("annotations/PaperLib/Analysis/Complex/OymaLowerBound.jsonl", citationJSON("PaperLib.Analysis.Complex.OymaLowerBound"))
	mustWrite("annotations/PaperLib/Analysis/Complex/Main.jsonl", citationJSON("PaperLib.Analysis.Complex.Main"))

	workDir := filepath.Join(t.TempDir(), "work")
	_, err := BuildIndex(BuildOptions{
		RepoDir:         repo,
		WorkDir:         workDir,
		CommitSHA:       "haymanwu123",
		MaxDeclsPerFile: 7,
		Workers:         2,
	})
	if err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}

	eng, err := OpenEngine(workDir)
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer func() { _ = eng.Close() }()

	// 1. Verify selectFileDecls preserved Main.lean bottom theorems and helper module theorems.
	mainMod, err := eng.Module("PaperLib.Analysis.Complex.Main")
	if err != nil {
		t.Fatalf("Module(Main): %v", err)
	}
	mainShorts := make(map[string]bool, len(mainMod.Decls))
	for _, d := range mainMod.Decls {
		mainShorts[d.Short] = true
	}
	for _, want := range []string{"haymanWu_upper_bound", "haymanWuConstant_eq_pi_sq", "haymanWuConstant_toReal_eq_pi_sq"} {
		if !mainShorts[want] {
			t.Fatalf("expected Main.lean to preserve %q under MaxDeclsPerFile=7, got %+v", want, mainMod.Decls)
		}
	}

	ajMod, err := eng.Module("PaperLib.Analysis.Complex.AnalyticJordan")
	if err != nil {
		t.Fatalf("Module(AnalyticJordan): %v", err)
	}
	ajShorts := make(map[string]bool, len(ajMod.Decls))
	for _, d := range ajMod.Decls {
		ajShorts[d.Short] = true
	}
	for _, want := range []string{"CutCurve", "CutInv", "harmonic_measure_estimate", "jordan_arc_decomposition", "analytic_jordan_length_bound"} {
		if !ajShorts[want] {
			t.Fatalf("expected AnalyticJordan.lean to preserve %q, got %+v", want, ajMod.Decls)
		}
	}

	oymaMod, err := eng.Module("PaperLib.Analysis.Complex.OymaLowerBound")
	if err != nil {
		t.Fatalf("Module(OymaLowerBound): %v", err)
	}
	oymaShorts := make(map[string]bool, len(oymaMod.Decls))
	for _, d := range oymaMod.Decls {
		oymaShorts[d.Short] = true
	}
	for _, want := range []string{"oyma_spiral_estimate", "oyma_lower_bound"} {
		if !oymaShorts[want] {
			t.Fatalf("expected OymaLowerBound.lean to preserve bottom theorem/lemma %q, got %+v", want, oymaMod.Decls)
		}
	}

	// 2. Verify PaperDetail.Graph identifies main theorem(s) and builds goal-directed prerequisite DAG.
	areaDetail, err := eng.AreaDetail("Analysis", "")
	if err != nil || len(areaDetail.Papers) != 1 {
		t.Fatalf("AreaDetail(Analysis): err=%v papers=%+v", err, areaDetail)
	}
	paperDetail, err := eng.PaperDetail(areaDetail.Papers[0].ID, 60)
	if err != nil {
		t.Fatalf("PaperDetail: %v", err)
	}
	if paperDetail.Graph == nil {
		t.Fatalf("expected non-nil PaperDetail.Graph")
	}
	if len(paperDetail.Graph.MainIDs) == 0 {
		t.Fatalf("expected non-empty Graph.MainIDs")
	}

	idByShort := make(map[string]uint32, len(paperDetail.Graph.Nodes))
	shortByID := make(map[uint32]string, len(paperDetail.Graph.Nodes))
	for _, n := range paperDetail.Graph.Nodes {
		idByShort[n.Short] = n.ID
		shortByID[n.ID] = n.Short
	}

	mainIDSet := make(map[string]bool, len(paperDetail.Graph.MainIDs))
	for _, id := range paperDetail.Graph.MainIDs {
		mainIDSet[shortByID[id]] = true
	}
	for _, wantMain := range []string{"haymanWu_upper_bound", "haymanWuConstant_eq_pi_sq", "haymanWuConstant_toReal_eq_pi_sq"} {
		if !mainIDSet[wantMain] {
			t.Fatalf("expected %q in Graph.MainIDs, got %+v (resolved: %+v)", wantMain, paperDetail.Graph.MainIDs, mainIDSet)
		}
	}

	edgeSet := make(map[[2]uint32]bool, len(paperDetail.Graph.Edges))
	for _, e := range paperDetail.Graph.Edges {
		edgeSet[[2]uint32{e.From, e.To}] = true
	}
	wantEdges := [][2]string{
		{"harmonic_measure_estimate", "jordan_arc_decomposition"},
		{"jordan_arc_decomposition", "analytic_jordan_length_bound"},
		{"analytic_jordan_length_bound", "haymanWu_upper_bound"},
		{"haymanWu_upper_bound", "haymanWuConstant_eq_pi_sq"},
		{"oyma_spiral_estimate", "oyma_lower_bound"},
		{"oyma_lower_bound", "haymanWuConstant_eq_pi_sq"},
		{"haymanWuConstant_eq_pi_sq", "haymanWuConstant_toReal_eq_pi_sq"},
	}
	for _, we := range wantEdges {
		fromID, okF := idByShort[we[0]]
		toID, okT := idByShort[we[1]]
		if !okF || !okT {
			t.Fatalf("missing node for prerequisite edge %s -> %s (nodes: %+v)", we[0], we[1], paperDetail.Graph.Nodes)
		}
		if !edgeSet[[2]uint32{fromID, toID}] {
			t.Fatalf("expected prerequisite edge %s (%d) -> %s (%d), got edges=%+v", we[0], fromID, we[1], toID, paperDetail.Graph.Edges)
		}
	}

	// 3. Verify unrelated disconnected definition pairs are excluded from the goal-directed DAG.
	for _, excluded := range []string{"CutCurve", "CutInv", "OymaGrid", "OymaCell"} {
		if _, present := idByShort[excluded]; present {
			t.Fatalf("expected disconnected def %q to be excluded from Graph.Nodes, got nodes=%+v", excluded, paperDetail.Graph.Nodes)
		}
	}
}

type mockReadStore struct {
	data        map[string][]byte
	errKey      string
	delay       time.Duration
	inFlight    atomic.Int64
	maxInFlight atomic.Int64
}

func (m *mockReadStore) Get(key []byte) ([]byte, error) {
	cur := m.inFlight.Add(1)
	for {
		prev := m.maxInFlight.Load()
		if cur <= prev || m.maxInFlight.CompareAndSwap(prev, cur) {
			break
		}
	}
	defer m.inFlight.Add(-1)
	if m.delay > 0 {
		time.Sleep(m.delay)
	}
	k := string(key)
	if m.errKey != "" && k == m.errKey {
		return nil, errors.New("injected get error")
	}
	v, ok := m.data[k]
	if !ok {
		return nil, nil
	}
	out := make([]byte, len(v))
	copy(out, v)
	return out, nil
}

func (m *mockReadStore) Iterator(_, _ []byte) (iterator.Iterator, error) {
	return nil, errors.New("not implemented")
}

func (m *mockReadStore) Close() error { return nil }

func TestEngineGetMany_ConcurrencyOrderingMissingAndError(t *testing.T) {
	store := &mockReadStore{
		data:  make(map[string][]byte, 32),
		delay: 5 * time.Millisecond,
	}
	keys := make([][]byte, 40)
	for i := 0; i < 40; i++ {
		k := fmt.Sprintf("k:%02d", i)
		keys[i] = []byte(k)
		if i%5 != 0 { // Leave every 5th key missing.
			store.data[k] = []byte(fmt.Sprintf("val:%02d", i))
		}
	}

	eng := &Engine{db: store}

	// Empty keys fast path.
	if vals, err := eng.getMany(nil, 8); err != nil || len(vals) != 0 {
		t.Fatalf("getMany(nil): vals=%v err=%v", vals, err)
	}

	// Single key fast path.
	single, err := eng.getMany(keys[1:2], 8)
	if err != nil || len(single) != 1 || string(single[0]) != "val:01" {
		t.Fatalf("getMany(single): vals=%q err=%v", single, err)
	}

	// Concurrent multi-key fetch preserving order and nil missing entries.
	vals, err := eng.getMany(keys, 8)
	if err != nil {
		t.Fatalf("getMany(40): %v", err)
	}
	if len(vals) != len(keys) {
		t.Fatalf("expected %d values, got %d", len(keys), len(vals))
	}
	for i := range keys {
		if i%5 == 0 {
			if vals[i] != nil {
				t.Fatalf("key %d expected nil, got %q", i, vals[i])
			}
			continue
		}
		want := fmt.Sprintf("val:%02d", i)
		if string(vals[i]) != want {
			t.Fatalf("key %d: got %q, want %q", i, vals[i], want)
		}
	}
	if peak := store.maxInFlight.Load(); peak < 2 {
		t.Fatalf("expected concurrent getMany execution (peak in-flight >= 2), got %d", peak)
	}

	// Error propagation.
	errStore := &mockReadStore{
		data:   store.data,
		errKey: "k:17",
		delay:  time.Millisecond,
	}
	errEng := &Engine{db: errStore}
	if _, err := errEng.getMany(keys, 8); err == nil {
		t.Fatal("expected error from getMany when underlying Get fails")
	}
}

func TestFacetsBundle_EncodeDecodeRoundTripAndCorrupt(t *testing.T) {
	orig := &FacetsBundle{
		Labs: map[string][]uint32{
			"Google DeepMind": {1, 2, 5, 100},
			"OpenAI":          {3, 4},
		},
		Areas: map[string][]uint32{
			"Algebra":  {1, 3, 5},
			"Topology": {2, 4, 100},
		},
		Kinds: map[string][]uint32{
			"theorem":     {1, 4},
			"megatheorem": {5},
			"structure":   {2, 3, 100},
		},
		Mega:       []uint32{5},
		Carrier:    []uint32{2, 3, 100},
		Correction: []uint32{1, 100},
	}

	encoded := EncodeFacetsBundle(orig)
	decoded, err := DecodeFacetsBundle(encoded)
	if err != nil {
		t.Fatalf("DecodeFacetsBundle: %v", err)
	}
	if !reflect.DeepEqual(decoded, orig) {
		t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", decoded, orig)
	}

	// Nil / empty bundle round-trip.
	emptyDec, err := DecodeFacetsBundle(EncodeFacetsBundle(nil))
	if err != nil {
		t.Fatalf("DecodeFacetsBundle(nil): %v", err)
	}
	if len(emptyDec.Labs) != 0 || len(emptyDec.Areas) != 0 || len(emptyDec.Kinds) != 0 ||
		len(emptyDec.Mega) != 0 || len(emptyDec.Carrier) != 0 || len(emptyDec.Correction) != 0 {
		t.Fatalf("expected empty decoded bundle, got %+v", emptyDec)
	}

	// Corrupt payloads must fail cleanly.
	for _, bad := range [][]byte{
		nil,
		[]byte("BAD1"),
		encoded[:len(encoded)-1],
		append(append([]byte(nil), encoded...), 0x00),
	} {
		if _, err := DecodeFacetsBundle(bad); err == nil {
			t.Fatalf("expected error decoding corrupt bundle %x", bad)
		}
	}
}

func TestEnsureFacets_BundleVsLegacyFallbackParity(t *testing.T) {
	repo := createSampleRepo(t)
	workDir := filepath.Join(t.TempDir(), "work")

	if _, err := BuildIndex(BuildOptions{
		RepoDir:   repo,
		WorkDir:   workDir,
		CommitSHA: "paritytest",
		Workers:   2,
	}); err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}

	queries := []SearchQuery{
		{Limit: 10},
		{Q: "drinfeld", Limit: 10},
		{Area: "Algebra", Limit: 10},
		{Area: "Topology", CarriersOnly: true, Limit: 10},
		{MegaOnly: true, Limit: 10},
		{Kind: "theorem", Limit: 10},
	}

	// 1. Run against freshly built index (with meta:facets bundle).
	engBundled, err := OpenEngine(workDir)
	if err != nil {
		t.Fatalf("OpenEngine (bundled): %v", err)
	}
	rawBundle, err := engBundled.db.Get(KeyFacetsBundle)
	if err != nil || len(rawBundle) == 0 {
		_ = engBundled.Close()
		t.Fatalf("expected meta:facets to be written by BuildIndex, err=%v len=%d", err, len(rawBundle))
	}
	bundledResults := make([]SearchResult, len(queries))
	for i, q := range queries {
		res, err := engBundled.Search(q)
		if err != nil {
			_ = engBundled.Close()
			t.Fatalf("bundled Search(%+v): %v", q, err)
		}
		res.ElapsedMs = 0
		bundledResults[i] = res
	}
	bundledLabs := engBundled.labLists
	bundledAreas := engBundled.areaLists
	bundledKinds := engBundled.kindLists
	bundledMega := engBundled.megaList
	bundledCarrier := engBundled.carrierList
	bundledCorr := engBundled.correctionList
	_ = engBundled.Close()

	// 2. Delete meta:facets from the DB to simulate an older pack.
	rwDB, err := OpenForBuild(workDir)
	if err != nil {
		t.Fatalf("OpenForBuild: %v", err)
	}
	if err := rwDB.Delete(KeyFacetsBundle); err != nil {
		_ = rwDB.Close()
		t.Fatalf("Delete(meta:facets): %v", err)
	}
	if err := rwDB.Checkpoint(); err != nil {
		_ = rwDB.Close()
		t.Fatalf("Checkpoint after delete: %v", err)
	}
	if err := rwDB.Close(); err != nil {
		t.Fatalf("Close after delete: %v", err)
	}

	// 3. Reopen and verify legacy fallback produces identical facets & search results.
	engLegacy, err := OpenEngine(workDir)
	if err != nil {
		t.Fatalf("OpenEngine (legacy): %v", err)
	}
	defer func() { _ = engLegacy.Close() }()

	if raw, err := engLegacy.db.Get(KeyFacetsBundle); err != nil || len(raw) != 0 {
		t.Fatalf("expected meta:facets to be absent, err=%v len=%d", err, len(raw))
	}

	// Also exercise concurrent Search calls to verify race safety during lazy init.
	var wg sync.WaitGroup
	errCh := make(chan error, len(queries))
	legacyResults := make([]SearchResult, len(queries))
	for i, q := range queries {
		wg.Add(1)
		go func(idx int, sq SearchQuery) {
			defer wg.Done()
			res, err := engLegacy.Search(sq)
			if err != nil {
				errCh <- err
				return
			}
			res.ElapsedMs = 0
			legacyResults[idx] = res
		}(i, q)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("legacy Search error: %v", err)
	}

	for i, q := range queries {
		if !reflect.DeepEqual(legacyResults[i], bundledResults[i]) {
			t.Fatalf("query %d (%+v) mismatch between bundled and legacy:\nlegacy:  %+v\nbundled: %+v",
				i, q, legacyResults[i], bundledResults[i])
		}
	}
	if !reflect.DeepEqual(engLegacy.labLists, bundledLabs) ||
		!reflect.DeepEqual(engLegacy.areaLists, bundledAreas) ||
		!reflect.DeepEqual(engLegacy.kindLists, bundledKinds) ||
		!reflect.DeepEqual(engLegacy.megaList, bundledMega) ||
		!reflect.DeepEqual(engLegacy.carrierList, bundledCarrier) ||
		!reflect.DeepEqual(engLegacy.correctionList, bundledCorr) {
		t.Fatalf("internal facet posting lists mismatch between bundled and legacy")
	}
}

func TestGraphSymInternerAndGraphDeclsCapPreservesMainTheorems(t *testing.T) {
	if h := fnv64a(""); h != 0 {
		t.Fatalf("expected empty string to hash to 0, got %d", h)
	}
	hA1 := fnv64a("Foo.bar")
	hA2 := fnv64a("Foo.bar")
	hB := fnv64a("bar")
	if hA1 == 0 || hA1 != hA2 || hA1 == hB {
		t.Fatalf("unexpected fnv64a hashes: hA1=%d hA2=%d hB=%d", hA1, hA2, hB)
	}

	// Fill paperAccum.graphDecls with maxGraphDeclsPerPaper helper defs, then
	// verify theorem/lemma/Main.lean/Mega entries replace non-theorem slots and
	// are never dropped, while additional helper defs do not evict theorems.
	nodesByID := make(map[uint32]ProofGraphNode, maxGraphDeclsPerPaper+4)
	makeDecl := func(n ProofGraphNode, qualRefs, shortRefs []string) paperGraphDecl {
		nodesByID[n.ID] = n
		var flags uint8
		if n.Mega {
			flags |= graphFlagMega
		}
		if isMainTheoremFile(n.File) {
			flags |= graphFlagIsMainFile
		}
		var qh, sh []uint64
		for _, r := range qualRefs {
			qh = append(qh, fnv64a(r))
		}
		for _, r := range shortRefs {
			sh = append(sh, fnv64a(r))
		}
		return paperGraphDecl{
			id:             n.ID,
			line:           uint32(n.Line),
			kindCode:       graphKindCode(n.Kind),
			flags:          flags,
			nameHash:       fnv64a(n.Name),
			shortHash:      fnv64a(n.Short),
			modHash:        fnv64a(n.Module),
			fileHash:       fnv64a(n.File),
			qualRefHashes:  qh,
			shortRefHashes: sh,
		}
	}

	pa := &paperAccum{id: "test-paper"}
	for i := 1; i <= maxGraphDeclsPerPaper; i++ {
		name := fmt.Sprintf("Paper.helper_def_%d", i)
		short := fmt.Sprintf("helper_def_%d", i)
		pa.addGraphDecl(makeDecl(ProofGraphNode{
			ID:     uint32(i),
			Name:   name,
			Short:  short,
			Kind:   "def",
			File:   "PaperLib/Helpers.lean",
			Module: "PaperLib.Helpers",
			Line:   i,
		}, nil, nil))
	}
	if len(pa.graphDecls) != maxGraphDeclsPerPaper {
		t.Fatalf("expected %d graphDecls, got %d", maxGraphDeclsPerPaper, len(pa.graphDecls))
	}

	mainID := uint32(maxGraphDeclsPerPaper + 1)
	megaID := uint32(maxGraphDeclsPerPaper + 2)
	thmID := uint32(maxGraphDeclsPerPaper + 3)
	extraDefID := uint32(maxGraphDeclsPerPaper + 4)

	pa.addGraphDecl(makeDecl(ProofGraphNode{
		ID:     thmID,
		Name:   "Paper.key_lemma",
		Short:  "key_lemma",
		Kind:   "lemma",
		File:   "PaperLib/Lemmas.lean",
		Module: "PaperLib.Lemmas",
		Line:   10,
	}, nil, []string{"helper_def_10"}))
	pa.addGraphDecl(makeDecl(ProofGraphNode{
		ID:     mainID,
		Name:   "Paper.main_result",
		Short:  "main_result",
		Kind:   "theorem",
		File:   "PaperLib/Main.lean",
		Module: "PaperLib.Main",
		Line:   20,
	}, nil, []string{"key_lemma"}))
	pa.addGraphDecl(makeDecl(ProofGraphNode{
		ID:     megaID,
		Name:   "Paper.mega_result",
		Short:  "mega_result",
		Kind:   "theorem",
		Mega:   true,
		File:   "PaperLib/Results.lean",
		Module: "PaperLib.Results",
		Line:   30,
	}, nil, []string{"key_lemma"}))
	pa.addGraphDecl(makeDecl(ProofGraphNode{
		ID:     extraDefID,
		Name:   "Paper.extra_def",
		Short:  "extra_def",
		Kind:   "def",
		File:   "PaperLib/Helpers.lean",
		Module: "PaperLib.Helpers",
		Line:   999,
	}, nil, nil))

	if len(pa.graphDecls) != maxGraphDeclsPerPaper {
		t.Fatalf("expected graphDecls capped at %d, got %d", maxGraphDeclsPerPaper, len(pa.graphDecls))
	}
	found := make(map[uint32]bool)
	for _, gd := range pa.graphDecls {
		found[gd.id] = true
	}
	for _, want := range []uint32{thmID, mainID, megaID} {
		if !found[want] {
			t.Fatalf("expected high-priority decl %d to be preserved in graphDecls", want)
		}
	}
	if found[extraDefID] {
		t.Fatalf("expected late non-theorem def %d not to evict existing slots", extraDefID)
	}

	// Verify buildPaperProofGraph resolves edges using uint64 hashes and hydrates
	// ONLY the final winning nodes via hydrateNode.
	hydratedCount := 0
	hydrateNode := func(id uint32) (ProofGraphNode, bool) {
		hydratedCount++
		n, ok := nodesByID[id]
		return n, ok
	}
	graph := buildPaperProofGraph(pa.graphDecls, maxGraphDeclsPerPaper+4, hydrateNode)
	if graph == nil || len(graph.Edges) == 0 {
		t.Fatalf("expected non-empty proof graph, got %+v", graph)
	}
	if len(graph.MainIDs) == 0 || graph.MainIDs[0] != mainID {
		t.Fatalf("expected Main.lean theorem %d as top main theorem, got %v", mainID, graph.MainIDs)
	}
	if hydratedCount != len(graph.Nodes) {
		t.Fatalf("expected hydrateNode called exactly once per final node (%d), got %d", len(graph.Nodes), hydratedCount)
	}
}

func TestBuildAuthorsIndex_FiltersAmbiguousSurnamesAndIncludesLabs(t *testing.T) {
	papers := map[string]*paperAccum{
		"p-ambig-1": {
			id:         "p-ambig-1",
			title:      "Ambiguous Surnames One",
			authors:    "Chen, Ma",
			year:       2024,
			totalDecls: 12,
			areaCounts: map[string]int{"Analysis": 12},
		},
		"p-ambig-2": {
			id:         "p-ambig-2",
			title:      "Ambiguous Surnames Two",
			authors:    "Liu, Wang, Zhang, Li",
			year:       2025,
			totalDecls: 8,
			areaCounts: map[string]int{"Algebra": 8},
		},
		"p-humans": {
			id:         "p-humans",
			title:      "Full Names Collaboration",
			authors:    "Paata Ivanisvili, S. Lester, and J.-P. Serre",
			year:       2025,
			totalDecls: 30,
			areaCounts: map[string]int{"NumberTheory": 30},
		},
		"p-gdm-1": {
			id:         "p-gdm-1",
			title:      "DeepMind Era Paper One",
			authors:    "Google DeepMind",
			year:       2025,
			totalDecls: 15,
			areaCounts: map[string]int{"Combinatorics": 15},
		},
		"p-gdm-2": {
			id:         "p-gdm-2",
			title:      "DeepMind Era Paper Two",
			authors:    "DeepMind",
			year:       2026,
			totalDecls: 20,
			areaCounts: map[string]int{"NumberTheory": 20},
		},
		"p-gdm-3": {
			id:         "p-gdm-3",
			title:      "DeepMind Era Paper Three",
			authors:    "Google DeepMind Formalization",
			year:       2026,
			totalDecls: 10,
			areaCounts: map[string]int{"Geometry": 10},
		},
		"p-openai": {
			id:         "p-openai",
			title:      "OpenAI Preprint",
			authors:    "OpenAI",
			year:       2026,
			totalDecls: 5,
			areaCounts: map[string]int{"Algebra": 5},
		},
		"p-anthropic-1": {
			id:         "p-anthropic-1",
			title:      "Anthropic Formal Math",
			authors:    "Anthropic",
			year:       2026,
			totalDecls: 7,
			areaCounts: map[string]int{"Topology": 7},
		},
		"p-anthropic-2": {
			id:         "p-anthropic-2",
			title:      "Claude Proof Exploration",
			authors:    "Claude",
			year:       2026,
			totalDecls: 9,
			areaCounts: map[string]int{"Logic": 9},
		},
		"p-axiom-1": {
			id:         "p-axiom-1",
			title:      "Axiom Preprint One",
			authors:    "Axiom Math",
			year:       2026,
			totalDecls: 11,
			areaCounts: map[string]int{"NumberTheory": 11},
		},
		"p-axiom-2": {
			id:         "p-axiom-2",
			title:      "Axiom Preprint Two",
			authors:    "AxiomMath",
			year:       2026,
			totalDecls: 6,
			areaCounts: map[string]int{"Algebra": 6},
		},
	}

	dir, details := buildAuthorsIndex(papers)

	// 1. Ambiguous single-token surnames must be excluded.
	for _, banned := range []string{"chen", "ma", "liu", "wang", "zhang", "li"} {
		if _, exists := details[banned]; exists {
			t.Fatalf("expected ambiguous single-token surname %q to be excluded from authors index", banned)
		}
	}

	// 2. Full human names must be preserved with co-author links intact.
	wantHumans := map[string]string{
		"paata ivanisvili": "Paata Ivanisvili",
		"s. lester":        "S. Lester",
		"j.-p. serre":      "J.-P. Serre",
	}
	for norm, display := range wantHumans {
		d, ok := details[norm]
		if !ok {
			t.Fatalf("expected human author %q (%q) in details, got keys: %v", display, norm, dir)
		}
		if d.Name != display {
			t.Fatalf("expected display name %q for %q, got %q", display, norm, d.Name)
		}
		if len(d.Coauthors) != 2 {
			t.Fatalf("expected 2 coauthors for %q, got %+v", display, d.Coauthors)
		}
		coNorms := make(map[string]int, len(d.Coauthors))
		for _, co := range d.Coauthors {
			coNorms[co.Norm] = co.SharedPapers
		}
		for otherNorm := range wantHumans {
			if otherNorm == norm {
				continue
			}
			if coNorms[otherNorm] != 1 {
				t.Fatalf("expected coauthor link %q <-> %q with 1 shared paper, got %+v", norm, otherNorm, d.Coauthors)
			}
		}
	}

	// 3. Recognized AI labs must be canonicalized and merged.
	gdm, ok := details["google deepmind"]
	if !ok {
		t.Fatalf("expected canonical Google DeepMind entry in details")
	}
	if gdm.Name != "Google DeepMind" || len(gdm.Papers) != 3 || gdm.TotalDecls != 45 {
		t.Fatalf("expected Google DeepMind to merge 3 papers (45 decls), got name=%q papers=%d decls=%d",
			gdm.Name, len(gdm.Papers), gdm.TotalDecls)
	}
	if _, legacy := details["deepmind"]; legacy {
		t.Fatalf("expected raw 'deepmind' key to merge into 'google deepmind'")
	}

	wantOrgs := []struct {
		norm   string
		name   string
		papers int
	}{
		{"openai", "OpenAI", 1},
		{"anthropic", "Anthropic", 2},
		{"axiom", "Axiom", 2},
	}
	for _, want := range wantOrgs {
		got, ok := details[want.norm]
		if !ok {
			t.Fatalf("expected org author %q (%q) in details", want.name, want.norm)
		}
		if got.Name != want.name || len(got.Papers) != want.papers {
			t.Fatalf("org %q mismatch: got name=%q papers=%d, want name=%q papers=%d",
				want.norm, got.Name, len(got.Papers), want.name, want.papers)
		}
	}
}

func TestStructuredIDTokenization_QueryDeclAndSearch(t *testing.T) {
	// 1. TokenizeQuery canonicalization and AND-intersection-safe URL/prefix masking.
	queryCases := []struct {
		q    string
		want []string
	}{
		{"A069972", []string{"a069972"}},
		{"a069972", []string{"a069972"}},
		{"https://oeis.org/A069972", []string{"a069972"}},
		{"http://oeis.org/a069972", []string{"a069972"}},
		{"oeis:A069972", []string{"a069972"}},
		{"arXiv:2305.12345", []string{"arxiv:2305.12345"}},
		{"arXiv:2305.12345v2", []string{"arxiv:2305.12345"}},
		{"https://arxiv.org/abs/2305.12345v2", []string{"arxiv:2305.12345"}},
		{"https://arxiv.org/pdf/2305.12345v2.pdf", []string{"arxiv:2305.12345"}},
		{"https://arxiv.org/html/2305.12345v1", []string{"arxiv:2305.12345"}},
		{"2305.12345", []string{"arxiv:2305.12345"}},
		{"2305.12345v3", []string{"arxiv:2305.12345"}},
		{"0704.0001", []string{"arxiv:0704.0001"}},
		{"10.1090/s0002-9947-1999-1234567-8", []string{"doi:10.1090/s0002-9947-1999-1234567-8"}},
		{"https://doi.org/10.1090/S0002-9947-1999-1234567-8", []string{"doi:10.1090/s0002-9947-1999-1234567-8"}},
		{"http://dx.doi.org/10.1090/S0002-9947-1999-1234567-8.", []string{"doi:10.1090/s0002-9947-1999-1234567-8"}},
		{"doi:10.1090/S0002-9947-1999-1234567-8,", []string{"doi:10.1090/s0002-9947-1999-1234567-8"}},
		{"lambert A069972", []string{"lambert", "a069972"}},
		{"lambert https://arxiv.org/abs/2305.12345v2", []string{"lambert", "arxiv:2305.12345"}},
	}
	for _, tc := range queryCases {
		got := TokenizeQuery(tc.q)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("TokenizeQuery(%q) = %v, want %v", tc.q, got, tc.want)
		}
	}

	// Invalid arXiv-like numbers must not emit arxiv: tokens.
	for _, bad := range []string{"0612.1234", "2313.12345", "2300.12345", "2305.123456", "1.2305.12345", "2305.12345.6"} {
		for _, tok := range TokenizeQuery(bad) {
			if strings.HasPrefix(tok, "arxiv:") {
				t.Errorf("TokenizeQuery(%q) unexpectedly emitted arXiv token %q", bad, tok)
			}
		}
	}

	// 2. Indexing priority: structured IDs survive even when Authors/Title/Doc exceed MaxTokensPerDecl (36).
	verboseWords := make([]string, 0, 50)
	for i := 1; i <= 50; i++ {
		verboseWords = append(verboseWords, fmt.Sprintf("verboseword%02d", i))
	}
	verboseText := strings.Join(verboseWords, " ")
	decl := &DeclRecord{
		Name:  "PaperLib.NumberTheory.lambert_identity",
		Short: "lambert_identity",
		Kind:  "theorem",
		Doc:   verboseText + " relates to OEIS A069972",
		URL:   "https://github.com/google-deepmind/formal-papers/blob/0123456789abcdef0123456789abcdef01234567/arxiv/2401.54321/Main.lean#L10",
		Refs: []leanparse.Ref{{
			Authors: verboseText,
			Title:   verboseText,
			DOI:     "10.1090/S0002-9947-1999-1234567-8",
			URL:     "https://arxiv.org/abs/2305.12345v2",
		}},
	}
	extraRefs := []leanparse.Ref{{
		DOI: "10.1007/ExtraRef-99",
		URL: "https://oeis.org/A000045",
	}}
	toks := TokenizeDeclWithExtraRefs(decl, extraRefs)
	for _, wantTok := range []string{
		"a069972",
		"doi:10.1090/s0002-9947-1999-1234567-8",
		"arxiv:2305.12345",
		"doi:10.1007/extraref-99",
		"a000045",
		"arxiv:2401.54321",
	} {
		if !slices.Contains(toks, wantTok) {
			t.Fatalf("TokenizeDeclWithExtraRefs missing prioritized structured ID %q; got %v", wantTok, toks)
		}
	}

	// 3. End-to-end BuildIndex + Engine.Search across all OEIS, arXiv, DOI, and mixed queries.
	repo := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("scripts/canonical_l2_taxonomy.json", `{"schema_version":1,"areas":{"NumberTheory":{}}}`)
	mustWrite("PaperLib/NumberTheory/QSeries/Lambert.lean", `module
namespace PaperLib.NumberTheory.QSeries

/-- Lambert series expansion matching OEIS A069972. -/
theorem lambert_qseries_identity (n : Nat) : n = n := rfl

end PaperLib.NumberTheory.QSeries
`)
	mustWrite("annotations/PaperLib/NumberTheory/QSeries/Lambert.jsonl",
		`{"relation":"exactMatch","object":[{"location":{"module":"PaperLib.NumberTheory.QSeries.Lambert","declaration":"NumberTheory.QSeries.lambert_qseries_identity"}}],"subject":[{"uri":"https://arxiv.org/abs/2305.12345v2","citation":{"title":"Lambert Series and Theta Identities","author":[{"family":"Ramanujan","given":"S."}],"issued":{"date-parts":[[2023]]},"DOI":"10.1090/S0002-9947-1999-1234567-8"}}]}
`)

	workDir := filepath.Join(t.TempDir(), "work")
	if _, err := BuildIndex(BuildOptions{
		RepoDir:   repo,
		WorkDir:   workDir,
		CommitSHA: "abcdef0123456789abcdef0123456789abcdef01",
		Workers:   2,
	}); err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}

	eng, err := OpenEngine(workDir)
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer func() { _ = eng.Close() }()

	searchQueries := []string{
		"A069972",
		"a069972",
		"https://oeis.org/A069972",
		"oeis:A069972",
		"arXiv:2305.12345",
		"https://arxiv.org/abs/2305.12345v2",
		"https://arxiv.org/pdf/2305.12345v2.pdf",
		"2305.12345",
		"10.1090/s0002-9947-1999-1234567-8",
		"https://doi.org/10.1090/S0002-9947-1999-1234567-8",
		"lambert A069972",
	}
	for _, q := range searchQueries {
		res, err := eng.Search(SearchQuery{Q: q})
		if err != nil {
			t.Fatalf("Search(%q): %v", q, err)
		}
		if res.Total != 1 || len(res.Hits) != 1 || res.Hits[0].Short != "lambert_qseries_identity" {
			t.Fatalf("Search(%q) expected 1 hit lambert_qseries_identity, got total=%d hits=%+v", q, res.Total, res.Hits)
		}
	}
}

func TestStructuredIDTokenization_CommitSHANoFalsePositiveOEIS(t *testing.T) {
	// Unit checks: lowercase hex SHAs containing a123456 at start, middle, end, or 7-char short SHA.
	for _, sha := range []string{
		"a1234567890abcdef01234567890abcdef012345",
		"0123456789abcdefa1234567890abcdef0123456",
		"0123456789abcdef0123456789abcdef0a123456",
		"a123456",
	} {
		rec := &DeclRecord{
			Name:  "PaperLib.Algebra.dummy_thm",
			Short: "dummy_thm",
			Kind:  "theorem",
			URL:   fmt.Sprintf("https://github.com/google-deepmind/formal-papers/blob/%s/PaperLib/Algebra/Dummy.lean#L5", sha),
		}
		toks := TokenizeDecl(rec)
		if slices.Contains(toks, "a123456") {
			t.Fatalf("CommitSHA %q in URL falsely emitted OEIS token a123456: %v", sha, toks)
		}
	}

	// End-to-end search check with a 40-char CommitSHA containing a123456.
	repo := t.TempDir()
	leanFile := filepath.Join(repo, "PaperLib", "Algebra", "Dummy.lean")
	if err := os.MkdirAll(filepath.Dir(leanFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(leanFile, []byte("module\ntheorem dummy_thm (x : Nat) : x = x := rfl\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	workDir := filepath.Join(t.TempDir(), "work")
	if _, err := BuildIndex(BuildOptions{
		RepoDir:   repo,
		WorkDir:   workDir,
		CommitSHA: "deadbeef0011223344556677889900a123456789",
		Workers:   1,
	}); err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}

	eng, err := OpenEngine(workDir)
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer func() { _ = eng.Close() }()

	for _, q := range []string{"A123456", "a123456"} {
		res, err := eng.Search(SearchQuery{Q: q})
		if err != nil {
			t.Fatalf("Search(%q): %v", q, err)
		}
		if res.Total != 0 || len(res.Hits) != 0 {
			t.Fatalf("Search(%q) falsely matched CommitSHA URL: total=%d hits=%+v", q, res.Total, res.Hits)
		}
	}
}

func TestTruncationMetadata_UnlimitedOverrideAndMultiFileModule(t *testing.T) {
	mustWrite := func(root, rel, content string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Source 1: inherits global MaxDeclsPerFile = 3.
	// - Helper.lean has 8 defs -> truncated (3 kept, FileTotalDecls=8, FileTruncated=true).
	// - Small.lean has 2 lemmas -> not truncated (2 kept, FileTotalDecls=0, FileTruncated=false).
	// - SharedMod.lean has 8 defs -> truncated (3 kept, FileTotalDecls=8, FileTruncated=true).
	cappedRepo := t.TempDir()
	var eightDefs strings.Builder
	eightDefs.WriteString("module\n")
	for i := 1; i <= 8; i++ {
		fmt.Fprintf(&eightDefs, "def capped_def_%d (n : Nat) : Nat := n\n", i)
	}
	mustWrite(cappedRepo, "SharedMod.lean", eightDefs.String())
	mustWrite(cappedRepo, "Small.lean", "module\nlemma small_one (n : Nat) : n = n := rfl\nlemma small_two (n : Nat) : n = n := rfl\n")

	// Source 2: explicit MaxDeclsPerFile = -1 overrides global cap 3.
	// - SharedMod.lean has 5 defs -> NOT truncated (all 5 kept).
	unlimitedRepo := t.TempDir()
	var fiveDefs strings.Builder
	fiveDefs.WriteString("module\n")
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(&fiveDefs, "def unlimited_def_%d (n : Nat) : Nat := n\n", i)
	}
	mustWrite(unlimitedRepo, "SharedMod.lean", fiveDefs.String())

	// Source 3: custom cap MaxDeclsPerFile = 25.
	customRepo := t.TempDir()
	mustWrite(customRepo, "Custom.lean", "module\ntheorem custom_thm (n : Nat) : n = n := rfl\n")

	workDir := filepath.Join(t.TempDir(), "work")
	manifest, err := BuildIndex(BuildOptions{
		WorkDir:         workDir,
		MaxDeclsPerFile: 3,
		Workers:         2,
		Sources: []SourceSpec{
			{
				ID:        "capped-repo",
				Lab:       "LabA",
				Repo:      "org/capped-repo",
				Branch:    "main",
				CommitSHA: "1111111111111111111111111111111111111111",
				Mode:      "axiom-paper",
				Dir:       cappedRepo,
			},
			{
				ID:              "unlimited-repo",
				Lab:             "LabB",
				Repo:            "org/unlimited-repo",
				Branch:          "main",
				CommitSHA:       "2222222222222222222222222222222222222222",
				Mode:            "axiom-paper",
				Dir:             unlimitedRepo,
				MaxDeclsPerFile: -1,
			},
			{
				ID:              "custom-repo",
				Lab:             "LabC",
				Repo:            "org/custom-repo",
				Branch:          "main",
				CommitSHA:       "3333333333333333333333333333333333333333",
				Mode:            "axiom-paper",
				Dir:             customRepo,
				MaxDeclsPerFile: 25,
			},
		},
	})
	if err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}

	// Verify Manifest.MaxDeclsPerFile and RepoSummary.MaxDeclsPerFile.
	if manifest.MaxDeclsPerFile != 3 {
		t.Fatalf("expected Manifest.MaxDeclsPerFile=3, got %d", manifest.MaxDeclsPerFile)
	}
	capByID := make(map[string]int, len(manifest.Repos))
	for _, r := range manifest.Repos {
		capByID[r.ID] = r.MaxDeclsPerFile
	}
	if capByID["capped-repo"] != 3 || capByID["unlimited-repo"] != -1 || capByID["custom-repo"] != 25 {
		t.Fatalf("unexpected RepoSummary.MaxDeclsPerFile map: %+v", capByID)
	}

	eng, err := OpenEngine(workDir)
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer func() { _ = eng.Close() }()

	// 1. Non-truncated Small module omits FileTruncated/FileTotalDecls on DeclRecord JSON,
	//    while ModuleResult reports FileTruncated=false, FileTotalDecls=2, and stripped FileURL.
	smallMod, err := eng.Module("Small")
	if err != nil {
		t.Fatalf("Module(Small): %v", err)
	}
	if len(smallMod.Decls) != 2 || smallMod.FileTruncated || smallMod.FileTotalDecls != 2 {
		t.Fatalf("unexpected Small ModuleResult: truncated=%v total=%d len=%d", smallMod.FileTruncated, smallMod.FileTotalDecls, len(smallMod.Decls))
	}
	wantSmallURL := "https://github.com/org/capped-repo/blob/1111111111111111111111111111111111111111/Small.lean"
	if smallMod.FileURL != wantSmallURL {
		t.Fatalf("Small FileURL=%q, want %q", smallMod.FileURL, wantSmallURL)
	}
	for _, d := range smallMod.Decls {
		if d.FileTruncated || d.FileTotalDecls != 0 {
			t.Fatalf("non-truncated DeclRecord should leave truncation fields zero: %+v", d)
		}
		raw, err := json.Marshal(d)
		if err != nil {
			t.Fatalf("json.Marshal(non-truncated decl): %v", err)
		}
		if strings.Contains(string(raw), "file_truncated") || strings.Contains(string(raw), "file_total_decls") {
			t.Fatalf("non-truncated DeclRecord JSON must omit truncation fields: %s", string(raw))
		}
	}

	// 2. SharedMod spans two distinct (Repo, File) pairs:
	//    capped-repo (3 kept of 8 -> FileTruncated=true, FileTotalDecls=8)
	//    unlimited-repo (all 5 kept via -1 override -> FileTruncated=false, FileTotalDecls=0).
	sharedMod, err := eng.Module("SharedMod")
	if err != nil {
		t.Fatalf("Module(SharedMod): %v", err)
	}
	if len(sharedMod.Decls) != 8 { // 3 from capped-repo + 5 from unlimited-repo
		t.Fatalf("expected 8 indexed decls in SharedMod (3 capped + 5 unlimited), got %d", len(sharedMod.Decls))
	}
	if !sharedMod.FileTruncated {
		t.Fatalf("expected SharedMod.FileTruncated=true")
	}
	if sharedMod.FileTotalDecls != 13 { // 8 (from capped-repo) + 5 (from unlimited-repo)
		t.Fatalf("expected SharedMod.FileTotalDecls=13 (8+5), got %d", sharedMod.FileTotalDecls)
	}
	wantSharedURL := "https://github.com/org/capped-repo/blob/1111111111111111111111111111111111111111/SharedMod.lean"
	if sharedMod.FileURL != wantSharedURL {
		t.Fatalf("SharedMod.FileURL=%q, want %q", sharedMod.FileURL, wantSharedURL)
	}
	var cappedCount, unlimitedCount int
	for _, d := range sharedMod.Decls {
		switch d.Repo {
		case "org/capped-repo":
			cappedCount++
			if !d.FileTruncated || d.FileTotalDecls != 8 {
				t.Fatalf("capped-repo decl should have FileTruncated=true FileTotalDecls=8, got %+v", d)
			}
		case "org/unlimited-repo":
			unlimitedCount++
			if d.FileTruncated || d.FileTotalDecls != 0 {
				t.Fatalf("unlimited-repo decl (-1 override) should not be truncated, got %+v", d)
			}
		}
	}
	if cappedCount != 3 || unlimitedCount != 5 {
		t.Fatalf("expected 3 capped + 5 unlimited decls, got %d + %d", cappedCount, unlimitedCount)
	}

	// 3. Global unlimited (MaxDeclsPerFile=0) omits max_decls_per_file from Manifest & RepoSummary JSON.
	workUnlimited := filepath.Join(t.TempDir(), "work_unlimited")
	mUnlimited, err := BuildIndex(BuildOptions{
		WorkDir: workUnlimited,
		Workers: 1,
		Sources: []SourceSpec{{
			ID:   "custom-repo",
			Lab:  "LabC",
			Repo: "org/custom-repo",
			Mode: "axiom-paper",
			Dir:  customRepo,
		}},
	})
	if err != nil {
		t.Fatalf("BuildIndex(unlimited): %v", err)
	}
	mRaw, err := json.Marshal(mUnlimited)
	if err != nil {
		t.Fatalf("json.Marshal(manifest): %v", err)
	}
	if strings.Contains(string(mRaw), "max_decls_per_file") {
		t.Fatalf("expected max_decls_per_file omitted when global unlimited, got: %s", string(mRaw))
	}
}

func TestCommitPinnedGitHubURLs_AllSourceModes(t *testing.T) {
	mustWrite := func(root, rel, content string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// 1. deepmind-paperlib
	dmPaperlib := t.TempDir()
	mustWrite(dmPaperlib, "scripts/canonical_l2_taxonomy.json", `{"schema_version":1,"areas":{"Algebra":{}}}`)
	mustWrite(dmPaperlib, "PaperLib/Algebra/Pin.lean", "module\ntheorem paperlib_pin_thm (n : Nat) : n = n := rfl\n")

	// 2. openai-math
	oaiDir := t.TempDir()
	mustWrite(oaiDir, "CONTENTS.md", `<table><tbody><tr><td>**1. Number Theory**</td></tr></tbody><tbody><tr><td>[Pinned OpenAI Manuscript](preprints/001.pdf)<br>An abstract about prime numbers.</td></tr></tbody></table>`)
	mustWrite(oaiDir, "lean/PinOAI.lean", "module\ntheorem oai_pin_thm (n : Nat) : n = n := rfl\n")

	// 3. anthropic-projects
	anthDir := t.TempDir()
	mustWrite(anthDir, "proj1/README.md", "# Anthropic Pinned Project\n\nA self-contained Lean formalization overview.\n")
	mustWrite(anthDir, "proj1/PinAnth.lean", "module\ntheorem anth_pin_thm (n : Nat) : n = n := rfl\n")

	// 4. deepmind-era-papers
	eraDir := t.TempDir()
	mustWrite(eraDir, "arxiv/2501.00001/README.md", "# DeepMind Era Pinned Paper\n\nFormalization overview for era paper.\n")
	mustWrite(eraDir, "arxiv/2501.00001/Main.lean", "module\ntheorem era_pin_thm (n : Nat) : n = n := rfl\n")

	// 5. axiom-paper (default mode)
	axiomDir := t.TempDir()
	mustWrite(axiomDir, "README.md", "# Axiom Pinned Paper\n\nAxiom formalization overview.\n")
	mustWrite(axiomDir, "PinAxiom.lean", "module\ntheorem axiom_pin_thm (n : Nat) : n = n := rfl\n")

	// 6. Empty CommitSHA falls back to Branch ("develop").
	fallbackDir := t.TempDir()
	mustWrite(fallbackDir, "README.md", "# Fallback Branch Paper\n\nOverview for branch fallback.\n")
	mustWrite(fallbackDir, "PinFallback.lean", "module\ntheorem fallback_pin_thm (n : Nat) : n = n := rfl\n")

	const (
		shaPaperlib = "aaaa1111aaaa1111aaaa1111aaaa1111aaaa1111"
		shaOAI      = "bbbb2222bbbb2222bbbb2222bbbb2222bbbb2222"
		shaAnth     = "cccc3333cccc3333cccc3333cccc3333cccc3333"
		shaEra      = "dddd4444dddd4444dddd4444dddd4444dddd4444"
		shaAxiom    = "eeee5555eeee5555eeee5555eeee5555eeee5555"
	)

	workDir := filepath.Join(t.TempDir(), "work")
	if _, err := BuildIndex(BuildOptions{
		WorkDir: workDir,
		Workers: 2,
		Sources: []SourceSpec{
			{ID: "dm-paperlib", Lab: "Google DeepMind", Repo: "google-deepmind/formal-papers", Branch: "main", CommitSHA: shaPaperlib, Mode: "deepmind-paperlib", Dir: dmPaperlib},
			{ID: "oai-math", Lab: "OpenAI", Repo: "openai/math", Branch: "main", CommitSHA: shaOAI, Mode: "openai-math", Dir: oaiDir},
			{ID: "anth-math", Lab: "Anthropic", Repo: "anthropics/formal-math", Branch: "main", CommitSHA: shaAnth, Mode: "anthropic-projects", Dir: anthDir},
			{ID: "dm-era", Lab: "Google DeepMind", Repo: "google-deepmind/formal-papers-2025", Branch: "main", CommitSHA: shaEra, Mode: "deepmind-era-papers", Dir: eraDir},
			{ID: "axiom-p", Lab: "Axiom", Repo: "AxiomMath/pinned-paper", Branch: "main", CommitSHA: shaAxiom, Mode: "axiom-paper", Dir: axiomDir},
			{ID: "fallback-p", Lab: "Fallback", Repo: "org/fallback-paper", Branch: "develop", CommitSHA: "", Mode: "axiom-paper", Dir: fallbackDir},
		},
	}); err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}

	eng, err := OpenEngine(workDir)
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer func() { _ = eng.Close() }()

	browse, err := eng.Search(SearchQuery{Limit: 50})
	if err != nil {
		t.Fatalf("Search(browse): %v", err)
	}
	urlByShort := make(map[string]string, len(browse.Hits))
	for _, h := range browse.Hits {
		urlByShort[h.Short] = h.URL
	}

	wantSubstrings := map[string]string{
		"paperlib_pin_thm":          "https://github.com/google-deepmind/formal-papers/blob/" + shaPaperlib + "/PaperLib/Algebra/Pin.lean#L",
		"Pinned OpenAI Manuscript":  "https://github.com/openai/math/blob/" + shaOAI + "/preprints/001.pdf",
		"oai_pin_thm":               "https://github.com/openai/math/blob/" + shaOAI + "/lean/PinOAI.lean#L",
		"Anthropic Pinned Project":  "https://github.com/anthropics/formal-math/blob/" + shaAnth + "/proj1/README.md",
		"anth_pin_thm":              "https://github.com/anthropics/formal-math/blob/" + shaAnth + "/proj1/PinAnth.lean#L",
		"DeepMind Era Pinned Paper": "https://github.com/google-deepmind/formal-papers-2025/blob/" + shaEra + "/arxiv/2501.00001/README.md",
		"era_pin_thm":               "https://github.com/google-deepmind/formal-papers-2025/blob/" + shaEra + "/arxiv/2501.00001/Main.lean#L",
		"Axiom Pinned Paper":        "https://github.com/AxiomMath/pinned-paper/blob/" + shaAxiom + "/README.md",
		"axiom_pin_thm":             "https://github.com/AxiomMath/pinned-paper/blob/" + shaAxiom + "/PinAxiom.lean#L",
		"Fallback Branch Paper":     "https://github.com/org/fallback-paper/blob/develop/README.md",
		"fallback_pin_thm":          "https://github.com/org/fallback-paper/blob/develop/PinFallback.lean#L",
	}
	for short, wantPrefix := range wantSubstrings {
		got, ok := urlByShort[short]
		if !ok {
			t.Fatalf("missing indexed decl %q; available shorts: %v", short, urlByShort)
		}
		if !strings.HasPrefix(got, wantPrefix) {
			t.Errorf("URL for %q = %q, want prefix %q", short, got, wantPrefix)
		}
		if strings.Contains(got, "/blob/main/") {
			t.Errorf("URL for %q unexpectedly contains mutable /blob/main/: %q", short, got)
		}
	}
}
