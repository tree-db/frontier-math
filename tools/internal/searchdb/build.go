//go:build !(js && wasm)

package searchdb

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/snissn/frontier-math/tools/internal/leanparse"
	treedb "treedb.dev"
)

// SourceSpec describes one upstream frontier AI lab repository to index.
type SourceSpec struct {
	ID              string `json:"id"`
	Lab             string `json:"lab"`
	Repo            string `json:"repo"`
	Branch          string `json:"branch,omitempty"`
	Mode            string `json:"mode"` // deepmind-paperlib | deepmind-era-papers | openai-math | anthropic-projects | axiom-paper
	Dir             string `json:"dir"`
	CommitSHA       string `json:"commit_sha,omitempty"`
	Description     string `json:"description,omitempty"`
	MaxDeclsPerFile int    `json:"max_decls_per_file,omitempty"`
}

// BuildOptions controls TreeDB index construction from one or more repositories.
type BuildOptions struct {
	RepoDir         string
	Sources         []SourceSpec
	WorkDir         string
	CommitSHA       string
	Workers         int
	MaxDeclsPerFile int
	SemanticDocsOut string
}

type fileTask struct {
	srcIdx  int
	relPath string
	absPath string
}

type parsedFileResult struct {
	srcIdx     int
	relPath    string
	decls      []leanparse.Decl
	totalDecls int
	err        error
}

const (
	maxDeclsPerPaper             = 500
	maxSubareasPerPaper          = 8
	maxModulesPerPaper           = 12
	maxPapersPerArea             = 150
	maxSubareasPerArea           = 40
	maxFeaturedMegas             = 12
	maxFeaturedCandidatesPerArea = 4
	maxGraphNodesPerPaper        = 64
	maxGraphEdgesPerPaper        = 200
	maxGraphDeclsPerPaper        = 250
	maxGraphRefsPerDecl          = 48
	maxMainFileTheorems          = 24
	maxMainTheoremsPerPaper      = 3
)

const (
	fnv64Offset = 14695981039346656037
	fnv64Prime  = 1099511628211
)

// fnv64a hashes a symbol/module/file name into a zero-alloc pointer-free uint64.
// Empty strings hash to 0; non-empty strings never return 0.
func fnv64a(s string) uint64 {
	if s == "" {
		return 0
	}
	var h uint64 = fnv64Offset
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= fnv64Prime
	}
	if h == 0 {
		return 1
	}
	return h
}

const (
	graphKindOther uint8 = iota
	graphKindDef
	graphKindLemma
	graphKindTheorem
	graphKindMegatheorem
)

const (
	graphFlagMega       uint8 = 1 << 0
	graphFlagIsMainFile uint8 = 1 << 1
)

func graphKindCode(kind string) uint8 {
	switch kind {
	case "theorem":
		return graphKindTheorem
	case "lemma":
		return graphKindLemma
	case "megatheorem":
		return graphKindMegatheorem
	case "def":
		return graphKindDef
	default:
		return graphKindOther
	}
}

// paperGraphDecl stores only pointer-free scalars and uint64 FNV-1a hashes so
// paperAccum.graphDecls retains zero Go strings in RAM during BuildIndex.
// Full ProofGraphNode metadata is hydrated lazily from checkpointed dblk:<id>
// blocks only for the final <= 64 winning nodes per paper.
type paperGraphDecl struct {
	id             uint32
	line           uint32
	kindCode       uint8
	flags          uint8
	nameHash       uint64
	shortHash      uint64
	modHash        uint64
	fileHash       uint64
	qualRefHashes  []uint64
	shortRefHashes []uint64
}

func (d paperGraphDecl) isMega() bool {
	return (d.flags&graphFlagMega) != 0 || d.kindCode == graphKindMegatheorem
}

func (d paperGraphDecl) isMainFile() bool {
	return (d.flags & graphFlagIsMainFile) != 0
}

func (d paperGraphDecl) isTheorem() bool {
	return d.isMega() || d.kindCode == graphKindTheorem || d.kindCode == graphKindLemma
}

func (d paperGraphDecl) kindRank() int {
	if d.isMega() {
		return 0
	}
	if d.kindCode == graphKindTheorem || d.kindCode == graphKindLemma {
		return 1
	}
	return 2
}

func (d paperGraphDecl) priority() int {
	if d.isMega() {
		return 3
	}
	if d.isMainFile() {
		if d.isTheorem() {
			return 3
		}
		return 2
	}
	if d.isTheorem() {
		return 1
	}
	return 0
}

func (p *paperAccum) addGraphDecl(gd paperGraphDecl) {
	if len(p.graphDecls) < maxGraphDeclsPerPaper {
		p.graphDecls = append(p.graphDecls, gd)
		return
	}
	inPrio := gd.priority()
	if inPrio == 0 {
		return
	}
	// Replace an earlier lower-priority slot (preferring non-theorem defs first)
	// so Main.lean / Mega / theorem / lemma decls are never evicted.
	victimIdx := -1
	victimPrio := inPrio
	for i := range p.graphDecls {
		prio := p.graphDecls[i].priority()
		if prio < victimPrio {
			victimIdx = i
			victimPrio = prio
			if prio == 0 {
				break
			}
		}
	}
	if victimIdx >= 0 {
		p.graphDecls[victimIdx] = gd
	}
}

type paperAccum struct {
	id             string
	title          string
	authors        string
	year           int
	doi            string
	url            string
	repo           string
	hasCorrection  bool
	correctionNote string
	decls          []uint32
	extraMegas     []uint32
	graphDecls     []paperGraphDecl
	totalDecls     int
	megatheorems   int
	areaCounts     map[string]int
	subareas       []string
	subareaSet     map[string]struct{}
	modules        []string
	moduleSet      map[string]struct{}
}

func (p *paperAccum) primaryArea() string {
	bestArea := ""
	bestCount := -1
	for area, c := range p.areaCounts {
		if c > bestCount || (c == bestCount && area < bestArea) {
			bestArea = area
			bestCount = c
		}
	}
	return bestArea
}

func (p *paperAccum) summary(areaOverride string, declsOverride, megasOverride int) PaperSummary {
	title := p.title
	if title == "" {
		if p.doi != "" {
			title = p.doi
		} else {
			title = p.url
		}
	}
	area := areaOverride
	if area == "" {
		area = p.primaryArea()
	}
	decls := p.totalDecls
	megas := p.megatheorems
	if declsOverride >= 0 {
		decls = declsOverride
	}
	if megasOverride >= 0 {
		megas = megasOverride
	}
	var subareas []string
	if len(p.subareas) > 0 {
		subareas = make([]string, len(p.subareas))
		copy(subareas, p.subareas)
		sort.Strings(subareas)
	}
	var modules []string
	if len(p.modules) > 0 {
		modules = make([]string, len(p.modules))
		copy(modules, p.modules)
		sort.Strings(modules)
	}
	return PaperSummary{
		ID:             p.id,
		Title:          title,
		Authors:        p.authors,
		Year:           p.year,
		DOI:            p.doi,
		URL:            p.url,
		Area:           area,
		Subareas:       subareas,
		Modules:        modules,
		Decls:          decls,
		Megatheorems:   megas,
		HasCorrection:  p.hasCorrection,
		CorrectionNote: p.correctionNote,
		Repo:           p.repo,
	}
}

