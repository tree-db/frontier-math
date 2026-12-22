package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/snissn/frontier-math/tools/internal/searchdb"
)

type testFixture struct {
	dbDir    string
	outDir   string
	packPath string
	manifest *searchdb.Manifest
}

func setupTestIndex(t *testing.T) testFixture {
	t.Helper()

	gdmRepo := filepath.Join(t.TempDir(), "gdm-paperlib")
	anthRepo := filepath.Join(t.TempDir(), "anth-era")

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

	mustWrite(gdmRepo, "scripts/canonical_l2_taxonomy.json", `{
  "schema_version": 1,
  "areas": {"Algebra": {}, "Topology": {}}
}`)

	mustWrite(gdmRepo, "PaperLib/Algebra/Lie/Bialgebra.lean", `module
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

	mustWrite(gdmRepo, "PaperLib/Topology/MetricSpace/Complete.lean", `module
namespace PaperLib.Topology.MetricSpace

/-- A complete metric space carrier. -/
class CompleteSpace (X : Type*) where
  complete : True

/-- Banach fixed point theorem. -/
lemma banach_fixed_point (X : Type*) : True := trivial

end PaperLib.Topology.MetricSpace
`)

	mustWrite(gdmRepo, "annotations/PaperLib/Algebra/Lie/Bialgebra.jsonl",
		`{"relation":"exactMatch","object":[{"location":{"module":"PaperLib.Algebra.Lie.Bialgebra"}}],"subject":[{"uri":"https://doi.org/10.1007/drinfeld","citation":{"title":"Quantum Groups and Lie Bialgebras","author":[{"family":"Drinfeld","given":"Vladimir"},{"family":"Kontsevich","given":"Maxim"}],"issued":{"date-parts":[[1987]]},"DOI":"10.1007/drinfeld"}}]}
`)

	mustWrite(anthRepo, "arxiv/2501.00001/formalization.yaml", `sources:
  - title: "Spectral Gaps and Corrections"
    authors:
      - "Ikuya Kaneko"
      - "Peter Sarnak"
    year: 2025
    arxiv: "2501.00001"
`)

	mustWrite(anthRepo, "arxiv/2501.00001/README.md", `# Spectral Gaps and Corrections

## Formalization Notes
Minor correction: hypothesis x > 0 was strengthened to x >= 1 in the amended Lean statement.
`)

	mustWrite(anthRepo, "arxiv/2501.00001/Main.lean", `namespace SpectralGap

/-- Main spectral gap bound theorem. -/
theorem spectral_gap_bound (n : Nat) : n = n := rfl

end SpectralGap
`)

	dbDir := filepath.Join(t.TempDir(), "workdb")
	outDir := filepath.Join(t.TempDir(), "packout")

	manifest, err := searchdb.BuildIndex(searchdb.BuildOptions{
		WorkDir:   dbDir,
		CommitSHA: "abcdef1234567890",
		Workers:   2,
		Sources: []searchdb.SourceSpec{
			{
				ID:     "gdm-paperlib",
				Lab:    "Google DeepMind",
				Repo:   "google-deepmind/formal-papers",
				Branch: "main",
				Mode:   "deepmind-paperlib",
				Dir:    gdmRepo,
			},
			{
				ID:     "anth-era",
				Lab:    "Anthropic",
				Repo:   "anthropic/formal-math-demo",
				Branch: "main",
				Mode:   "deepmind-era-papers",
				Dir:    anthRepo,
			},
		},
	})
	if err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}

	packed, err := searchdb.PrepareAndPack(context.Background(), dbDir, outDir, manifest, searchdb.DefaultMaxPackMB)
	if err != nil {
		t.Fatalf("PackDir: %v", err)
	}

	return testFixture{
		dbDir:    dbDir,
		outDir:   outDir,
		packPath: filepath.Join(outDir, packed.PackFile),
		manifest: packed,
	}
}

func TestOpenEngine_Errors(t *testing.T) {
	fx := setupTestIndex(t)
	ctx := context.Background()

	// None of --db, --pack, --remote.
	if _, _, err := openEngine(ctx, "", "", "", ""); err == nil {
		t.Fatal("expected error when none of --db, --pack, --remote is given")
	}

	// Both --db and --pack.
	if _, _, err := openEngine(ctx, fx.dbDir, fx.packPath, "", ""); err == nil {
		t.Fatal("expected error when both --db and --pack are given")
	}

	// Both --db and --remote.
	if _, _, err := openEngine(ctx, fx.dbDir, "", "https://math.treedb.dev/release/v1/manifest.json", ""); err == nil {
		t.Fatal("expected error when both --db and --remote are given")
	}

	// Both --pack and --remote.
	if _, _, err := openEngine(ctx, "", fx.packPath, "https://math.treedb.dev/release/v1/manifest.json", ""); err == nil {
		t.Fatal("expected error when both --pack and --remote are given")
	}

	// Nonexistent --db directory.
	if _, _, err := openEngine(ctx, filepath.Join(t.TempDir(), "does-not-exist"), "", "", ""); err == nil {
		t.Fatal("expected error when --db does not exist")
	}

	// Regular file passed to --db.
	regularFile := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(regularFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := openEngine(ctx, regularFile, "", "", ""); err == nil {
		t.Fatal("expected error when --db is a regular file")
	}

	// Nonexistent --pack archive.
	if _, _, err := openEngine(ctx, "", filepath.Join(t.TempDir(), "missing.tar.gz"), "", ""); err == nil {
		t.Fatal("expected error when --pack does not exist")
	}
}

func TestCLI_Query_DBAndPackParity(t *testing.T) {
	fx := setupTestIndex(t)

	var outDB, errDB bytes.Buffer
	if err := run([]string{"query", "--db", fx.dbDir, "--q", "bialgebra"}, &outDB, &errDB); err != nil {
		t.Fatalf("query --db failed: %v (stderr=%s)", err, errDB.String())
	}
	var resDB searchdb.SearchResult
	if err := json.Unmarshal(outDB.Bytes(), &resDB); err != nil {
		t.Fatalf("unmarshal --db output: %v\nraw:\n%s", err, outDB.String())
	}
	if resDB.Total == 0 || len(resDB.Hits) == 0 {
		t.Fatalf("expected bialgebra hits via --db, got %+v", resDB)
	}

	var outPack, errPack bytes.Buffer
	if err := run([]string{"query", "--pack", fx.packPath, "--q", "bialgebra"}, &outPack, &errPack); err != nil {
		t.Fatalf("query --pack failed: %v (stderr=%s)", err, errPack.String())
	}
	var resPack searchdb.SearchResult
	if err := json.Unmarshal(outPack.Bytes(), &resPack); err != nil {
		t.Fatalf("unmarshal --pack output: %v\nraw:\n%s", err, outPack.String())
	}
	if resPack.Total != resDB.Total || len(resPack.Hits) != len(resDB.Hits) {
		t.Fatalf("db vs pack mismatch: db=(total=%d, hits=%d) pack=(total=%d, hits=%d)",
			resDB.Total, len(resDB.Hits), resPack.Total, len(resPack.Hits))
	}
	if resPack.Hits[0].ID != resDB.Hits[0].ID || resPack.Hits[0].Short != "LieBialgebra" {
		t.Fatalf("unexpected top hit: db=%+v pack=%+v", resDB.Hits[0], resPack.Hits[0])
	}
}

func TestCLI_Query_FiltersAndValidation(t *testing.T) {
	fx := setupTestIndex(t)

	// --subarea without --area must fail with a clear error.
	var out, errBuf bytes.Buffer
	err := run([]string{"query", "--db", fx.dbDir, "--subarea", "Lie"}, &out, &errBuf)
	if err == nil || !strings.Contains(err.Error(), "--subarea requires --area") {
		t.Fatalf("expected '--subarea requires --area' error, got %v", err)
	}

	// Mutually exclusive --db and --pack must fail.
	err = run([]string{"query", "--db", fx.dbDir, "--pack", fx.packPath}, &out, &errBuf)
	if err == nil {
		t.Fatal("expected error when both --db and --pack are passed to query")
	}

	// Neither --db nor --pack must fail.
	err = run([]string{"query", "--q", "bialgebra"}, &out, &errBuf)
	if err == nil {
		t.Fatal("expected error when neither --db nor --pack is passed to query")
	}

	// --area + --subarea filter.
	out.Reset()
	errBuf.Reset()
	if err := run([]string{"query", "--db", fx.dbDir, "--area", "Algebra", "--subarea", "Lie"}, &out, &errBuf); err != nil {
		t.Fatalf("query --area Algebra --subarea Lie failed: %v", err)
	}
	var subRes searchdb.SearchResult
	if err := json.Unmarshal(out.Bytes(), &subRes); err != nil {
		t.Fatalf("unmarshal subarea result: %v", err)
	}
	if subRes.Total != 3 {
		t.Fatalf("expected 3 hits in Algebra/Lie, got %d (%+v)", subRes.Total, subRes.Hits)
	}
	for _, h := range subRes.Hits {
		if h.Area != "Algebra" || h.Subarea != "Lie" {
			t.Fatalf("hit outside Algebra/Lie: %+v", h)
		}
	}

	// --lab filter.
	out.Reset()
	errBuf.Reset()
	if err := run([]string{"query", "--db", fx.dbDir, "--lab", "Anthropic"}, &out, &errBuf); err != nil {
		t.Fatalf("query --lab Anthropic failed: %v", err)
	}
	var labRes searchdb.SearchResult
	if err := json.Unmarshal(out.Bytes(), &labRes); err != nil {
		t.Fatalf("unmarshal lab result: %v", err)
	}
	if labRes.Total == 0 {
		t.Fatalf("expected Anthropic hits, got 0")
	}
	for _, h := range labRes.Hits {
		if h.Lab != "Anthropic" {
			t.Fatalf("expected lab=Anthropic, got %+v", h)
		}
	}

	// --repo filter.
	out.Reset()
	errBuf.Reset()
	if err := run([]string{"query", "--db", fx.dbDir, "--repo", "google-deepmind/formal-papers"}, &out, &errBuf); err != nil {
		t.Fatalf("query --repo failed: %v", err)
	}
	var repoRes searchdb.SearchResult
	if err := json.Unmarshal(out.Bytes(), &repoRes); err != nil {
		t.Fatalf("unmarshal repo result: %v", err)
	}
	if repoRes.Total != 5 {
		t.Fatalf("expected 5 hits in google-deepmind/formal-papers, got %d", repoRes.Total)
	}
	for _, h := range repoRes.Hits {
		if h.Repo != "google-deepmind/formal-papers" {
			t.Fatalf("expected repo=google-deepmind/formal-papers, got %+v", h)
		}
	}

	// --corrections filter.
	out.Reset()
	errBuf.Reset()
	if err := run([]string{"query", "--db", fx.dbDir, "--corrections"}, &out, &errBuf); err != nil {
		t.Fatalf("query --corrections failed: %v", err)
	}
	var corrRes searchdb.SearchResult
	if err := json.Unmarshal(out.Bytes(), &corrRes); err != nil {
		t.Fatalf("unmarshal corrections result: %v", err)
	}
	if corrRes.Total == 0 {
		t.Fatalf("expected correction hits, got 0")
	}
	for _, h := range corrRes.Hits {
		if !h.HasCorrection {
			t.Fatalf("expected HasCorrection=true, got %+v", h)
		}
	}

	// --semantic flag accepted cleanly.
	out.Reset()
	errBuf.Reset()
	if err := run([]string{"query", "--db", fx.dbDir, "--q", "spectral", "--semantic", "--limit", "5"}, &out, &errBuf); err != nil {
		t.Fatalf("query --semantic failed: %v", err)
	}
	var semRes searchdb.SearchResult
	if err := json.Unmarshal(out.Bytes(), &semRes); err != nil {
		t.Fatalf("unmarshal semantic result: %v", err)
	}
	if semRes.Total == 0 {
		t.Fatalf("expected spectral hits with --semantic, got 0")
	}

	// --mega, --carriers, --kind, --sort, --limit, --offset.
	out.Reset()
	errBuf.Reset()
	if err := run([]string{"query", "--db", fx.dbDir, "--mega"}, &out, &errBuf); err != nil {
		t.Fatalf("query --mega failed: %v", err)
	}
	var megaRes searchdb.SearchResult
	if err := json.Unmarshal(out.Bytes(), &megaRes); err != nil {
		t.Fatalf("unmarshal mega result: %v", err)
	}
	if megaRes.Total != 1 || megaRes.Hits[0].Short != "kac_roan_wakimoto_minimal_qhr" {
		t.Fatalf("unexpected --mega result: %+v", megaRes)
	}
}

func TestCLI_DetailSubcommands(t *testing.T) {
	fx := setupTestIndex(t)

	// 1. stats (--db and --pack).
	var out, errBuf bytes.Buffer
	if err := run([]string{"stats", "--db", fx.dbDir}, &out, &errBuf); err != nil {
		t.Fatalf("stats --db failed: %v", err)
	}
	var statsDB searchdb.StatsResult
	if err := json.Unmarshal(out.Bytes(), &statsDB); err != nil {
		t.Fatalf("unmarshal stats: %v", err)
	}
	if statsDB.Manifest.TotalDecls != fx.manifest.TotalDecls || statsDB.Manifest.TotalDecls < 6 {
		t.Fatalf("unexpected stats TotalDecls=%d want=%d", statsDB.Manifest.TotalDecls, fx.manifest.TotalDecls)
	}

	out.Reset()
	errBuf.Reset()
	if err := run([]string{"stats", "--pack", fx.packPath}, &out, &errBuf); err != nil {
		t.Fatalf("stats --pack failed: %v", err)
	}
	var statsPack searchdb.StatsResult
	if err := json.Unmarshal(out.Bytes(), &statsPack); err != nil {
		t.Fatalf("unmarshal stats --pack: %v", err)
	}
	if statsPack.Manifest.TotalDecls != statsDB.Manifest.TotalDecls {
		t.Fatalf("stats mismatch: db=%d pack=%d", statsDB.Manifest.TotalDecls, statsPack.Manifest.TotalDecls)
	}

	// 2. module (existing + missing non-zero error).
	out.Reset()
	errBuf.Reset()
	if err := run([]string{"module", "--db", fx.dbDir, "--name", "PaperLib.Algebra.Lie.Bialgebra"}, &out, &errBuf); err != nil {
		t.Fatalf("module failed: %v", err)
	}
	var modRes searchdb.ModuleResult
	if err := json.Unmarshal(out.Bytes(), &modRes); err != nil {
		t.Fatalf("unmarshal module: %v", err)
	}
	if len(modRes.Decls) != 3 {
		t.Fatalf("expected 3 decls in Bialgebra module, got %d", len(modRes.Decls))
	}

	out.Reset()
	errBuf.Reset()
	err := run([]string{"module", "--db", fx.dbDir, "--name", "No.Such.Module"}, &out, &errBuf)
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected non-zero 'not found' error for missing module, got %v", err)
	}

	// 3. decl (valid ID + invalid IDs).
	validID := modRes.Decls[0].ID
	out.Reset()
	errBuf.Reset()
	if err := run([]string{"decl", "--db", fx.dbDir, "--id", strconv.FormatUint(uint64(validID), 10)}, &out, &errBuf); err != nil {
		t.Fatalf("decl --id %d failed: %v", validID, err)
	}
	var declRes searchdb.DeclDetailResult
	if err := json.Unmarshal(out.Bytes(), &declRes); err != nil {
		t.Fatalf("unmarshal decl: %v", err)
	}
	if declRes.Decl.ID != validID || len(declRes.ModuleDecls) != 3 {
		t.Fatalf("unexpected decl detail: %+v", declRes)
	}

	for _, badID := range []string{"", "0", "-1", "4294967296", "999999999999999999999", "notanint"} {
		args := []string{"decl", "--db", fx.dbDir}
		if badID != "" {
			args = append(args, "--id", badID)
		}
		if err := run(args, &out, &errBuf); err == nil {
			t.Fatalf("expected error for decl --id %q, got nil", badID)
		}
	}

	// 4. paper (valid ID from decl's refs + invalid/empty ID).
	if len(declRes.Decl.Refs) == 0 || declRes.Decl.Refs[0].PaperID == "" {
		t.Fatalf("expected PaperID on decl ref, got %+v", declRes.Decl.Refs)
	}
	paperID := declRes.Decl.Refs[0].PaperID
	out.Reset()
	errBuf.Reset()
	if err := run([]string{"paper", "--db", fx.dbDir, "--id", paperID, "--limit", "10"}, &out, &errBuf); err != nil {
		t.Fatalf("paper --id %s failed: %v", paperID, err)
	}
	var paperRes searchdb.PaperDetailResult
	if err := json.Unmarshal(out.Bytes(), &paperRes); err != nil {
		t.Fatalf("unmarshal paper: %v", err)
	}
	if paperRes.Paper.ID != paperID || len(paperRes.Decls) == 0 {
		t.Fatalf("unexpected paper detail: %+v", paperRes)
	}

	if err := run([]string{"paper", "--db", fx.dbDir}, &out, &errBuf); err == nil {
		t.Fatal("expected error for paper without --id")
	}
	if err := run([]string{"paper", "--db", fx.dbDir, "--id", "p_0000000000"}, &out, &errBuf); err == nil {
		t.Fatal("expected error for unknown paper --id")
	}

	// 5. authors directory.
	out.Reset()
	errBuf.Reset()
	if err := run([]string{"authors", "--db", fx.dbDir, "--q", "kaneko", "--limit", "10", "--offset", "0"}, &out, &errBuf); err != nil {
		t.Fatalf("authors failed: %v", err)
	}
	var authorsRes searchdb.AuthorsDirectoryResult
	if err := json.Unmarshal(out.Bytes(), &authorsRes); err != nil {
		t.Fatalf("unmarshal authors: %v", err)
	}
	if authorsRes.Total != 1 || len(authorsRes.Authors) != 1 || authorsRes.Authors[0].Norm != "ikuya kaneko" {
		t.Fatalf("unexpected authors result: %+v", authorsRes)
	}

	// 6. author detail (--norm).
	out.Reset()
	errBuf.Reset()
	if err := run([]string{"author", "--db", fx.dbDir, "--norm", "ikuya kaneko"}, &out, &errBuf); err != nil {
		t.Fatalf("author --norm failed: %v", err)
	}
	var authorRes searchdb.AuthorDetailResult
	if err := json.Unmarshal(out.Bytes(), &authorRes); err != nil {
		t.Fatalf("unmarshal author: %v", err)
	}
	if authorRes.Author.Norm != "ikuya kaneko" || len(authorRes.Author.Coauthors) != 1 || authorRes.Author.Coauthors[0].Norm != "peter sarnak" {
		t.Fatalf("unexpected author detail: %+v", authorRes)
	}

	if err := run([]string{"author", "--db", fx.dbDir}, &out, &errBuf); err == nil {
		t.Fatal("expected error for author without --norm")
	}
	if err := run([]string{"author", "--db", fx.dbDir, "--norm", "nobody here"}, &out, &errBuf); err == nil {
		t.Fatal("expected error for unknown author --norm")
	}
}

func addSemanticFixture(t *testing.T, fx testFixture) {
	t.Helper()
	const dims = 32
	const token = "bialgebra"
	vector := bytes.Repeat([]byte{22}, dims)
	dir := t.TempDir()

	vocab := binary.LittleEndian.AppendUint32([]byte("PVOC"), dims)
	vocab = binary.LittleEndian.AppendUint32(vocab, 1)
	vocab = binary.LittleEndian.AppendUint16(vocab, uint16(len(token)))
	vocab = append(vocab, token...)
	vocab = append(vocab, vector...)

	docs := binary.LittleEndian.AppendUint32([]byte("PDOC"), dims)
	docs = binary.LittleEndian.AppendUint32(docs, uint32(fx.manifest.TotalDecls))
	for id := uint32(1); id <= uint32(fx.manifest.TotalDecls); id++ {
		docs = binary.LittleEndian.AppendUint32(docs, id)
		docs = append(docs, vector...)
	}

	vocabFile := filepath.Join(dir, "vocab.bin")
	docsFile := filepath.Join(dir, "docs.bin")
	if err := os.WriteFile(vocabFile, vocab, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(docsFile, docs, 0600); err != nil {
		t.Fatal(err)
	}
	if err := runEmbedImport([]string{"--work-dir", fx.dbDir, "--vocab-bin", vocabFile, "--docs-bin", docsFile, "--model", "fixture-32d", "--out", fx.outDir}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
}

func TestCLI_RemoteAndMCPSubcommand(t *testing.T) {
	fx := setupTestIndex(t)
	addSemanticFixture(t, fx)
	t.Run("legacy", func(t *testing.T) {
		testCLIRemoteAndMCPSubcommand(t, fx, fx.outDir)
	})
	t.Run("canonical", func(t *testing.T) {
		testCLIRemoteAndMCPSubcommand(t, fx, filepath.Join(fx.outDir, searchdb.RemoteSnapshotDir))
	})
}

func testCLIRemoteAndMCPSubcommand(t *testing.T, fx testFixture, releaseDir string) {
	t.Helper()

	const mountPrefix = "/subpath/release/"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, mountPrefix) {
			http.NotFound(w, r)
			return
		}
		rel := strings.TrimPrefix(r.URL.Path, mountPrefix)
		http.ServeFile(w, r, filepath.Join(releaseDir, filepath.FromSlash(rel)))
	}))
	defer srv.Close()

	manifestURL := srv.URL + mountPrefix + "manifest.json"
	cacheDir := filepath.Join(t.TempDir(), "remote-cache")

	// 1. query --remote
	var out, errBuf bytes.Buffer
	if err := run([]string{"query", "--remote", manifestURL, "--cache-dir", cacheDir, "--q", "bialgebra", "--semantic"}, &out, &errBuf); err != nil {
		t.Fatalf("query --remote failed: %v (stderr=%s)", err, errBuf.String())
	}
	var qRes searchdb.SearchResult
	if err := json.Unmarshal(out.Bytes(), &qRes); err != nil {
		t.Fatalf("unmarshal query --remote: %v", err)
	}
	if qRes.Total == 0 || qRes.Hits[0].Short != "LieBialgebra" || qRes.SearchMode != "hybrid" {
		t.Fatalf("unexpected query --remote result: %+v", qRes)
	}

	// 2. stats --remote
	out.Reset()
	errBuf.Reset()
	if err := run([]string{"stats", "--remote", manifestURL, "--cache-dir", cacheDir}, &out, &errBuf); err != nil {
		t.Fatalf("stats --remote failed: %v", err)
	}
	var statsRes searchdb.StatsResult
	if err := json.Unmarshal(out.Bytes(), &statsRes); err != nil {
		t.Fatalf("unmarshal stats --remote: %v", err)
	}
	if statsRes.Manifest.TotalDecls != fx.manifest.TotalDecls {
		t.Fatalf("stats --remote mismatch: got %d want %d", statsRes.Manifest.TotalDecls, fx.manifest.TotalDecls)
	}

	// 3. module --remote & author --remote
	out.Reset()
	errBuf.Reset()
	if err := run([]string{"module", "--remote", manifestURL, "--cache-dir", cacheDir, "--name", "PaperLib.Algebra.Lie.Bialgebra"}, &out, &errBuf); err != nil {
		t.Fatalf("module --remote failed: %v", err)
	}
	var modRes searchdb.ModuleResult
	if err := json.Unmarshal(out.Bytes(), &modRes); err != nil || len(modRes.Decls) != 3 {
		t.Fatalf("unexpected module --remote result: %+v (err=%v)", modRes, err)
	}

	out.Reset()
	errBuf.Reset()
	if err := run([]string{"author", "--remote", manifestURL, "--cache-dir", cacheDir, "--norm", "ikuya kaneko"}, &out, &errBuf); err != nil {
		t.Fatalf("author --remote failed: %v", err)
	}
	var authorRes searchdb.AuthorDetailResult
	if err := json.Unmarshal(out.Bytes(), &authorRes); err != nil || authorRes.Author.Norm != "ikuya kaneko" {
		t.Fatalf("unexpected author --remote result: %+v (err=%v)", authorRes, err)
	}

	// 4. Mutual exclusivity checks
	if err := run([]string{"query", "--db", fx.dbDir, "--remote", manifestURL}, &out, &errBuf); err == nil {
		t.Fatal("expected error when both --db and --remote are passed to query")
	}
	if err := runWithStdin([]string{"mcp", "--db", fx.dbDir, "--remote", manifestURL}, strings.NewReader(""), &out, &errBuf); err == nil {
		t.Fatal("expected error when both --db and --remote are passed to mcp")
	}

	// 5. mcp --remote stdio session
	mcpInput := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":"q1","method":"tools/call","params":{"name":"frontier_math_search","arguments":{"q":"bialgebra","limit":5,"semantic":true}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"frontier_math_stats","arguments":{}}}`,
	}, "\n") + "\n"

	out.Reset()
	errBuf.Reset()
	if err := runWithStdin([]string{"mcp", "--remote", manifestURL, "--cache-dir", cacheDir}, strings.NewReader(mcpInput), &out, &errBuf); err != nil {
		t.Fatalf("mcp --remote failed: %v (stderr=%s)", err, errBuf.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 JSON-RPC response lines from mcp --remote, got %d:\n%s", len(lines), out.String())
	}
	var mcpSearchResp struct {
		ID     json.RawMessage `json:"id"`
		Result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &mcpSearchResp); err != nil {
		t.Fatalf("unmarshal mcp search response: %v\nraw=%s", err, lines[1])
	}
	if string(mcpSearchResp.ID) != `"q1"` || mcpSearchResp.Result.IsError || len(mcpSearchResp.Result.Content) != 1 {
		t.Fatalf("unexpected mcp search response: %+v", mcpSearchResp)
	}
	var mcpSearch searchdb.SearchResult
	if err := json.Unmarshal([]byte(mcpSearchResp.Result.Content[0].Text), &mcpSearch); err != nil {
		t.Fatalf("unmarshal mcp search payload: %v", err)
	}
	if mcpSearch.Total != qRes.Total || len(mcpSearch.Hits) == 0 || mcpSearch.Hits[0].Short != qRes.Hits[0].Short || mcpSearch.SearchMode != qRes.SearchMode {
		t.Fatalf("expected LieBialgebra in mcp search result, got %+v", mcpSearch)
	}

	var mcpStatsResp struct {
		ID     json.RawMessage `json:"id"`
		Result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &mcpStatsResp); err != nil {
		t.Fatalf("unmarshal mcp stats response: %v\nraw=%s", err, lines[2])
	}
	if string(mcpStatsResp.ID) != "2" || mcpStatsResp.Result.IsError || len(mcpStatsResp.Result.Content) != 1 {
		t.Fatalf("unexpected mcp stats response: %+v", mcpStatsResp)
	}
	var mcpStats searchdb.StatsResult
	if err := json.Unmarshal([]byte(mcpStatsResp.Result.Content[0].Text), &mcpStats); err != nil {
		t.Fatalf("unmarshal mcp stats payload: %v", err)
	}
	if mcpStats.Manifest.TotalDecls != fx.manifest.TotalDecls {
		t.Fatalf("unexpected mcp stats total_decls=%d want=%d", mcpStats.Manifest.TotalDecls, fx.manifest.TotalDecls)
	}

	// 6. mcp --db stdio session
	out.Reset()
	errBuf.Reset()
	if err := runWithStdin([]string{"mcp", "--db", fx.dbDir}, strings.NewReader(`{"jsonrpc":"2.0","id":"p","method":"ping"}`+"\n"), &out, &errBuf); err != nil {
		t.Fatalf("mcp --db failed: %v", err)
	}
	if !strings.Contains(out.String(), `"id":"p"`) {
		t.Fatalf("unexpected mcp --db ping output: %s", out.String())
	}
}

