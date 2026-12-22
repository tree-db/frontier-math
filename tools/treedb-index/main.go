package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/snissn/frontier-math/tools/internal/remotestore"
	"github.com/snissn/frontier-math/tools/internal/searchdb"
)

func main() {
	if len(os.Args) < 2 {
		usage(os.Stderr)
		os.Exit(2)
	}
	err := run(os.Args[1:], os.Stdout, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "treedb-index: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	return runWithStdin(args, os.Stdin, stdout, stderr)
}

func runWithStdin(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		usage(stderr)
		return errors.New("subcommand is required")
	}
	switch args[0] {
	case "build":
		return runBuild(args[1:], stdout, stderr)
	case "embed-import":
		return runEmbedImport(args[1:], stdout, stderr)
	case "verify":
		return runVerify(args[1:], stdout, stderr)
	case "query":
		return runQuery(args[1:], stdout, stderr)
	case "decl":
		return runDecl(args[1:], stdout, stderr)
	case "module":
		return runModule(args[1:], stdout, stderr)
	case "paper":
		return runPaper(args[1:], stdout, stderr)
	case "authors":
		return runAuthors(args[1:], stdout, stderr)
	case "author":
		return runAuthor(args[1:], stdout, stderr)
	case "stats":
		return runStats(args[1:], stdout, stderr)
	case "mcp":
		return runMCP(args[1:], stdin, stdout, stderr)
	case "-h", "--help", "help":
		usage(stderr)
		return nil
	default:
		return fmt.Errorf("unknown subcommand %q", args[0])
	}
}

func usage(w io.Writer) {
	fmt.Fprintln(w, `Usage:
  treedb-index build        --repo <dir> --out <dir> [--sources-json <file>] [--config <file>] [--work-dir <dir>] [--commit <sha>] [--max-pack-mb 750] [--max-decls-per-file 0] [--semantic-docs-out <file>] [--no-pack]
  treedb-index embed-import --work-dir <dir> --vocab-bin <file> --docs-bin <file> [--model <name>] [--out <dir>] [--max-pack-mb 750]
  treedb-index verify       --pack <tar.gz> [--max-pack-mb 750]
  treedb-index mcp          [--remote <manifest-url> | --db <dir> | --pack <tar.gz>] [--cache-dir <dir>]
  treedb-index query        (--db <dir> | --pack <tar.gz> | --remote <manifest-url>) [--cache-dir <dir>] [--q <query>] [--lab <lab>] [--repo <repo>] [--area <area>] [--subarea <subarea>] [--kind <kind>] [--mega] [--carriers] [--corrections] [--semantic] [--sort relevance|name|area] [--limit 25] [--offset 0]
  treedb-index decl         (--db <dir> | --pack <tar.gz> | --remote <manifest-url>) [--cache-dir <dir>] --id <uint32>
  treedb-index module       (--db <dir> | --pack <tar.gz> | --remote <manifest-url>) [--cache-dir <dir>] --name <module>
  treedb-index paper        (--db <dir> | --pack <tar.gz> | --remote <manifest-url>) [--cache-dir <dir>] --id <paperID> [--limit 60]
  treedb-index authors      (--db <dir> | --pack <tar.gz> | --remote <manifest-url>) [--cache-dir <dir>] [--q <query>] [--limit 60] [--offset 0]
  treedb-index author       (--db <dir> | --pack <tar.gz> | --remote <manifest-url>) [--cache-dir <dir>] --norm <norm>
  treedb-index stats        (--db <dir> | --pack <tar.gz> | --remote <manifest-url>) [--cache-dir <dir>] [--config <file>]`)
}