func (p *paperAccum) finalDeclIDs() []uint32 {
	if len(p.extraMegas) == 0 {
		return p.decls
	}
	// Ensure extraMegas are preserved within maxDeclsPerPaper.
	keepRegular := maxDeclsPerPaper - len(p.extraMegas)
	if keepRegular < 0 {
		keepRegular = 0
	}
	if keepRegular > len(p.decls) {
		keepRegular = len(p.decls)
	}
	out := make([]uint32, 0, keepRegular+len(p.extraMegas))
	out = append(out, p.decls[:keepRegular]...)
	out = append(out, p.extraMegas...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	// Deduplicate in place.
	w := 1
	for i := 1; i < len(out); i++ {
		if out[i] != out[w-1] {
			out[w] = out[i]
			w++
		}
	}
	if w > maxDeclsPerPaper {
		w = maxDeclsPerPaper
	}
	return out[:w]
}

type areaPaperStat struct {
	decls int
	megas int
}

type featuredCandidate struct {
	rec   DeclRecord
	score int
}

func insertFeaturedCandidate(pool []featuredCandidate, cand featuredCandidate) []featuredCandidate {
	pool = append(pool, cand)
	sort.Slice(pool, func(i, j int) bool {
		if pool[i].score != pool[j].score {
			return pool[i].score > pool[j].score
		}
		return pool[i].rec.ID < pool[j].rec.ID
	})
	if len(pool) > maxFeaturedCandidatesPerArea {
		pool = pool[:maxFeaturedCandidatesPerArea]
	}
	return pool
}

func isMainTheoremFile(path string) bool {
	p := filepath.ToSlash(path)
	return p == "Main.lean" || strings.HasSuffix(p, "/Main.lean") ||
		p == "MainTheorem.lean" || strings.HasSuffix(p, "/MainTheorem.lean")
}

func isTheoremKind(kind string, mega bool) bool {
	return mega || kind == "megatheorem" || kind == "theorem" || kind == "lemma"
}

// selectFileDecls keeps all landmark type/megatheorem declarations (structure,
// class, inductive, abbrev, megatheorem, axiom), preserves theorems/lemmas in
// Main.lean/MainTheorem.lean up to maxMainFileTheorems, and fills remaining
// slots up to maxPerFile by prioritizing theorems/lemmas bottom-up (from the
// end of the file backward) before helper defs, returning results in source order.
func selectFileDecls(decls []leanparse.Decl, maxPerFile int) []leanparse.Decl {
	if maxPerFile <= 0 || len(decls) <= maxPerFile {
		return decls
	}
	keep := make([]bool, len(decls))
	kept := 0
	for i, d := range decls {
		switch d.Kind {
		case "structure", "class", "inductive", "abbrev", "megatheorem", "axiom":
			keep[i] = true
			kept++
		default:
			if d.Mega {
				keep[i] = true
				kept++
			}
		}
	}

	// For Main.lean / MainTheorem.lean files, always preserve theorem/lemma/megatheorem
	// declarations (bottom-up if there are more than cap) so main results are never truncated.
	if len(decls) > 0 && isMainTheoremFile(decls[0].File) {
		capThm := maxPerFile
		if capThm < maxMainFileTheorems {
			capThm = maxMainFileTheorems
		}
		thmKept := 0
		for i, d := range decls {
			if keep[i] && isTheoremKind(d.Kind, d.Mega) {
				thmKept++
			}
		}
		keepMainThms := func(match func(leanparse.Decl) bool) {
			for i := len(decls) - 1; i >= 0; i-- {
				if thmKept >= capThm {
					return
				}
				if keep[i] || !match(decls[i]) {
					continue
				}
				keep[i] = true
				kept++
				thmKept++
			}
		}
		keepMainThms(func(d leanparse.Decl) bool { return d.Kind == "theorem" })
		keepMainThms(func(d leanparse.Decl) bool { return d.Kind == "lemma" })
	}

	fillPassBottomUp := func(match func(leanparse.Decl) bool) {
		for i := len(decls) - 1; i >= 0; i-- {
			if kept >= maxPerFile {
				return
			}
			if keep[i] || !match(decls[i]) {
				continue
			}
			keep[i] = true
			kept++
		}
	}
	fillPassTopDown := func(match func(leanparse.Decl) bool) {
		for i, d := range decls {
			if kept >= maxPerFile {
				return
			}
			if keep[i] || !match(d) {
				continue
			}
			keep[i] = true
			kept++
		}
	}

	// Fill theorem/lemma slots bottom-up BEFORE helper defs so culminating
	// theorems of every module are always preserved.
	fillPassBottomUp(func(d leanparse.Decl) bool { return len(d.Refs) > 0 && isTheoremKind(d.Kind, d.Mega) })
	fillPassBottomUp(func(d leanparse.Decl) bool { return d.Kind == "theorem" })
	fillPassBottomUp(func(d leanparse.Decl) bool { return d.Kind == "lemma" })
	fillPassTopDown(func(d leanparse.Decl) bool { return len(d.Refs) > 0 && d.Kind == "def" })
	fillPassTopDown(func(d leanparse.Decl) bool { return len(d.Refs) > 0 })
	fillPassTopDown(func(d leanparse.Decl) bool { return d.Kind == "def" && d.Doc != "" })
	fillPassTopDown(func(d leanparse.Decl) bool { return d.Kind == "def" })
	fillPassTopDown(func(d leanparse.Decl) bool { return true })

	out := make([]leanparse.Decl, 0, kept)
	for i, d := range decls {
		if keep[i] {
			out = append(out, d)
		}
	}
	return out
}

// BuildIndex parses Lean 4 files and manuscripts across opts.Sources (or
// opts.RepoDir when Sources is empty), writes a compacted TreeDB database into
// opts.WorkDir, and returns the resulting Manifest.
func BuildIndex(opts BuildOptions) (out *Manifest, retErr error) {
	if opts.WorkDir == "" || (opts.RepoDir == "" && len(opts.Sources) == 0) {
		return nil, fmt.Errorf("WorkDir and either RepoDir or Sources are required")
	}
	if err := os.MkdirAll(opts.WorkDir, 0o755); err != nil {
		return nil, fmt.Errorf("create work dir: %w", err)
	}

	sources := opts.Sources
	if len(sources) == 0 {
		sources = []SourceSpec{{
			ID:              "deepmind-formal-papers",
			Lab:             "Google DeepMind",
			Repo:            "google-deepmind/formal-papers",
			Branch:          "main",
			Mode:            "deepmind-paperlib",
			Dir:             opts.RepoDir,
			CommitSHA:       opts.CommitSHA,
			MaxDeclsPerFile: opts.MaxDeclsPerFile,
		}}
	}

	// Load taxonomy & annotations from the deepmind-paperlib source (if present),
	// falling back to RepoDir or empty taxonomy.
	taxDir := opts.RepoDir
	annDir := opts.RepoDir
	for _, s := range sources {
		if s.Mode == "deepmind-paperlib" && s.Dir != "" {
			taxDir = s.Dir
			annDir = s.Dir
			break
		}
	}
	if taxDir == "" {
		taxDir = "."
	}
	tax, err := leanparse.LoadTaxonomy(taxDir)
	if err != nil {
		return nil, fmt.Errorf("load taxonomy: %w", err)
	}
	var ann *leanparse.AnnotationIndex
	if annDir != "" {
		ann, err = leanparse.LoadAnnotations(annDir)
		if err != nil {
			return nil, fmt.Errorf("load annotations: %w", err)
		}
	}

	var tasks []fileTask
	type extraDeclTask struct {
		srcIdx int
		decl   leanparse.Decl
	}
	var extraDecls []extraDeclTask
	repoSummaries := make([]RepoSummary, len(sources))
	eraPapersBySrc := make([]map[string]*leanparse.EraPaperMeta, len(sources))

	walkLeanFiles := func(srcIdx int, rootDir, repoRoot string) error {
		return filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				if os.IsNotExist(walkErr) {
					return nil
				}
				return walkErr
			}
			if d.IsDir() {
				name := d.Name()
				if strings.HasPrefix(name, ".") || name == ".lake" || name == "lake-packages" || name == "build" {
					return filepath.SkipDir
				}
				return nil
			}
			name := d.Name()
			if !strings.HasSuffix(name, ".lean") || name == "lakefile.lean" {
				return nil
			}
			rel, err := filepath.Rel(repoRoot, path)
			if err != nil {
				return err
			}
			tasks = append(tasks, fileTask{
				srcIdx:  srcIdx,
				relPath: filepath.ToSlash(rel),
				absPath: path,
			})
			repoSummaries[srcIdx].Files++
			return nil
		})
	}

	urlRefs := make([]string, len(sources))
	for i, src := range sources {
		branch := src.Branch
		if branch == "" {
			branch = "main"
		}
		sources[i].Branch = branch
		urlRef := strings.TrimSpace(src.CommitSHA)
		if urlRef == "" {
			urlRef = branch
		}
		urlRefs[i] = urlRef
		effectiveCap := src.MaxDeclsPerFile
		if effectiveCap == 0 {
			effectiveCap = opts.MaxDeclsPerFile
		}
		repoSummaries[i] = RepoSummary{
			ID:              src.ID,
			Lab:             src.Lab,
			Repo:            src.Repo,
			Branch:          branch,
			CommitSHA:       src.CommitSHA,
			Description:     src.Description,
			MaxDeclsPerFile: effectiveCap,
		}
		if src.Dir == "" {
			continue
		}
		switch src.Mode {
		case "deepmind-paperlib":
			if err := walkLeanFiles(i, filepath.Join(src.Dir, "PaperLib"), src.Dir); err != nil {
				return nil, fmt.Errorf("walk %s PaperLib: %w", src.Repo, err)
			}
		case "openai-math":
			// 1. Parse all 736 manuscripts from CONTENTS.md (with PDF URLs & abstracts).
			ms, err := leanparse.ParseOpenAIContents(filepath.Join(src.Dir, "CONTENTS.md"), src.Repo, urlRef)
			if err != nil {
				return nil, fmt.Errorf("parse %s CONTENTS.md: %w", src.Repo, err)
			}
			for _, d := range ms {
				extraDecls = append(extraDecls, extraDeclTask{srcIdx: i, decl: d})
				repoSummaries[i].Manuscripts++
			}
			// 2. Parse Lean 4 formalizations under lean/.
			if err := walkLeanFiles(i, filepath.Join(src.Dir, "lean"), src.Dir); err != nil {
				return nil, fmt.Errorf("walk %s lean/: %w", src.Repo, err)
			}
		case "anthropic-projects":
			entries, err := os.ReadDir(src.Dir)
			if err != nil {
				return nil, fmt.Errorf("readdir %s: %w", src.Repo, err)
			}
			for _, e := range entries {
				if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
					continue
				}
				projDir := filepath.Join(src.Dir, e.Name())
				if d := leanparse.ParseProjectReadme(projDir, e.Name(), src.Repo, urlRef, src.Lab, e.Name(), ""); d != nil {
					extraDecls = append(extraDecls, extraDeclTask{srcIdx: i, decl: *d})
					repoSummaries[i].Manuscripts++
				}
			}
			if err := walkLeanFiles(i, src.Dir, src.Dir); err != nil {
				return nil, fmt.Errorf("walk %s: %w", src.Repo, err)
			}
		case "deepmind-era-papers":
			eraMap := make(map[string]*leanparse.EraPaperMeta, 256)
			for _, bucket := range []string{"arxiv", "journals", "other"} {
				bDir := filepath.Join(src.Dir, bucket)
				entries, err := os.ReadDir(bDir)
				if err != nil {
					continue
				}
				for _, e := range entries {
					if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
						continue
					}
					pDir := filepath.Join(bDir, e.Name())
					relPref := bucket + "/" + e.Name()
					if d, meta := leanparse.ParseEraPaperDir(pDir, relPref, src.Repo, urlRef, src.Lab, e.Name()); d != nil {
						extraDecls = append(extraDecls, extraDeclTask{srcIdx: i, decl: *d})
						repoSummaries[i].Manuscripts++
						if meta != nil {
							eraMap[relPref] = meta
						}
					}
				}
			}
			eraPapersBySrc[i] = eraMap
			if err := walkLeanFiles(i, src.Dir, src.Dir); err != nil {
				return nil, fmt.Errorf("walk %s: %w", src.Repo, err)
			}
		default: // axiom-paper or generic Lean/TeX paper repo
			fallbackTitle := filepath.Base(src.Repo)
			if d := leanparse.ParseProjectReadme(src.Dir, "", src.Repo, urlRef, src.Lab, fallbackTitle, src.Description); d != nil {
				extraDecls = append(extraDecls, extraDeclTask{srcIdx: i, decl: *d})
				repoSummaries[i].Manuscripts++
			}
			if err := walkLeanFiles(i, src.Dir, src.Dir); err != nil {
				return nil, fmt.Errorf("walk %s: %w", src.Repo, err)
			}
		}
	}
	sort.Slice(tasks, func(i, j int) bool {
		if tasks[i].srcIdx != tasks[j].srcIdx {
			return tasks[i].srcIdx < tasks[j].srcIdx
		}
		return tasks[i].relPath < tasks[j].relPath
	})

	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.NumCPU()
		if workers < 1 {
			workers = 1
		}
	}

	db, err := OpenForBuild(opts.WorkDir)
	if err != nil {
		return nil, fmt.Errorf("open treedb for build: %w", err)
	}
	closed := false
	defer func() {
		if !closed {
			retErr = errors.Join(retErr, db.Close())
		}
	}()

	tokPostings := make(map[string][]uint32, 16384)
	labPostings := make(map[string][]uint32, 8)
	repoPostings := make(map[string][]uint32, len(sources))
	areaPostings := make(map[string][]uint32, 64)
	subareaPostings := make(map[string][]uint32, 1024)
	kindPostings := make(map[string][]uint32, 16)
	modPostings := make(map[string][]uint32, len(tasks))
	var megaPostings []uint32
	var carrierPostings []uint32
	var correctionPostings []uint32

	areaFiles := make(map[string]int, 64)
	areaMegaCount := make(map[string]int, 64)
	areaSubareas := make(map[string]map[string]struct{}, 64)
	subareaMegaCount := make(map[string]int, 1024)
	subareaPaperSets := make(map[string]map[string]struct{}, 1024)
	papers := make(map[string]*paperAccum, 4096)
	areaPaperStats := make(map[string]map[string]*areaPaperStat, 64)
	featuredByArea := make(map[string][]featuredCandidate, 64)

	const batchSize = 2048
	batch := db.NewBatch()
	inBatch := 0
	flushBatch := func() error {
		if inBatch == 0 {
			return nil
		}
		if err := batch.Write(); err != nil {
			return err
		}
		if err := batch.Close(); err != nil {
			return err
		}
		batch = db.NewBatch()
		inBatch = 0
		return nil
	}

	var nextID uint32
	annotatedCount := 0
	modRefsWritten := make(map[string]struct{}, len(tasks))

	// Optional semantic docs exporter (capped at 32,768 high-signal docs so
	// vector search stays < 15 ms in browser WASM and <= 8 MiB in TreeDB).
	const maxSemanticDocs = 32768
	var semFile *os.File
	var semWriter *bufio.Writer
	semWritten := 0
	if opts.SemanticDocsOut != "" {
		f, err := os.Create(opts.SemanticDocsOut)
		if err != nil {
			_ = batch.Close()
			return nil, fmt.Errorf("create semantic docs file: %w", err)
		}
		semFile = f
		semWriter = bufio.NewWriterSize(f, 256<<10)
		defer func() {
			if semWriter != nil {
				_ = semWriter.Flush()
			}
			if semFile != nil {
				_ = semFile.Close()
			}
		}()
	}
	emitSemanticDoc := func(rec *DeclRecord, priority bool) {
		if semWriter == nil || semWritten >= maxSemanticDocs {
			return
		}
		if !priority && semWritten >= maxSemanticDocs/2 {
			return
		}
		if !priority && rec.Doc == "" {
			return
		}
		var sb strings.Builder
		sb.WriteString(rec.Short)
		if rec.Area != "" {
			sb.WriteByte(' ')
			sb.WriteString(rec.Area)
		}
		if rec.Doc != "" {
			sb.WriteByte(' ')
			sb.WriteString(rec.Doc)
		}
		if len(rec.Refs) > 0 && rec.Refs[0].Title != "" {
			sb.WriteByte(' ')
			sb.WriteString(rec.Refs[0].Title)
		}
		line, err := json.Marshal(SemanticDoc{ID: rec.ID, Text: sb.String()})
		if err == nil {
			_, _ = semWriter.Write(line)
			_ = semWriter.WriteByte('\n')
			semWritten++
		}
	}
	curBlock := make([]DeclRecord, 0, DeclBlockSize)
	var curBlockID uint32

	flushDeclBlock := func() error {
		if len(curBlock) == 0 {
			return nil
		}
		encoded, err := json.Marshal(curBlock)
		if err != nil {
			return fmt.Errorf("marshal decl block %d: %w", curBlockID, err)
		}
		if err := batch.Set(KeyDeclBlock(curBlockID), encoded); err != nil {
			return fmt.Errorf("set decl block %d: %w", curBlockID, err)
		}
		curBlock = curBlock[:0]
		curBlockID++
		inBatch++
		if inBatch >= batchSize {
			if err := flushBatch(); err != nil {
				return fmt.Errorf("flush decl block batch: %w", err)
			}
		}
		return nil
	}

	// Stream-parse files in bounded chunks to keep peak RAM low even on 85k+ files.
	const chunkSize = 256
	totalFiles := len(tasks)
	buildStart := time.Now()
	for chunkStart := 0; chunkStart < len(tasks); chunkStart += chunkSize {
		chunkEnd := min(chunkStart+chunkSize, len(tasks))
		chunkLen := chunkEnd - chunkStart
		results := make([]parsedFileResult, chunkLen)
		jobs := make(chan int, min(chunkLen, workers*4))
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for localIdx := range jobs {
					ft := tasks[chunkStart+localIdx]
					src := sources[ft.srcIdx]
					var srcAnn *leanparse.AnnotationIndex
					if src.Mode == "deepmind-paperlib" {
						srcAnn = ann
					}
					maxPerFile := src.MaxDeclsPerFile
					if maxPerFile == 0 {
						maxPerFile = opts.MaxDeclsPerFile
					}
					var selectFn func([]leanparse.Decl) []leanparse.Decl
					if maxPerFile > 0 {
						selectFn = func(decls []leanparse.Decl) []leanparse.Decl {
							return selectFileDecls(decls, maxPerFile)
						}
					}
					decls, totalDecls, parseErr := leanparse.ParseFileSelectWithCount(ft.absPath, ft.relPath, tax, srcAnn, selectFn)
					urlRef := urlRefs[ft.srcIdx]
					for di := range decls {
						if decls[di].Lab == "" {
							decls[di].Lab = src.Lab
						}
						if decls[di].Repo == "" {
							decls[di].Repo = src.Repo
						}
						if decls[di].URL == "" && src.Repo != "" {
							decls[di].URL = fmt.Sprintf("https://github.com/%s/blob/%s/%s#L%d", src.Repo, urlRef, decls[di].File, decls[di].Line)
						}
						if decls[di].Area == "" || decls[di].Area == "Misc" || decls[di].Area == "lean" || decls[di].Area == "OAI" || decls[di].Area == "Papers" {
							decls[di].Area = leanparse.InferMathArea(decls[di].Name+" "+decls[di].File+" "+src.Description, decls[di].Doc)
						}
					}
					results[localIdx] = parsedFileResult{
						srcIdx:     ft.srcIdx,
						relPath:    ft.relPath,
						decls:      decls,
						totalDecls: totalDecls,
						err:        parseErr,
					}
				}
			}()
		}
		for i := 0; i < chunkLen; i++ {
			jobs <- i
		}
		close(jobs)
		wg.Wait()

		for ri := range results {
			r := results[ri]
			if r.err != nil {
				_ = batch.Close()
				return nil, fmt.Errorf("parse %s: %w", r.relPath, r.err)
			}
			src := sources[r.srcIdx]
			var fileEraMeta *leanparse.EraPaperMeta
			if em := eraPapersBySrc[r.srcIdx]; len(em) > 0 {
				parts := strings.Split(filepath.ToSlash(r.relPath), "/")
				if len(parts) >= 2 {
					fileEraMeta = em[parts[0]+"/"+parts[1]]
				}
			}
			modDeclIdx := 0
			var modRefs []leanparse.Ref
			modRefsChecked := false
			fileAreas := make(map[string]struct{}, 2)

			if len(r.decls) == 0 {
				if a, _ := tax.NormalizeAreaSubarea(r.relPath); a != "" {
					areaFiles[a]++
				}
			}

			fileTruncated := r.totalDecls > len(r.decls)
			fileTotalDecls := 0
			if fileTruncated {
				fileTotalDecls = r.totalDecls
			}

			for _, d := range r.decls {
				if !modRefsChecked && d.Module != "" && src.Mode == "deepmind-paperlib" && ann != nil {
					modRefsChecked = true
					modRefs = ann.LookupModule(d.Module)
					if len(modRefs) > 0 {
						if _, written := modRefsWritten[d.Module]; !written {
							modRefsWritten[d.Module] = struct{}{}
							encodedRefs, err := json.Marshal(modRefs)
							if err != nil {
								_ = batch.Close()
								return nil, fmt.Errorf("marshal modrefs %s: %w", d.Module, err)
							}
							if err := batch.Set(KeyModRefs(d.Module), encodedRefs); err != nil {
								_ = batch.Close()
								return nil, fmt.Errorf("set modrefs %s: %w", d.Module, err)
							}
							inBatch++
							if inBatch >= batchSize {
								if err := flushBatch(); err != nil {
									return nil, fmt.Errorf("flush modrefs batch: %w", err)
								}
							}
						}
					}
				}

				nextID++
				repoSummaries[r.srcIdx].Decls++
				area := d.Area
				subarea := d.Subarea
				refs := d.Refs
				hasCorr := d.HasCorrection
				corrNote := d.CorrectionNote
				if fileEraMeta != nil {
					if fileEraMeta.Area != "" {
						area = fileEraMeta.Area
					}
					if fileEraMeta.Subarea != "" {
						subarea = fileEraMeta.Subarea
					}
					if len(refs) == 0 {
						refs = []leanparse.Ref{fileEraMeta.Ref}
					}
					if fileEraMeta.HasCorrection {
						hasCorr = true
						corrNote = fileEraMeta.CorrectionNote
					}
				}
				rec := DeclRecord{
					ID:             nextID,
					Name:           d.Name,
					Short:          d.Short,
					Kind:           d.Kind,
					Area:           area,
					Subarea:        subarea,
					Module:         d.Module,
					File:           d.File,
					Line:           d.Line,
					Sig:            d.Sig,
					Doc:            d.Doc,
					Mega:           d.Mega,
					HasCorrection:  hasCorr,
					CorrectionNote: corrNote,
					Lab:            d.Lab,
					Repo:           d.Repo,
					URL:            d.URL,
					FileTotalDecls: fileTotalDecls,
					FileTruncated:  fileTruncated,
					Refs:           refs,
				}
				if rec.Lab != "" {
					labPostings[rec.Lab] = append(labPostings[rec.Lab], nextID)
				}
				if rec.Repo != "" {
					repoPostings[rec.Repo] = append(repoPostings[rec.Repo], nextID)
				}
				if rec.HasCorrection {
					correctionPostings = append(correctionPostings, nextID)
				}
				emitSemanticDoc(&rec, rec.Mega || rec.Kind == "megatheorem")
				curBlock = append(curBlock, rec)
				if len(curBlock) == DeclBlockSize {
					if err := flushDeclBlock(); err != nil {
						_ = batch.Close()
						return nil, err
					}
				}

				if len(rec.Refs) > 0 || len(modRefs) > 0 {
					annotatedCount++
				}
				if rec.Area != "" {
					fileAreas[rec.Area] = struct{}{}
					areaPostings[rec.Area] = append(areaPostings[rec.Area], nextID)
					if rec.Mega {
						areaMegaCount[rec.Area]++
					}
					if rec.Subarea != "" {
						sk := rec.Area + "/" + rec.Subarea
						subareaPostings[sk] = append(subareaPostings[sk], nextID)
						if rec.Mega {
							subareaMegaCount[sk]++
						}
						subSet := areaSubareas[rec.Area]
						if subSet == nil {
							subSet = make(map[string]struct{}, 16)
							areaSubareas[rec.Area] = subSet
						}
						subSet[rec.Subarea] = struct{}{}
					}
				}
				if rec.Kind != "" {
					kindPostings[rec.Kind] = append(kindPostings[rec.Kind], nextID)
				}
				if rec.Module != "" {
					modPostings[rec.Module] = append(modPostings[rec.Module], nextID)
				}
				if rec.Mega {
					megaPostings = append(megaPostings, nextID)
				}
				isCarrier := leanparse.IsCarrierKind(rec.Kind)
				if isCarrier {
					carrierPostings = append(carrierPostings, nextID)
				}

				// Track deduplicated cited papers for this declaration.
				effRefs := rec.Refs
				if len(effRefs) == 0 {
					effRefs = modRefs
				}
				if len(effRefs) > 0 {
					var seenPaperIDs [leanparse.MaxRefsPerDecl]string
					seenCount := 0
					var graphDeclInit bool
					var graphDecl paperGraphDecl
					for _, ref := range effRefs {
						pid := PaperID(ref)
						if pid == "" {
							continue
						}
						dup := false
						for j := 0; j < seenCount; j++ {
							if seenPaperIDs[j] == pid {
								dup = true
								break
							}
						}
						if dup {
							continue
						}
						if seenCount < len(seenPaperIDs) {
							seenPaperIDs[seenCount] = pid
							seenCount++
						}

						pa := papers[pid]
						if pa == nil {
							pa = &paperAccum{
								id:         pid,
								title:      ref.Title,
								authors:    ref.Authors,
								year:       ref.Year,
								doi:        ref.DOI,
								url:        ref.URL,
								areaCounts: make(map[string]int, 2),
								subareaSet: make(map[string]struct{}, 4),
								moduleSet:  make(map[string]struct{}, 4),
							}
							papers[pid] = pa
						} else {
							if len(ref.Title) > len(pa.title) {
								pa.title = ref.Title
							}
							if pa.authors == "" && ref.Authors != "" {
								pa.authors = ref.Authors
							}
							if pa.year == 0 && ref.Year != 0 {
								pa.year = ref.Year
							}
							if pa.doi == "" && ref.DOI != "" {
								pa.doi = ref.DOI
							}
							if pa.url == "" && ref.URL != "" {
								pa.url = ref.URL
							}
						}

						pa.totalDecls++
						if rec.Mega {
							pa.megatheorems++
						}
						if len(pa.decls) < maxDeclsPerPaper {
							pa.decls = append(pa.decls, nextID)
						} else if rec.Mega && len(pa.extraMegas) < maxDeclsPerPaper {
							pa.extraMegas = append(pa.extraMegas, nextID)
						}
						if !graphDeclInit {
							graphDeclInit = true
							var shortHash uint64
							if len(rec.Short) >= 3 {
								shortHash = fnv64a(rec.Short)
							}
							var qualRefHashes, shortRefHashes []uint64
							if len(d.BodyRefs) > 0 {
								limit := len(d.BodyRefs)
								if limit > maxGraphRefsPerDecl {
									limit = maxGraphRefsPerDecl
								}
								for _, bref := range d.BodyRefs[:limit] {
									if strings.IndexByte(bref, '.') >= 0 {
										qualRefHashes = append(qualRefHashes, fnv64a(bref))
									} else if len(bref) >= 3 {
										shortRefHashes = append(shortRefHashes, fnv64a(bref))
									}
								}
							}
							var flags uint8
							if rec.Mega {
								flags |= graphFlagMega
							}
							if isMainTheoremFile(rec.File) {
								flags |= graphFlagIsMainFile
							}
							var line uint32
							if rec.Line > 0 {
								line = uint32(rec.Line)
							}
							graphDecl = paperGraphDecl{
								id:             rec.ID,
								line:           line,
								kindCode:       graphKindCode(rec.Kind),
								flags:          flags,
								nameHash:       fnv64a(rec.Name),
								shortHash:      shortHash,
								modHash:        fnv64a(rec.Module),
								fileHash:       fnv64a(rec.File),
								qualRefHashes:  qualRefHashes,
								shortRefHashes: shortRefHashes,
							}
						}
						pa.addGraphDecl(graphDecl)

						if rec.Area != "" {
							pa.areaCounts[rec.Area]++
							aps := areaPaperStats[rec.Area]
							if aps == nil {
								aps = make(map[string]*areaPaperStat, 64)
								areaPaperStats[rec.Area] = aps
							}
							st := aps[pid]
							if st == nil {
								st = &areaPaperStat{}
								aps[pid] = st
							}
							st.decls++
							if rec.Mega {
								st.megas++
							}

							if rec.Subarea != "" {
								sk := rec.Area + "/" + rec.Subarea
								sps := subareaPaperSets[sk]
								if sps == nil {
									sps = make(map[string]struct{}, 16)
									subareaPaperSets[sk] = sps
								}
								sps[pid] = struct{}{}
								if _, exists := pa.subareaSet[rec.Subarea]; !exists && len(pa.subareas) < maxSubareasPerPaper {
									pa.subareaSet[rec.Subarea] = struct{}{}
									pa.subareas = append(pa.subareas, rec.Subarea)
								}
							}
						}
						if rec.Module != "" {
							if _, exists := pa.moduleSet[rec.Module]; !exists && len(pa.modules) < maxModulesPerPaper {
								pa.moduleSet[rec.Module] = struct{}{}
								pa.modules = append(pa.modules, rec.Module)
							}
						}
					}
				}

				// Track high-signal landmark megatheorems per area for Atlas.Featured.
				if rec.Mega {
					fScore := 0
					if rec.Doc != "" {
						fScore += 100
						if len(rec.Doc) >= 40 {
							fScore += 20
						}
					}
					if len(effRefs) > 0 {
						fScore += 100
					}
					if rec.Sig != "" {
						fScore += 10
					}
					featRec := rec
					if len(effRefs) > 0 {
						refsCopy := make([]leanparse.Ref, len(effRefs))
						copy(refsCopy, effRefs)
						populateRefPaperIDs(refsCopy)
						featRec.Refs = refsCopy
					}
					featuredByArea[rec.Area] = insertFeaturedCandidate(featuredByArea[rec.Area], featuredCandidate{
						rec:   featRec,
						score: fScore,
					})
				}

				// Index module-level citation tokens for carriers, megatheorems, and the
				// first 5 decls in the module so author/title searches find them without
				// bloating postings across every auxiliary lemma.
				var extraRefs []leanparse.Ref
				if len(rec.Refs) == 0 && len(modRefs) > 0 && (modDeclIdx < 5 || isCarrier || rec.Mega) {
					extraRefs = modRefs
				}
				for _, tok := range TokenizeDeclWithExtraRefs(&rec, extraRefs) {
					tokPostings[tok] = append(tokPostings[tok], nextID)
				}
				modDeclIdx++
			}
			for a := range fileAreas {
				areaFiles[a]++
			}
			results[ri].decls = nil
		}

		if chunkEnd%5000 < chunkSize || chunkEnd == len(tasks) {
			if len(tasks) >= 1000 {
				fmt.Fprintf(os.Stderr, "[treedb-index] parsed %d/%d files (%d decls, %d tokens) in %s\n",
					chunkEnd, len(tasks), nextID, len(tokPostings), time.Since(buildStart).Round(time.Millisecond))
			}
		}
	}
	// Release parsing-only structures immediately after the Lean file loop.
	tasks = nil
	eraPapersBySrc = nil
	ann = nil
	modRefsWritten = nil

	// Ingest non-Lean manuscripts & project READMEs (OpenAI CONTENTS.md, Anthropic, Axiom, DeepMind era papers).
	for _, et := range extraDecls {
		d := et.decl
		nextID++
		repoSummaries[et.srcIdx].Decls++
		rec := DeclRecord{
			ID:             nextID,
			Name:           d.Name,
			Short:          d.Short,
			Kind:           d.Kind,
			Area:           d.Area,
			Subarea:        d.Subarea,
			Module:         d.Module,
			File:           d.File,
			Line:           d.Line,
			Sig:            d.Sig,
			Doc:            d.Doc,
			Mega:           d.Mega,
			HasCorrection:  d.HasCorrection,
			CorrectionNote: d.CorrectionNote,
			Lab:            d.Lab,
			Repo:           d.Repo,
			URL:            d.URL,
			Refs:           d.Refs,
		}
		if len(rec.Refs) > 0 {
			populateRefPaperIDs(rec.Refs)
		}
		curBlock = append(curBlock, rec)
		if len(curBlock) == DeclBlockSize {
			if err := flushDeclBlock(); err != nil {
				_ = batch.Close()
				return nil, err
			}
		}
		if len(rec.Refs) > 0 {
			annotatedCount++
			for _, ref := range rec.Refs {
				pid := ref.PaperID
				if pid == "" {
					continue
				}
				pa := papers[pid]
				if pa == nil {
					pa = &paperAccum{
						id:             pid,
						title:          ref.Title,
						authors:        ref.Authors,
						year:           ref.Year,
						doi:            ref.DOI,
						url:            ref.URL,
						repo:           rec.Repo,
						hasCorrection:  rec.HasCorrection,
						correctionNote: rec.CorrectionNote,
						areaCounts:     make(map[string]int, 2),
						subareaSet:     make(map[string]struct{}, 4),
						moduleSet:      make(map[string]struct{}, 4),
					}
					papers[pid] = pa
				} else {
					if rec.HasCorrection && !pa.hasCorrection {
						pa.hasCorrection = true
						pa.correctionNote = rec.CorrectionNote
					}
					if pa.repo == "" && rec.Repo != "" {
						pa.repo = rec.Repo
					}
				}
				pa.totalDecls++
				if len(pa.decls) < maxDeclsPerPaper {
					pa.decls = append(pa.decls, nextID)
				}
				if rec.Area != "" {
					pa.areaCounts[rec.Area]++
					aps := areaPaperStats[rec.Area]
					if aps == nil {
						aps = make(map[string]*areaPaperStat, 64)
						areaPaperStats[rec.Area] = aps
					}
					st := aps[pid]
					if st == nil {
						st = &areaPaperStat{}
						aps[pid] = st
					}
					st.decls++
				}
			}
		}
		if rec.Lab != "" {
			labPostings[rec.Lab] = append(labPostings[rec.Lab], nextID)
		}
		if rec.Repo != "" {
			repoPostings[rec.Repo] = append(repoPostings[rec.Repo], nextID)
		}
		if rec.HasCorrection {
			correctionPostings = append(correctionPostings, nextID)
		}
		emitSemanticDoc(&rec, true)
		if rec.Area != "" {
			areaPostings[rec.Area] = append(areaPostings[rec.Area], nextID)
			areaFiles[rec.Area]++
			if rec.Subarea != "" {
				sk := rec.Area + "/" + rec.Subarea
				subareaPostings[sk] = append(subareaPostings[sk], nextID)
				if areaSubareas[rec.Area] == nil {
					areaSubareas[rec.Area] = make(map[string]struct{}, 8)
				}
				areaSubareas[rec.Area][rec.Subarea] = struct{}{}
			}
		}
		if rec.Kind != "" {
			kindPostings[rec.Kind] = append(kindPostings[rec.Kind], nextID)
		}
		for _, tok := range TokenizeDeclWithExtraRefs(&rec, nil) {
			tokPostings[tok] = append(tokPostings[tok], nextID)
		}
	}
	extraDecls = nil
	if err := flushDeclBlock(); err != nil {
		_ = batch.Close()
		return nil, err
	}
	if err := flushBatch(); err != nil {
		return nil, fmt.Errorf("flush final decl batch: %w", err)
	}
	if err := db.Checkpoint(); err != nil {
		_ = batch.Close()
		return nil, fmt.Errorf("checkpoint after decls: %w", err)
	}

	writePostingMap := func(prefixFn func(string) []byte, m map[string][]uint32) error {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if err := batch.Set(prefixFn(k), EncodePostings(m[k])); err != nil {
				return err
			}
			inBatch++
			if inBatch >= batchSize {
				if err := flushBatch(); err != nil {
					return err
				}
			}
		}
		return nil
	}

	if err := writePostingMap(KeyTok, tokPostings); err != nil {
		_ = batch.Close()
		return nil, fmt.Errorf("write tok postings: %w", err)
	}
	tokPostings = nil
	if err := writePostingMap(KeyLab, labPostings); err != nil {
		_ = batch.Close()
		return nil, fmt.Errorf("write lab postings: %w", err)
	}
	if err := writePostingMap(KeyRepo, repoPostings); err != nil {
		_ = batch.Close()
		return nil, fmt.Errorf("write repo postings: %w", err)
	}
	repoPostings = nil
	if len(correctionPostings) > 0 {
		if err := batch.Set(KeyCorrectionAll, EncodePostings(correctionPostings)); err != nil {
			_ = batch.Close()
			return nil, fmt.Errorf("write correction postings: %w", err)
		}
		inBatch++
	}
	if err := writePostingMap(KeyArea, areaPostings); err != nil {
		_ = batch.Close()
		return nil, fmt.Errorf("write area postings: %w", err)
	}
	if err := writePostingMap(func(k string) []byte { return []byte("subarea:" + k) }, subareaPostings); err != nil {
		_ = batch.Close()
		return nil, fmt.Errorf("write subarea postings: %w", err)
	}
	subareaDeclCounts := make(map[string]int, len(subareaPostings))
	for sk, ids := range subareaPostings {
		subareaDeclCounts[sk] = len(ids)
	}
	subareaPostings = nil
	if err := writePostingMap(KeyKind, kindPostings); err != nil {
		_ = batch.Close()
		return nil, fmt.Errorf("write kind postings: %w", err)
	}
	if err := writePostingMap(KeyMod, modPostings); err != nil {
		_ = batch.Close()
		return nil, fmt.Errorf("write mod postings: %w", err)
	}
	modPostings = nil
	if len(megaPostings) > 0 {
		if err := batch.Set(KeyMegaAll, EncodePostings(megaPostings)); err != nil {
			_ = batch.Close()
			return nil, fmt.Errorf("write mega postings: %w", err)
		}
		inBatch++
	}
	if len(carrierPostings) > 0 {
		if err := batch.Set(KeyCarrierAll, EncodePostings(carrierPostings)); err != nil {
			_ = batch.Close()
			return nil, fmt.Errorf("write carrier postings: %w", err)
		}
		inBatch++
	}
	// Write compact bundled facets (meta:facets) alongside individual keys so
	// cold browser queries load all facet posting lists in a single read while
	// preserving backward compatibility with legacy readers.
	facetsBundleBytes := EncodeFacetsBundle(&FacetsBundle{
		Labs:       labPostings,
		Areas:      areaPostings,
		Kinds:      kindPostings,
		Mega:       megaPostings,
		Carrier:    carrierPostings,
		Correction: correctionPostings,
	})
	if err := batch.Set(KeyFacetsBundle, facetsBundleBytes); err != nil {
		_ = batch.Close()
		return nil, fmt.Errorf("write facets bundle: %w", err)
	}
	inBatch++
	if inBatch >= batchSize {
		if err := flushBatch(); err != nil {
			return nil, fmt.Errorf("flush facets bundle batch: %w", err)
		}
	}

	// Capture facet counts and area names needed for atlas/manifest before
	// releasing all posting maps and reclaiming heap before paper/author serialization.
	areaNames := make([]string, 0, len(areaPostings))
	for a := range areaPostings {
		areaNames = append(areaNames, a)
	}
	sort.Strings(areaNames)
	manifestAreas := sortedFacets(areaPostings)
	manifestLabs := sortedFacets(labPostings)
	manifestKinds := sortedFacets(kindPostings)
	megaCount := len(megaPostings)
	correctionCount := len(correctionPostings)

	areaPostings = nil
	labPostings = nil
	kindPostings = nil
	megaPostings = nil
	carrierPostings = nil
	correctionPostings = nil
	runtime.GC()

	// Write area_papers:<Area> (top 150 per area).
	for _, area := range areaNames {
		aps := areaPaperStats[area]
		if len(aps) == 0 {
			continue
		}
		type rankedPaper struct {
			summary PaperSummary
			score   int
		}
		list := make([]rankedPaper, 0, len(aps))
		for pid, st := range aps {
			pa := papers[pid]
			if pa == nil {
				continue
			}
			list = append(list, rankedPaper{
				summary: pa.summary(area, st.decls, st.megas),
				score:   st.megas*3 + st.decls,
			})
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].score != list[j].score {
				return list[i].score > list[j].score
			}
			if list[i].summary.Title != list[j].summary.Title {
				return list[i].summary.Title < list[j].summary.Title
			}
			return list[i].summary.ID < list[j].summary.ID
		})
		if len(list) > maxPapersPerArea {
			list = list[:maxPapersPerArea]
		}
		topPapers := make([]PaperSummary, len(list))
		for i, rp := range list {
			topPapers[i] = rp.summary
		}
		rawPapers, err := json.Marshal(topPapers)
		if err != nil {
			_ = batch.Close()
			return nil, fmt.Errorf("marshal area_papers %s: %w", area, err)
		}
		if err := batch.Set(KeyAreaPapers(area), rawPapers); err != nil {
			_ = batch.Close()
			return nil, fmt.Errorf("write area_papers %s: %w", area, err)
		}
		inBatch++
		if inBatch >= batchSize {
			if err := flushBatch(); err != nil {
				return nil, fmt.Errorf("flush area_papers batch: %w", err)
			}
		}
	}

	// Write paper_meta:<id> and paper_decls:<id> for ALL papers so clicking any
	// formalized paper anywhere in search or author profiles opens its real Theorem Spine.
	allPaperIDs := make([]string, 0, len(papers))
	for pid := range papers {
		allPaperIDs = append(allPaperIDs, pid)
	}
	sort.Strings(allPaperIDs)
	for _, pid := range allPaperIDs {
		pa := papers[pid]
		if pa == nil {
			continue
		}
		metaBytes, err := json.Marshal(pa.summary("", -1, -1))
		if err != nil {
			_ = batch.Close()
			return nil, fmt.Errorf("marshal paper_meta %s: %w", pid, err)
		}
		if err := batch.Set(KeyPaperMeta(pid), metaBytes); err != nil {
			_ = batch.Close()
			return nil, fmt.Errorf("write paper_meta %s: %w", pid, err)
		}
		inBatch++
		if err := batch.Set(KeyPaperDecls(pid), EncodePostings(pa.finalDeclIDs())); err != nil {
			_ = batch.Close()
			return nil, fmt.Errorf("write paper_decls %s: %w", pid, err)
		}
		pa.decls = nil
		pa.extraMegas = nil
		inBatch++
		var blockCache map[uint32][]DeclRecord
		hydrateNode := func(id uint32) (ProofGraphNode, bool) {
			if id == 0 {
				return ProofGraphNode{}, false
			}
			if blockCache == nil {
				blockCache = make(map[uint32][]DeclRecord, 8)
			}
			blockID := (id - 1) / DeclBlockSize
			slot := int((id - 1) % DeclBlockSize)
			recs, ok := blockCache[blockID]
			if !ok {
				raw, err := db.Get(KeyDeclBlock(blockID))
				if err != nil || len(raw) == 0 {
					blockCache[blockID] = nil
					return ProofGraphNode{}, false
				}
				if err := json.Unmarshal(raw, &recs); err != nil {
					blockCache[blockID] = nil
					return ProofGraphNode{}, false
				}
				blockCache[blockID] = recs
			}
			if slot < len(recs) && recs[slot].ID == id {
				r := recs[slot]
				return ProofGraphNode{
					ID:     r.ID,
					Name:   r.Name,
					Short:  r.Short,
					Kind:   r.Kind,
					Mega:   r.Mega,
					Line:   r.Line,
					Module: r.Module,
					File:   r.File,
				}, true
			}
			for _, r := range recs {
				if r.ID == id {
					return ProofGraphNode{
						ID:     r.ID,
						Name:   r.Name,
						Short:  r.Short,
						Kind:   r.Kind,
						Mega:   r.Mega,
						Line:   r.Line,
						Module: r.Module,
						File:   r.File,
					}, true
				}
			}
			return ProofGraphNode{}, false
		}
		graph := buildPaperProofGraph(pa.graphDecls, pa.totalDecls, hydrateNode)
		pa.graphDecls = nil
		if graph != nil && len(graph.Edges) > 0 {
			graphBytes, err := json.Marshal(graph)
			if err != nil {
				_ = batch.Close()
				return nil, fmt.Errorf("marshal paper_graph %s: %w", pid, err)
			}
			if err := batch.Set(KeyPaperGraph(pid), graphBytes); err != nil {
				_ = batch.Close()
				return nil, fmt.Errorf("write paper_graph %s: %w", pid, err)
			}
			inBatch++
		}
		if inBatch >= batchSize {
			if err := flushBatch(); err != nil {
				return nil, fmt.Errorf("flush paper batch: %w", err)
			}
		}
	}

	// Build & write First-Class Authors Directory (meta:authors) and Collaboration Graph (author:<norm>).
	authorDirectory, authorDetails := buildAuthorsIndex(papers)
	if len(authorDirectory) > 0 {
		dirBytes, err := marshalAuthorSummaryList(authorDirectory)
		if err != nil {
			_ = batch.Close()
			return nil, fmt.Errorf("marshal authors directory: %w", err)
		}
		if err := batch.Set(KeyAuthorsDirectory, dirBytes); err != nil {
			_ = batch.Close()
			return nil, fmt.Errorf("write authors directory: %w", err)
		}
		inBatch++
		authorNorms := make([]string, 0, len(authorDetails))
		for norm := range authorDetails {
			authorNorms = append(authorNorms, norm)
		}
		sort.Strings(authorNorms)
		for _, norm := range authorNorms {
			detBytes, err := json.Marshal(authorDetails[norm])
			if err != nil {
				_ = batch.Close()
				return nil, fmt.Errorf("marshal author %s: %w", norm, err)
			}
			if err := batch.Set(KeyAuthorDetail(norm), detBytes); err != nil {
				_ = batch.Close()
				return nil, fmt.Errorf("write author %s: %w", norm, err)
			}
			inBatch++
			if inBatch >= batchSize {
				if err := flushBatch(); err != nil {
					return nil, fmt.Errorf("flush author batch: %w", err)
				}
			}
		}
	}

	// Build meta:atlas with area summaries, top 40 subareas per area, and up to
	// 12 diverse featured megatheorems.
	areas := manifestAreas
	kinds := manifestKinds

	atlasAreas := make([]AreaAtlasEntry, 0, len(areas))
	for _, af := range areas {
		subSet := areaSubareas[af.Name]
		subs := make([]SubareaSummary, 0, len(subSet))
		for sub := range subSet {
			sk := af.Name + "/" + sub
			subs = append(subs, SubareaSummary{
				Name:         sub,
				Decls:        subareaDeclCounts[sk],
				Megatheorems: subareaMegaCount[sk],
				Papers:       len(subareaPaperSets[sk]),
			})
		}
		sort.Slice(subs, func(i, j int) bool {
			if subs[i].Decls != subs[j].Decls {
				return subs[i].Decls > subs[j].Decls
			}
			return subs[i].Name < subs[j].Name
		})
		if len(subs) > maxSubareasPerArea {
			subs = subs[:maxSubareasPerArea]
		}
		atlasAreas = append(atlasAreas, AreaAtlasEntry{
			Name:         af.Name,
			Description:  tax.AreaDescription(af.Name),
			Decls:        af.Count,
			Files:        areaFiles[af.Name],
			Megatheorems: areaMegaCount[af.Name],
			Papers:       len(areaPaperStats[af.Name]),
			Subareas:     subs,
		})
	}

	featured := make([]DeclRecord, 0, maxFeaturedMegas)
	featuredSeen := make(map[uint32]struct{}, maxFeaturedMegas)
	// Pass 1: pick at most 1 top-scoring megatheorem per area for diversity.
	for _, ae := range atlasAreas {
		if len(featured) >= maxFeaturedMegas {
			break
		}
		cands := featuredByArea[ae.Name]
		if len(cands) == 0 {
			continue
		}
		featured = append(featured, cands[0].rec)
		featuredSeen[cands[0].rec.ID] = struct{}{}
	}
	// Pass 2: if fewer than maxFeaturedMegas areas had megatheorems, fill remaining
	// slots from remaining candidates sorted by score desc, then ID asc.
	if len(featured) < maxFeaturedMegas {
		var extras []featuredCandidate
		for _, cands := range featuredByArea {
			for _, c := range cands {
				if _, used := featuredSeen[c.rec.ID]; !used {
					extras = append(extras, c)
				}
			}
		}
		sort.Slice(extras, func(i, j int) bool {
			if extras[i].score != extras[j].score {
				return extras[i].score > extras[j].score
			}
			return extras[i].rec.ID < extras[j].rec.ID
		})
		for _, c := range extras {
			if len(featured) >= maxFeaturedMegas {
				break
			}
			featured = append(featured, c.rec)
			featuredSeen[c.rec.ID] = struct{}{}
		}
	}

	atlasBytes, err := json.Marshal(&AtlasData{
		Areas:    atlasAreas,
		Featured: featured,
	})
	if err != nil {
		_ = batch.Close()
		return nil, fmt.Errorf("marshal atlas: %w", err)
	}
	if err := batch.Set(KeyAtlas, atlasBytes); err != nil {
		_ = batch.Close()
		return nil, fmt.Errorf("write atlas: %w", err)
	}
	inBatch++

	sort.Slice(repoSummaries, func(i, j int) bool {
		if repoSummaries[i].Decls != repoSummaries[j].Decls {
			return repoSummaries[i].Decls > repoSummaries[j].Decls
		}
		return repoSummaries[i].Repo < repoSummaries[j].Repo
	})

	manifest := &Manifest{
		SchemaVersion:    SchemaVersion,
		CommitSHA:        opts.CommitSHA,
		BuiltAt:          time.Now().UTC().Format(time.RFC3339),
		TotalFiles:       totalFiles,
		TotalDecls:       int(nextID),
		MaxDeclsPerFile:  opts.MaxDeclsPerFile,
		MegatheoremCount: megaCount,
		AnnotatedCount:   annotatedCount,
		CorrectionCount:  correctionCount,
		AuthorCount:      len(authorDirectory),
		Labs:             manifestLabs,
		Repos:            repoSummaries,
		Areas:            areas,
		Kinds:            kinds,
	}
	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		_ = batch.Close()
		return nil, fmt.Errorf("marshal manifest: %w", err)
	}
	if err := batch.Set(KeyManifest, manifestBytes); err != nil {
		_ = batch.Close()
		return nil, fmt.Errorf("write manifest: %w", err)
	}
	inBatch++
	if err := flushBatch(); err != nil {
		return nil, fmt.Errorf("flush postings batch: %w", err)
	}
	if err := batch.Close(); err != nil {
		return nil, fmt.Errorf("close batch: %w", err)
	}

	if err := db.Checkpoint(); err != nil {
		return nil, fmt.Errorf("final checkpoint: %w", err)
	}
	closed = true
	if err := db.Close(); err != nil {
		return nil, fmt.Errorf("close db: %w", err)
	}
	return manifest, nil
}