func TestSkillMD_StaticContract(t *testing.T) {
	skillPath := filepath.Join("..", "..", "web", "SKILL.md")
	raw, err := os.ReadFile(skillPath)
	if err != nil {
		t.Fatalf("read %s: %v", skillPath, err)
	}
	content := string(raw)

	// 1. YAML frontmatter contract.
	if !strings.HasPrefix(content, "---\n") {
		t.Fatalf("SKILL.md must begin with YAML frontmatter")
	}
	if !strings.Contains(content, "\nname: frontier-math-treedb\n") {
		t.Fatalf("SKILL.md frontmatter missing 'name: frontier-math-treedb'")
	}
	if !strings.Contains(content, "\ndescription: ") {
		t.Fatalf("SKILL.md frontmatter missing 'description:'")
	}

	// 2. Manifest stats markers present and ordered.
	startIdx := strings.Index(content, "<!-- MANIFEST_STATS:START -->")
	endIdx := strings.Index(content, "<!-- MANIFEST_STATS:END -->")
	if startIdx < 0 || endIdx < 0 || endIdx <= startIdx {
		t.Fatalf("SKILL.md missing valid MANIFEST_STATS markers (start=%d end=%d)", startIdx, endIdx)
	}

	// 3. Broken mcp-remote against static manifest.json must be removed.
	if strings.Contains(content, "mcp-remote") {
		t.Fatalf("SKILL.md must not contain broken mcp-remote configuration")
	}

	// 4. Must not reference @latest (tools/v* tags are not cut per release).
	if strings.Contains(content, "tools/treedb-index@latest") {
		t.Fatalf("SKILL.md must use @main (or local build), not @latest")
	}

	// 5. Streaming MCP & --remote documentation contract.
	if !strings.Contains(content, "treedb-index mcp --remote https://math.treedb.dev/release/v1/manifest.json") {
		t.Fatalf("SKILL.md must document 'treedb-index mcp --remote https://math.treedb.dev/release/v1/manifest.json'")
	}
	if !strings.Contains(content, `"mcpServers"`) || !strings.Contains(content, `"frontier-math-treedb"`) {
		t.Fatalf("SKILL.md must include mcp_config.json snippet for frontier-math-treedb")
	}

	// 6. Static CLI contract: every treedb-index command in fenced code blocks
	// must reference only supported subcommands and flags.
	allowedFlags := map[string]map[string]bool{
		"mcp": {
			"--remote": true, "--db": true, "--pack": true, "--cache-dir": true,
		},
		"query": {
			"--db": true, "--pack": true, "--remote": true, "--cache-dir": true,
			"--q": true, "--lab": true, "--repo": true,
			"--area": true, "--subarea": true, "--kind": true, "--mega": true,
			"--carriers": true, "--corrections": true, "--semantic": true,
			"--sort": true, "--limit": true, "--offset": true,
		},
		"decl":    {"--db": true, "--pack": true, "--remote": true, "--cache-dir": true, "--id": true},
		"module":  {"--db": true, "--pack": true, "--remote": true, "--cache-dir": true, "--name": true},
		"paper":   {"--db": true, "--pack": true, "--remote": true, "--cache-dir": true, "--id": true, "--limit": true},
		"authors": {"--db": true, "--pack": true, "--remote": true, "--cache-dir": true, "--q": true, "--limit": true, "--offset": true},
		"author":  {"--db": true, "--pack": true, "--remote": true, "--cache-dir": true, "--norm": true},
		"stats":   {"--db": true, "--pack": true, "--remote": true, "--cache-dir": true},
		"verify":  {"--pack": true, "--max-pack-mb": true},
		"build": {
			"--repo": true, "--sources-json": true, "--out": true, "--work-dir": true,
			"--commit": true, "--max-pack-mb": true, "--max-decls-per-file": true,
			"--semantic-docs-out": true, "--no-pack": true,
		},
		"embed-import": {
			"--work-dir": true, "--vocab-bin": true, "--docs-bin": true,
			"--model": true, "--out": true, "--max-pack-mb": true,
		},
	}

	codeBlockRe := regexp.MustCompile("(?s)```(?:sh|bash|shell)?\\n(.*?)\\n```")
	flagRe := regexp.MustCompile(`--[a-z][a-z0-9-]*`)
	cmdStartRe := regexp.MustCompile(`(?:^|\s)(?:go\s+run\s+\S+/treedb-index\S*|treedb-index)\s+([a-z][a-z0-9-]*)`)

	blocks := codeBlockRe.FindAllStringSubmatch(content, -1)
	checkedCmds := 0
	for _, blk := range blocks {
		// Join backslash-continued lines into logical commands.
		joined := strings.ReplaceAll(blk[1], "\\\n", " ")
		for _, rawLine := range strings.Split(joined, "\n") {
			line := strings.TrimSpace(rawLine)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			m := cmdStartRe.FindStringSubmatchIndex(line)
			if m == nil {
				continue
			}
			subcmd := line[m[2]:m[3]]
			validFlags, ok := allowedFlags[subcmd]
			if !ok {
				t.Fatalf("SKILL.md invokes unsupported treedb-index subcommand %q in line: %s", subcmd, line)
			}
			rest := line[m[3]:]
			for _, fl := range flagRe.FindAllString(rest, -1) {
				if !validFlags[fl] {
					t.Fatalf("SKILL.md invokes unsupported flag %q for subcommand %q in line: %s", fl, subcmd, line)
				}
			}
			checkedCmds++
		}
	}
	if checkedCmds < 5 {
		t.Fatalf("expected SKILL.md to document at least 5 treedb-index CLI commands, found %d", checkedCmds)
	}
}