// openEngine opens a read-only TreeDB Engine from an unpacked directory (--db),
// a compressed release pack (--pack), or a static HTTP Range manifest (--remote).
// Exactly one source must be specified. The returned cleanup function closes the
// engine and removes any temporary unpack directory created for --pack.
func openEngine(ctx context.Context, dbDir, packPath, remoteURL, cacheDir string) (*searchdb.Engine, func(), error) {
	dbDir = strings.TrimSpace(dbDir)
	packPath = strings.TrimSpace(packPath)
	remoteURL = strings.TrimSpace(remoteURL)
	cacheDir = strings.TrimSpace(cacheDir)

	setCount := 0
	if dbDir != "" {
		setCount++
	}
	if packPath != "" {
		setCount++
	}
	if remoteURL != "" {
		setCount++
	}
	if setCount > 1 {
		return nil, nil, errors.New("specify only one of --db, --pack, or --remote")
	}
	if setCount == 0 {
		return nil, nil, errors.New("one of --db, --pack, or --remote is required")
	}

	if remoteURL != "" {
		eng, err := remotestore.OpenEngine(ctx, remotestore.OpenOptions{
			ManifestURL: remoteURL,
			CacheDir:    cacheDir,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("open remote TreeDB %q: %w", remoteURL, err)
		}
		var once sync.Once
		cleanup := func() {
			once.Do(func() {
				_ = eng.Close()
			})
		}
		return eng, cleanup, nil
	}

	if dbDir != "" {
		st, err := os.Stat(dbDir)
		if err != nil {
			return nil, nil, fmt.Errorf("stat --db %q: %w", dbDir, err)
		}
		if !st.IsDir() {
			return nil, nil, fmt.Errorf("--db %q is not a directory", dbDir)
		}
		eng, err := searchdb.OpenEngine(dbDir)
		if err != nil {
			return nil, nil, fmt.Errorf("open TreeDB %q: %w", dbDir, err)
		}
		var once sync.Once
		cleanup := func() {
			once.Do(func() {
				_ = eng.Close()
			})
		}
		return eng, cleanup, nil
	}

	tmp, err := os.MkdirTemp("", "treedb-index-pack-*")
	if err != nil {
		return nil, nil, err
	}
	if err := searchdb.UnpackTarGz(packPath, tmp, 0); err != nil {
		_ = os.RemoveAll(tmp)
		return nil, nil, fmt.Errorf("unpack %q: %w", packPath, err)
	}
	eng, err := searchdb.OpenEngine(tmp)
	if err != nil {
		_ = os.RemoveAll(tmp)
		return nil, nil, fmt.Errorf("open TreeDB from pack %q: %w", packPath, err)
	}
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			_ = eng.Close()
			_ = os.RemoveAll(tmp)
		})
	}
	return eng, cleanup, nil
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func checkNoExtraArgs(fs *flag.FlagSet) error {
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}
	return nil
}

func parsePositiveUint32(raw string) (uint32, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, errors.New("--id is required")
	}
	if strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("--id must be > 0, got %q", s)
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		if errors.Is(err, strconv.ErrRange) {
			return 0, fmt.Errorf("--id %q overflows uint32", s)
		}
		return 0, fmt.Errorf("invalid --id %q: %w", s, err)
	}
	if v == 0 {
		return 0, errors.New("--id must be > 0")
	}
	if v > math.MaxUint32 {
		return 0, fmt.Errorf("--id %d overflows uint32 (max %d)", v, uint32(math.MaxUint32))
	}
	return uint32(v), nil
}