// buildPaperProofGraph resolves directed intra-paper proof-body dependencies
// (from -> to, where `to` references `from` in its signature or proof body)
// purely on pointer-free uint32 IDs and uint64 FNV-1a hashes, then hydrates
// ProofGraphNode metadata via hydrateNode ONLY for the final <= 64 winning
// nodes after backward prerequisite BFS and edge capping.
func buildPaperProofGraph(decls []paperGraphDecl, totalDecls int, hydrateNode func(id uint32) (ProofGraphNode, bool)) *PaperProofGraph {
	if len(decls) < 2 {
		return nil
	}

	byFull := make(map[uint64][]int, len(decls))
	byShort := make(map[uint64][]int, len(decls))
	idxByID := make(map[uint32]int, len(decls))
	for i, d := range decls {
		idxByID[d.id] = i
		if d.nameHash != 0 {
			byFull[d.nameHash] = append(byFull[d.nameHash], i)
		}
		if d.shortHash != 0 {
			byShort[d.shortHash] = append(byShort[d.shortHash], i)
		}
	}

	pickCandidate := func(cands []int, to paperGraphDecl) (int, bool) {
		bestIdx := -1
		bestSameMod := false
		for _, ci := range cands {
			from := decls[ci]
			if from.id == to.id {
				continue
			}
			if from.fileHash != 0 && from.fileHash == to.fileHash && from.line >= to.line {
				continue
			}
			sameMod := from.modHash != 0 && from.modHash == to.modHash
			if bestIdx < 0 {
				bestIdx = ci
				bestSameMod = sameMod
				continue
			}
			if sameMod != bestSameMod {
				if sameMod {
					bestIdx = ci
					bestSameMod = true
				}
				continue
			}
			best := decls[bestIdx]
			if from.fileHash != 0 && from.fileHash == to.fileHash && best.fileHash == to.fileHash {
				// Closest preceding declaration in the same file.
				if from.line > best.line {
					bestIdx = ci
				}
				continue
			}
			if from.id < best.id {
				bestIdx = ci
			}
		}
		if bestIdx < 0 {
			return -1, false
		}
		return bestIdx, true
	}

	var edges []ProofGraphEdge
	for _, to := range decls {
		if len(to.qualRefHashes) == 0 && len(to.shortRefHashes) == 0 {
			continue
		}
		seenFrom := make(map[uint32]struct{}, 8)
		var qualifiedShortMatched map[uint64]struct{}

		// Pass 1: resolve qualified (dotted) references first.
		for _, refHash := range to.qualRefHashes {
			cands := byFull[refHash]
			if len(cands) == 0 {
				continue
			}
			if ci, ok := pickCandidate(cands, to); ok {
				from := decls[ci]
				fromID := from.id
				if _, dup := seenFrom[fromID]; !dup {
					seenFrom[fromID] = struct{}{}
					edges = append(edges, ProofGraphEdge{From: fromID, To: to.id})
				}
				if from.shortHash != 0 {
					if qualifiedShortMatched == nil {
						qualifiedShortMatched = make(map[uint64]struct{}, 4)
					}
					qualifiedShortMatched[from.shortHash] = struct{}{}
				}
			}
		}

		// Pass 2: resolve unqualified short-name references.
		for _, refHash := range to.shortRefHashes {
			if qualifiedShortMatched != nil {
				if _, already := qualifiedShortMatched[refHash]; already {
					continue
				}
			}
			cands := byShort[refHash]
			if len(cands) == 0 {
				continue
			}
			if ci, ok := pickCandidate(cands, to); ok {
				fromID := decls[ci].id
				if _, dup := seenFrom[fromID]; !dup {
					seenFrom[fromID] = struct{}{}
					edges = append(edges, ProofGraphEdge{From: fromID, To: to.id})
				}
			}
		}
	}

	if len(edges) == 0 {
		return nil
	}

	inAdj := make(map[uint32][]uint32, len(decls))
	outDegree := make(map[uint32]int, len(decls))
	degree := make(map[uint32]int, len(decls))
	for _, e := range edges {
		inAdj[e.To] = append(inAdj[e.To], e.From)
		outDegree[e.From]++
		degree[e.From]++
		degree[e.To]++
	}

	countAncestors := func(start uint32) int {
		visited := make(map[uint32]struct{}, 16)
		visited[start] = struct{}{}
		queue := []uint32{start}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, prev := range inAdj[cur] {
				if _, ok := visited[prev]; !ok {
					visited[prev] = struct{}{}
					queue = append(queue, prev)
				}
			}
		}
		return len(visited) - 1
	}

	// Identify up to maxMainTheoremsPerPaper (3) Main Theorem(s) for the paper.
	// Candidates must have inDegree > 0 so backward prerequisite traversal is non-empty.
	type mainCand struct {
		id        uint32
		line      uint32
		score     int
		ancestors int
	}

	var mainFileCands []mainCand
	var sinkThmCands []mainCand
	var anyThmCands []mainCand
	var fallbackDefCands []mainCand

	for id, inList := range inAdj {
		if len(inList) == 0 {
			continue
		}
		di, ok := idxByID[id]
		if !ok {
			continue
		}
		d := decls[di]
		anc := countAncestors(id)
		isMega := d.isMega()
		isMainFile := d.isMainFile()
		isSink := outDegree[id] == 0

		score := anc*100 + len(inList)*10
		if isMega {
			score += 1_000_000
		}
		if isMainFile {
			if d.kindCode == graphKindTheorem || isMega {
				score += 500_000
			} else if d.kindCode == graphKindLemma {
				score += 300_000
			}
		}
		if isSink {
			score += 100_000
		}
		if d.kindCode == graphKindTheorem {
			score += 5_000
		}
		c := mainCand{id: d.id, line: d.line, score: score, ancestors: anc}

		if d.isTheorem() {
			anyThmCands = append(anyThmCands, c)
			if isMainFile {
				mainFileCands = append(mainFileCands, c)
			}
			if isSink || isMega {
				sinkThmCands = append(sinkThmCands, c)
			}
		} else {
			fallbackDefCands = append(fallbackDefCands, c)
		}
	}

	sortMainCands := func(cands []mainCand) {
		sort.Slice(cands, func(i, j int) bool {
			if cands[i].score != cands[j].score {
				return cands[i].score > cands[j].score
			}
			if cands[i].ancestors != cands[j].ancestors {
				return cands[i].ancestors > cands[j].ancestors
			}
			if cands[i].line != cands[j].line {
				return cands[i].line > cands[j].line
			}
			return cands[i].id < cands[j].id
		})
	}

	var chosenPool []mainCand
	switch {
	case len(mainFileCands) > 0:
		chosenPool = mainFileCands
	case len(sinkThmCands) > 0:
		chosenPool = sinkThmCands
	case len(anyThmCands) > 0:
		chosenPool = anyThmCands
	default:
		chosenPool = fallbackDefCands
	}
	sortMainCands(chosenPool)

	mainIDs := make([]uint32, 0, min(len(chosenPool), maxMainTheoremsPerPaper))
	for i := 0; i < len(chosenPool) && len(mainIDs) < maxMainTheoremsPerPaper; i++ {
		mainIDs = append(mainIDs, chosenPool[i].id)
	}
	if len(mainIDs) == 0 {
		return nil
	}

	// Goal-directed backward prerequisite BFS from mainIDs, bounded to
	// maxGraphNodesPerPaper (64), preferring shortest paths to mainIDs and
	// theorem/lemma nodes over trivial helper defs.
	selectedDist := make(map[uint32]int, min(len(idxByID), maxGraphNodesPerPaper))
	frontier := make([]uint32, 0, len(mainIDs))
	for _, id := range mainIDs {
		if _, seen := selectedDist[id]; !seen {
			selectedDist[id] = 0
			frontier = append(frontier, id)
		}
	}
	for dist := 1; len(frontier) > 0 && len(selectedDist) < maxGraphNodesPerPaper; dist++ {
		nextSet := make(map[uint32]struct{}, len(frontier)*2)
		for _, toID := range frontier {
			for _, fromID := range inAdj[toID] {
				if _, seen := selectedDist[fromID]; !seen {
					nextSet[fromID] = struct{}{}
				}
			}
		}
		if len(nextSet) == 0 {
			break
		}
		nextLevel := make([]uint32, 0, len(nextSet))
		for id := range nextSet {
			nextLevel = append(nextLevel, id)
		}
		sort.Slice(nextLevel, func(i, j int) bool {
			di, dj := decls[idxByID[nextLevel[i]]], decls[idxByID[nextLevel[j]]]
			ri, rj := di.kindRank(), dj.kindRank()
			if ri != rj {
				return ri < rj
			}
			degi := degree[di.id]
			degj := degree[dj.id]
			if degi != degj {
				return degi > degj
			}
			return di.id < dj.id
		})
		remaining := maxGraphNodesPerPaper - len(selectedDist)
		if len(nextLevel) > remaining {
			nextLevel = nextLevel[:remaining]
		}
		for _, id := range nextLevel {
			selectedDist[id] = dist
		}
		frontier = nextLevel
	}

	filtered := edges[:0]
	for _, e := range edges {
		if _, okF := selectedDist[e.From]; okF {
			if _, okT := selectedDist[e.To]; okT {
				filtered = append(filtered, e)
			}
		}
	}
	edges = filtered

	if len(edges) == 0 {
		return nil
	}

	if len(edges) > maxGraphEdgesPerPaper {
		sort.Slice(edges, func(i, j int) bool {
			ei, ej := edges[i], edges[j]
			distI := max(selectedDist[ei.From], selectedDist[ei.To])
			distJ := max(selectedDist[ej.From], selectedDist[ej.To])
			if distI != distJ {
				return distI < distJ
			}
			ri := min(decls[idxByID[ei.From]].kindRank(), decls[idxByID[ei.To]].kindRank())
			rj := min(decls[idxByID[ej.From]].kindRank(), decls[idxByID[ej.To]].kindRank())
			if ri != rj {
				return ri < rj
			}
			di := degree[ei.From] + degree[ei.To]
			dj := degree[ej.From] + degree[ej.To]
			if di != dj {
				return di > dj
			}
			if ei.From != ej.From {
				return ei.From < ej.From
			}
			return ei.To < ej.To
		})
		edges = edges[:maxGraphEdgesPerPaper]
	}

	// Keep only nodes referenced by the final edge set, sorted deterministically,
	// and hydrate full ProofGraphNode metadata only for these <= 64 winners.
	finalSet := make(map[uint32]struct{}, len(selectedDist))
	for _, e := range edges {
		finalSet[e.From] = struct{}{}
		finalSet[e.To] = struct{}{}
	}
	finalIDs := make([]uint32, 0, len(finalSet))
	for id := range finalSet {
		finalIDs = append(finalIDs, id)
	}
	sort.Slice(finalIDs, func(i, j int) bool {
		return finalIDs[i] < finalIDs[j]
	})
	nodes := make([]ProofGraphNode, 0, len(finalIDs))
	if hydrateNode != nil {
		for _, id := range finalIDs {
			if n, ok := hydrateNode(id); ok {
				nodes = append(nodes, n)
			}
		}
	}
	finalMainIDs := make([]uint32, 0, len(mainIDs))
	for _, id := range mainIDs {
		if _, ok := finalSet[id]; ok {
			finalMainIDs = append(finalMainIDs, id)
		}
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].From != edges[j].From {
			return edges[i].From < edges[j].From
		}
		return edges[i].To < edges[j].To
	})

	if totalDecls < len(nodes) {
		totalDecls = len(nodes)
	}
	return &PaperProofGraph{
		Nodes:      nodes,
		Edges:      edges,
		MainIDs:    finalMainIDs,
		TotalDecls: totalDecls,
	}
}

func sortedFacets(m map[string][]uint32) []FacetCount {
	out := make([]FacetCount, 0, len(m))
	for k, v := range m {
		out = append(out, FacetCount{Name: k, Count: len(v)})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Keep a compile-time reference to treedb.DB for clarity.
var _ *treedb.DB