func TestPreparationFailsBeforeEitherPack(t *testing.T) {
	fx := setupTestIndex(t)
	d, err := searchdb.OpenForBuild(fx.dbDir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	out := filepath.Join(t.TempDir(), "unpublished")
	if _, err := searchdb.PrepareAndPack(context.Background(), fx.dbDir, out, fx.manifest, searchdb.DefaultMaxPackMB); err == nil {
		t.Fatal("prepared active writer")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("created output on failure: %v", err)
	}
}

func TestDirectBuildPreparesOnlyForPublication(t *testing.T) {
	repo := t.TempDir()
	dir := filepath.Join(repo, "PaperLib", "Algebra")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Example.lean"), []byte("theorem algebra_example : True := trivial\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, workOnly := range []bool{true, false} {
		out := filepath.Join(t.TempDir(), "out")
		args := []string{"--repo", repo, "--work-dir", t.TempDir(), "--out", out}
		if workOnly {
			args = append(args, "--no-pack")
		}
		if err := runBuild(args, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		if workOnly {
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Fatalf("work-only build created output: %v", err)
			}
			continue
		}
		for _, f := range []string{searchdb.DefaultPackFileName, filepath.Join(searchdb.RemoteSnapshotDir, "manifest.json")} {
			if _, err := os.Stat(filepath.Join(out, f)); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestCLI_StatsConfigPropagation(t *testing.T) {
	fx := setupTestIndex(t)

	// Default config metadata exposed cleanly via objsearch.
	var out, errBuf bytes.Buffer
	if err := run([]string{"stats", "--db", fx.dbDir}, &out, &errBuf); err != nil {
		t.Fatalf("stats default config failed: %v", err)
	}
	var defaultStats searchdb.StatsResult
	if err := json.Unmarshal(out.Bytes(), &defaultStats); err != nil {
		t.Fatalf("unmarshal default stats: %v", err)
	}
	if defaultStats.Config == nil || defaultStats.Config.ID != "frontier-math" {
		t.Fatalf("expected default objsearch config frontier-math, got %+v", defaultStats.Config)
	}

	// Custom search.config.json (web envelope format) propagates to CLI stats output.
	cfgPath := filepath.Join(t.TempDir(), "search.config.json")
	customCfg := `{
		"schemaVersion": 1,
		"id": "bio-atlas",
		"storeName": "bio-v1",
		"branding": {
			"shortName": "Bio Atlas",
			"description": "Custom bio corpus search."
		},
		"urls": {
			"site": "https://bio.example.org",
			"repo": "https://github.com/example/bio-atlas",
			"manifest": "https://bio.example.org/release/v1/manifest.json"
		},
		"facets": {
			"area": "Topics"
		},
		"tabs": {
			"areas": "Topics"
		}
	}`
	if err := os.WriteFile(cfgPath, []byte(customCfg), 0o600); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	errBuf.Reset()
	if err := run([]string{"stats", "--db", fx.dbDir, "--config", cfgPath}, &out, &errBuf); err != nil {
		t.Fatalf("stats --config failed: %v", err)
	}
	var customStats searchdb.StatsResult
	if err := json.Unmarshal(out.Bytes(), &customStats); err != nil {
		t.Fatalf("unmarshal custom stats: %v", err)
	}
	if customStats.Config == nil || customStats.Config.ID != "bio-atlas" || customStats.Config.Name != "Bio Atlas" {
		t.Fatalf("expected propagated config bio-atlas / Bio Atlas, got %+v", customStats.Config)
	}
	if customStats.Config.SiteURL != "https://bio.example.org" || customStats.Config.RepoURL != "https://github.com/example/bio-atlas" {
		t.Fatalf("expected propagated URLs, got %+v", customStats.Config)
	}
	if len(customStats.Config.Facets) != 1 || customStats.Config.Facets[0].Label != "Topics" {
		t.Fatalf("expected propagated facet label, got %+v", customStats.Config.Facets)
	}
	if len(customStats.Config.Tabs) != 1 || customStats.Config.Tabs[0].Label != "Topics" {
		t.Fatalf("expected propagated tab label, got %+v", customStats.Config.Tabs)
	}

	// Invalid --config fails cleanly.
	badCfgPath := filepath.Join(t.TempDir(), "bad.config.json")
	if err := os.WriteFile(badCfgPath, []byte(`{"invalid": true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"stats", "--db", fx.dbDir, "--config", badCfgPath}, &out, &errBuf); err == nil {
		t.Fatal("expected error for invalid --config")
	}
}