func runBuild(args []string, _ io.Writer, stderr io.Writer) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repoDir := fs.String("repo", ".", "path to single formal-papers repository root")
	sourcesJSON := fs.String("sources-json", "", "path to JSON array of multi-repo SourceSpec entries")
	configPath := fs.String("config", "", "optional path to search.config.json (objsearch.SearchConfig or web envelope)")
	outDir := fs.String("out", "", "output directory for formal-papers-treedb.tar.gz, manifest.json, SHA256SUMS")
	workDir := fs.String("work-dir", "", "optional scratch work directory for TreeDB (defaults to temp dir)")
	commitSHA := fs.String("commit", "", "git commit SHA to stamp in manifest")
	maxPackMB := fs.Int("max-pack-mb", searchdb.DefaultMaxPackMB, "maximum compressed pack size in MiB")
	maxDeclsPerFile := fs.Int("max-decls-per-file", 0, "optional cap on declarations indexed per file (0 = unlimited; landmarks always kept)")
	semanticDocsOut := fs.String("semantic-docs-out", "", "optional output path for semantic_docs.jsonl")
	noPack := fs.Bool("no-pack", false, "leave --work-dir unpacked (for running embed-import before packing)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !*noPack && *outDir == "" {
		return errors.New("--out is required unless --no-pack is set")
	}
	if *noPack && *workDir == "" {
		return errors.New("--work-dir is required when --no-pack is set")
	}

	if *configPath != "" {
		if _, err := searchdb.LoadSearchConfig(*configPath); err != nil {
			return err
		}
	}

	scratch := *workDir
	cleanup := false
	if scratch == "" {
		tmp, err := os.MkdirTemp("", "treedb-index-build-*")
		if err != nil {
			return err
		}
		scratch = tmp
		cleanup = true
	}
	if cleanup {
		defer func() { _ = os.RemoveAll(scratch) }()
	}

	var sources []searchdb.SourceSpec
	if *sourcesJSON != "" {
		raw, err := os.ReadFile(*sourcesJSON)
		if err != nil {
			return fmt.Errorf("read --sources-json: %w", err)
		}
		if err := json.Unmarshal(raw, &sources); err != nil {
			return fmt.Errorf("parse --sources-json: %w", err)
		}
	}

	start := time.Now()
	manifest, err := searchdb.BuildIndex(searchdb.BuildOptions{
		RepoDir:         *repoDir,
		Sources:         sources,
		WorkDir:         scratch,
		CommitSHA:       *commitSHA,
		MaxDeclsPerFile: *maxDeclsPerFile,
		SemanticDocsOut: *semanticDocsOut,
	})
	if err != nil {
		return err
	}
	if *noPack {
		fmt.Fprintf(stderr, "built unpacked TreeDB in %s (%s): files=%d decls=%d mega=%d\n",
			scratch, time.Since(start).Round(time.Millisecond), manifest.TotalFiles, manifest.TotalDecls, manifest.MegatheoremCount)
		return nil
	}
	packed, err := searchdb.PrepareAndPack(context.Background(), scratch, *outDir, manifest, *maxPackMB)
	if err != nil {
		return err
	}

	fmt.Fprintf(stderr, "built %s in %s: files=%d decls=%d mega=%d annotated=%d index.db=%dB pack=%dB (%.2f MiB)\n",
		filepath.Join(*outDir, packed.PackFile),
		time.Since(start).Round(time.Millisecond),
		packed.TotalFiles,
		packed.TotalDecls,
		packed.MegatheoremCount,
		packed.AnnotatedCount,
		packed.IndexDBBytes,
		packed.PackBytes,
		float64(packed.PackBytes)/(1024*1024),
	)
	return nil
}

func runEmbedImport(args []string, _ io.Writer, stderr io.Writer) error {
	fs := flag.NewFlagSet("embed-import", flag.ContinueOnError)
	fs.SetOutput(stderr)
	workDir := fs.String("work-dir", "", "writable TreeDB directory produced by build --no-pack")
	vocabBin := fs.String("vocab-bin", "", "path to potion_vocab.bin")
	docsBin := fs.String("docs-bin", "", "path to doc_vectors.bin")
	modelName := fs.String("model", "minishlab/potion-base-8M", "embedding model identifier")
	outDir := fs.String("out", "", "optional output directory to pack after importing vectors")
	maxPackMB := fs.Int("max-pack-mb", searchdb.DefaultMaxPackMB, "maximum compressed pack size in MiB")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *workDir == "" || *vocabBin == "" || *docsBin == "" {
		return errors.New("--work-dir, --vocab-bin, and --docs-bin are required")
	}
	start := time.Now()
	meta, err := searchdb.IngestPotionVectors(*workDir, *vocabBin, *docsBin, *modelName)
	if err != nil {
		return err
	}
	fmt.Fprintf(stderr, "imported vectors in %s: model=%s dims=%d docs=%d chunks=%d\n",
		time.Since(start).Round(time.Millisecond), meta.Model, meta.Dims, meta.Count, meta.Chunks)
	if *outDir == "" {
		return nil
	}
	eng, err := searchdb.OpenEngine(*workDir)
	if err != nil {
		return fmt.Errorf("reopen for manifest: %w", err)
	}
	manifest := eng.Manifest()
	if err := eng.Close(); err != nil {
		return fmt.Errorf("close manifest reader: %w", err)
	}
	packed, err := searchdb.PrepareAndPack(context.Background(), *workDir, *outDir, &manifest, *maxPackMB)
	if err != nil {
		return err
	}
	fmt.Fprintf(stderr, "packed %s: files=%d decls=%d index.db=%dB pack=%dB (%.2f MiB)\n",
		filepath.Join(*outDir, packed.PackFile),
		packed.TotalFiles, packed.TotalDecls, packed.IndexDBBytes, packed.PackBytes,
		float64(packed.PackBytes)/(1024*1024))
	return nil
}

func runVerify(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	packPath := fs.String("pack", "", "path to formal-papers-treedb.tar.gz")
	maxPackMB := fs.Int("max-pack-mb", searchdb.DefaultMaxPackMB, "maximum compressed pack size in MiB")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *packPath == "" {
		return errors.New("--pack is required")
	}

	tmp, err := os.MkdirTemp("", "treedb-index-verify-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	if err := searchdb.UnpackTarGz(*packPath, tmp, *maxPackMB); err != nil {
		return fmt.Errorf("unpack failed: %w", err)
	}
	eng, err := searchdb.OpenEngine(tmp)
	if err != nil {
		return fmt.Errorf("open read-only TreeDB failed: %w", err)
	}
	defer func() { _ = eng.Close() }()

	stats := eng.Stats()
	if stats.Manifest.TotalDecls == 0 {
		return errors.New("verified pack has 0 declarations")
	}
	browse, err := eng.Search(searchdb.SearchQuery{Limit: 5})
	if err != nil {
		return fmt.Errorf("browse sanity query failed: %w", err)
	}
	if len(browse.Hits) == 0 {
		return errors.New("browse sanity query returned 0 hits")
	}

	// Run a targeted query using the first hit's short name.
	sampleQ := browse.Hits[0].Short
	qRes, err := eng.Search(searchdb.SearchQuery{Q: sampleQ, Limit: 5})
	if err != nil {
		return fmt.Errorf("sample query %q failed: %w", sampleQ, err)
	}
	if qRes.Total == 0 {
		return fmt.Errorf("sample query %q returned 0 hits", sampleQ)
	}

	fmt.Fprintf(stdout, "OK: pack=%s files=%d decls=%d mega=%d annotated=%d browse=%.2fms sample(%q)=%d hits in %.2fms\n",
		*packPath,
		stats.Manifest.TotalFiles,
		stats.Manifest.TotalDecls,
		stats.Manifest.MegatheoremCount,
		stats.Manifest.AnnotatedCount,
		browse.ElapsedMs,
		sampleQ,
		qRes.Total,
		qRes.ElapsedMs,
	)
	return nil
}

func runQuery(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("query", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dbDir := fs.String("db", "", "path to unpacked TreeDB directory (mutually exclusive with --pack and --remote)")
	packPath := fs.String("pack", "", "path to formal-papers-treedb.tar.gz (mutually exclusive with --db and --remote)")
	remoteURL := fs.String("remote", "", "manifest.json URL for zero-download HTTP Range streaming (mutually exclusive with --db and --pack)")
	cacheDir := fs.String("cache-dir", "", "optional cache directory for --remote metadata and Range blocks")
	q := fs.String("q", "", "search query string")
	lab := fs.String("lab", "", "filter by source lab")
	repo := fs.String("repo", "", "filter by repository slug")
	area := fs.String("area", "", "filter by area")
	subarea := fs.String("subarea", "", "filter by subarea (requires --area)")
	kind := fs.String("kind", "", "filter by kind")
	megaOnly := fs.Bool("mega", false, "filter to megatheorems")
	carriersOnly := fs.Bool("carriers", false, "filter to carrier declarations")
	correctionsOnly := fs.Bool("corrections", false, "filter to records with Lean formalization corrections/discrepancies")
	semantic := fs.Bool("semantic", false, "enable hybrid/semantic Potion-8M vector retrieval")
	sortMode := fs.String("sort", "relevance", "sort order: relevance|name|area")
	limit := fs.Int("limit", searchdb.DefaultSearchLimit, "maximum hits to return")
	offset := fs.Int("offset", 0, "pagination offset")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := checkNoExtraArgs(fs); err != nil {
		return err
	}
	if strings.TrimSpace(*subarea) != "" && strings.TrimSpace(*area) == "" {
		return errors.New("--subarea requires --area")
	}

	eng, cleanup, err := openEngine(context.Background(), *dbDir, *packPath, *remoteURL, *cacheDir)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := eng.Search(searchdb.SearchQuery{
		Q:               *q,
		Lab:             *lab,
		Repo:            *repo,
		Area:            *area,
		Subarea:         *subarea,
		Kind:            *kind,
		MegaOnly:        *megaOnly,
		CarriersOnly:    *carriersOnly,
		CorrectionsOnly: *correctionsOnly,
		Semantic:        *semantic,
		Sort:            *sortMode,
		Limit:           *limit,
		Offset:          *offset,
	})
	if err != nil {
		return err
	}
	return writeJSON(stdout, res)
}

func runDecl(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("decl", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dbDir := fs.String("db", "", "path to unpacked TreeDB directory (mutually exclusive with --pack and --remote)")
	packPath := fs.String("pack", "", "path to formal-papers-treedb.tar.gz (mutually exclusive with --db and --remote)")
	remoteURL := fs.String("remote", "", "manifest.json URL for zero-download HTTP Range streaming (mutually exclusive with --db and --pack)")
	cacheDir := fs.String("cache-dir", "", "optional cache directory for --remote metadata and Range blocks")
	idStr := fs.String("id", "", "positive uint32 declaration ID")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := checkNoExtraArgs(fs); err != nil {
		return err
	}
	id, err := parsePositiveUint32(*idStr)
	if err != nil {
		return err
	}

	eng, cleanup, err := openEngine(context.Background(), *dbDir, *packPath, *remoteURL, *cacheDir)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := eng.DeclDetail(id)
	if err != nil {
		return err
	}
	return writeJSON(stdout, res)
}

func runModule(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("module", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dbDir := fs.String("db", "", "path to unpacked TreeDB directory (mutually exclusive with --pack and --remote)")
	packPath := fs.String("pack", "", "path to formal-papers-treedb.tar.gz (mutually exclusive with --db and --remote)")
	remoteURL := fs.String("remote", "", "manifest.json URL for zero-download HTTP Range streaming (mutually exclusive with --db and --pack)")
	cacheDir := fs.String("cache-dir", "", "optional cache directory for --remote metadata and Range blocks")
	modName := fs.String("name", "", "Lean module name")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := checkNoExtraArgs(fs); err != nil {
		return err
	}
	name := strings.TrimSpace(*modName)
	if name == "" {
		return errors.New("--name is required")
	}

	eng, cleanup, err := openEngine(context.Background(), *dbDir, *packPath, *remoteURL, *cacheDir)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := eng.Module(name)
	if err != nil {
		return err
	}
	if len(res.Decls) == 0 {
		return fmt.Errorf("module %q not found", name)
	}
	return writeJSON(stdout, res)
}

func runPaper(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("paper", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dbDir := fs.String("db", "", "path to unpacked TreeDB directory (mutually exclusive with --pack and --remote)")
	packPath := fs.String("pack", "", "path to formal-papers-treedb.tar.gz (mutually exclusive with --db and --remote)")
	remoteURL := fs.String("remote", "", "manifest.json URL for zero-download HTTP Range streaming (mutually exclusive with --db and --pack)")
	cacheDir := fs.String("cache-dir", "", "optional cache directory for --remote metadata and Range blocks")
	paperID := fs.String("id", "", "paper identifier (e.g. p_...)")
	limit := fs.Int("limit", 60, "maximum declarations to return")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := checkNoExtraArgs(fs); err != nil {
		return err
	}
	id := strings.TrimSpace(*paperID)
	if id == "" {
		return errors.New("--id is required")
	}

	eng, cleanup, err := openEngine(context.Background(), *dbDir, *packPath, *remoteURL, *cacheDir)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := eng.PaperDetail(id, *limit)
	if err != nil {
		return err
	}
	return writeJSON(stdout, res)
}

func runAuthors(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("authors", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dbDir := fs.String("db", "", "path to unpacked TreeDB directory (mutually exclusive with --pack and --remote)")
	packPath := fs.String("pack", "", "path to formal-papers-treedb.tar.gz (mutually exclusive with --db and --remote)")
	remoteURL := fs.String("remote", "", "manifest.json URL for zero-download HTTP Range streaming (mutually exclusive with --db and --pack)")
	cacheDir := fs.String("cache-dir", "", "optional cache directory for --remote metadata and Range blocks")
	q := fs.String("q", "", "optional case-insensitive substring filter over author name or top areas")
	limit := fs.Int("limit", 60, "maximum authors to return")
	offset := fs.Int("offset", 0, "pagination offset")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := checkNoExtraArgs(fs); err != nil {
		return err
	}

	eng, cleanup, err := openEngine(context.Background(), *dbDir, *packPath, *remoteURL, *cacheDir)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := eng.Authors(*q, *limit, *offset)
	if err != nil {
		return err
	}
	return writeJSON(stdout, res)
}

func runAuthor(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("author", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dbDir := fs.String("db", "", "path to unpacked TreeDB directory (mutually exclusive with --pack and --remote)")
	packPath := fs.String("pack", "", "path to formal-papers-treedb.tar.gz (mutually exclusive with --db and --remote)")
	remoteURL := fs.String("remote", "", "manifest.json URL for zero-download HTTP Range streaming (mutually exclusive with --db and --pack)")
	cacheDir := fs.String("cache-dir", "", "optional cache directory for --remote metadata and Range blocks")
	norm := fs.String("norm", "", "normalized author name (e.g. 'ikuya kaneko')")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := checkNoExtraArgs(fs); err != nil {
		return err
	}
	key := strings.TrimSpace(*norm)
	if key == "" {
		return errors.New("--norm is required")
	}

	eng, cleanup, err := openEngine(context.Background(), *dbDir, *packPath, *remoteURL, *cacheDir)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := eng.AuthorDetail(key)
	if err != nil {
		return err
	}
	return writeJSON(stdout, res)
}

func runStats(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("stats", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dbDir := fs.String("db", "", "path to unpacked TreeDB directory (mutually exclusive with --pack and --remote)")
	packPath := fs.String("pack", "", "path to formal-papers-treedb.tar.gz (mutually exclusive with --db and --remote)")
	remoteURL := fs.String("remote", "", "manifest.json URL for zero-download HTTP Range streaming (mutually exclusive with --db and --pack)")
	cacheDir := fs.String("cache-dir", "", "optional cache directory for --remote metadata and Range blocks")
	configPath := fs.String("config", "", "optional path to search.config.json (objsearch.SearchConfig or web envelope)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := checkNoExtraArgs(fs); err != nil {
		return err
	}

	cfg := searchdb.DefaultSearchConfig()
	if *configPath != "" {
		var err error
		cfg, err = searchdb.LoadSearchConfig(*configPath)
		if err != nil {
			return err
		}
	}

	eng, cleanup, err := openEngine(context.Background(), *dbDir, *packPath, *remoteURL, *cacheDir)
	if err != nil {
		return err
	}
	defer cleanup()

	stats := eng.Stats()
	stats.Config = &cfg
	return writeJSON(stdout, stats)
}
