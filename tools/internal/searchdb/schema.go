package searchdb

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/snissn/frontier-math/tools/internal/leanparse"
	"github.com/snissn/frontier-math/tools/internal/objsearch"
)

const (
	SchemaVersion         = 1
	DeclBlockSize         = 64
	MaxTokensPerDecl      = 36
	MaxTokensPerRichDoc   = 128
	DefaultSearchLimit    = 25
	MaxSearchLimit        = 100
	DefaultRangeBlockSize = 128 * 1024
	DefaultMetaFileName   = "formal-papers-meta.tar.gz"
)

var (
	KeyManifest         = []byte("meta:manifest")
	KeyAtlas            = []byte("meta:atlas")
	KeyAuthorsDirectory = []byte("meta:authors")
	KeyFacetsBundle     = []byte("meta:facets")
	KeyMegaAll          = []byte("mega:all")
	KeyCarrierAll       = []byte("carrier:all")
	KeyCorrectionAll    = []byte("correction:all")
)

// FacetCount is a named count entry for area/kind histograms.
type FacetCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// RemoteSegmentMeta describes an immutable remote value-log or leaf-log segment
// served via HTTP Range requests in lazy browser mode.
type RemoteSegmentMeta struct {
	Path   string `json:"path"`
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	Blocks int    `json:"blocks"`
	SHA256 string `json:"sha256"`
}

// RepoSummary summarizes a single upstream frontier AI lab repository included
// in the unified multi-repo index.
type RepoSummary struct {
	ID              string `json:"id"`
	Lab             string `json:"lab"`
	Repo            string `json:"repo"`
	Branch          string `json:"branch,omitempty"`
	CommitSHA       string `json:"commit_sha,omitempty"`
	Description     string `json:"description,omitempty"`
	Decls           int    `json:"decls"`
	Files           int    `json:"files"`
	Manuscripts     int    `json:"manuscripts,omitempty"`
	MaxDeclsPerFile int    `json:"max_decls_per_file,omitempty"`
}

// Manifest describes a built TreeDB pack and its indexed corpus statistics.
type Manifest struct {
	SchemaVersion    int                 `json:"schema_version"`
	CommitSHA        string              `json:"commit_sha,omitempty"`
	BuiltAt          string              `json:"built_at"`
	PackFile         string              `json:"pack_file,omitempty"`
	PackBytes        int64               `json:"pack_bytes,omitempty"`
	PackSHA256       string              `json:"pack_sha256,omitempty"`
	MetaFile         string              `json:"meta_file,omitempty"`
	MetaBytes        int64               `json:"meta_bytes,omitempty"`
	MetaSHA256       string              `json:"meta_sha256,omitempty"`
	BlockSize        int                 `json:"block_size,omitempty"`
	RemoteSegments   []RemoteSegmentMeta `json:"remote_segments,omitempty"`
	IndexDBBytes     int64               `json:"index_db_bytes,omitempty"`
	TotalFiles       int                 `json:"total_files"`
	TotalDecls       int                 `json:"total_decls"`
	MaxDeclsPerFile  int                 `json:"max_decls_per_file,omitempty"`
	MegatheoremCount int                 `json:"megatheorem_count"`
	AnnotatedCount   int                 `json:"annotated_count"`
	CorrectionCount  int                 `json:"correction_count,omitempty"`
	AuthorCount      int                 `json:"author_count,omitempty"`
	Labs             []FacetCount        `json:"labs,omitempty"`
	Repos            []RepoSummary       `json:"repos,omitempty"`
	Areas            []FacetCount        `json:"areas"`
	Kinds            []FacetCount        `json:"kinds"`
}

// DeclRecord is the compact JSON record stored under `decl:<uint32be>`.
type DeclRecord struct {
	ID             uint32          `json:"id"`
	Name           string          `json:"name"`
	Short          string          `json:"short"`
	Kind           string          `json:"kind"`
	Area           string          `json:"area"`
	Subarea        string          `json:"subarea"`
	Module         string          `json:"module"`
	File           string          `json:"file"`
	Line           int             `json:"line"`
	Sig            string          `json:"sig,omitempty"`
	Doc            string          `json:"doc,omitempty"`
	Mega           bool            `json:"mega,omitempty"`
	HasCorrection  bool            `json:"has_correction,omitempty"`
	CorrectionNote string          `json:"correction_note,omitempty"`
	Lab            string          `json:"lab,omitempty"`
	Repo           string          `json:"repo,omitempty"`
	URL            string          `json:"url,omitempty"`
	FileTotalDecls int             `json:"file_total_decls,omitempty"`
	FileTruncated  bool            `json:"file_truncated,omitempty"`
	Refs           []leanparse.Ref `json:"refs,omitempty"`
}

// SearchQuery defines the parameters accepted by Engine.Search.
type SearchQuery struct {
	Q               string `json:"q"`
	Lab             string `json:"lab,omitempty"`
	Repo            string `json:"repo,omitempty"`
	Area            string `json:"area,omitempty"`
	Subarea         string `json:"subarea,omitempty"`
	Kind            string `json:"kind,omitempty"`
	MegaOnly        bool   `json:"megaOnly,omitempty"`
	CarriersOnly    bool   `json:"carriersOnly,omitempty"`
	CorrectionsOnly bool   `json:"correctionsOnly,omitempty"`
	Semantic        bool   `json:"semantic,omitempty"`
	Sort            string `json:"sort,omitempty"`
	Limit           int    `json:"limit,omitempty"`
	Offset          int    `json:"offset,omitempty"`
}

// Facets contains live facet counts computed on uint32 docID lists.
type Facets struct {
	Labs         []FacetCount `json:"labs,omitempty"`
	Repos        []FacetCount `json:"repos,omitempty"`
	Areas        []FacetCount `json:"areas"`
	Kinds        []FacetCount `json:"kinds"`
	Megatheorems int          `json:"megatheorems"`
	Carriers     int          `json:"carriers"`
	Corrections  int          `json:"corrections,omitempty"`
}

// SearchResult is returned by Engine.Search.
type SearchResult struct {
	Hits       []DeclRecord `json:"hits"`
	Total      int          `json:"total"`
	Facets     Facets       `json:"facets"`
	ElapsedMs  float64      `json:"elapsedMs"`
	SearchMode string       `json:"searchMode,omitempty"` // "lexical" | "hybrid" | "semantic"
}

// StatsResult is returned by Engine.Stats.
type StatsResult struct {
	Manifest Manifest                `json:"manifest"`
	Config   *objsearch.SearchConfig `json:"config,omitempty"`
	Labs     []FacetCount            `json:"labs,omitempty"`
	Areas    []FacetCount            `json:"areas"`
	Kinds    []FacetCount            `json:"kinds"`
}

// ModuleResult is returned by Engine.Module.
type ModuleResult struct {
	Module         string       `json:"module"`
	File           string       `json:"file"`
	FileURL        string       `json:"file_url,omitempty"`
	FileTotalDecls int          `json:"file_total_decls,omitempty"`
	FileTruncated  bool         `json:"file_truncated,omitempty"`
	Decls          []DeclRecord `json:"decls"`
}

// SubareaSummary summarizes a canonical L2 subarea inside an AreaAtlasEntry.
type SubareaSummary struct {
	Name         string `json:"name"`
	Decls        int    `json:"decls"`
	Megatheorems int    `json:"megatheorems"`
	Papers       int    `json:"papers"`
}

// AreaAtlasEntry describes a top-level mathematical area for the Atlas view.
type AreaAtlasEntry struct {
	Name         string           `json:"name"`
	Description  string           `json:"description,omitempty"`
	Decls        int              `json:"decls"`
	Files        int              `json:"files"`
	Megatheorems int              `json:"megatheorems"`
	Papers       int              `json:"papers"`
	Subareas     []SubareaSummary `json:"subareas"`
}

// PaperSummary describes a deduplicated cited work across PaperLib declarations.
type PaperSummary struct {
	ID             string   `json:"id"`
	Title          string   `json:"title"`
	Authors        string   `json:"authors,omitempty"`
	Year           int      `json:"year,omitempty"`
	DOI            string   `json:"doi,omitempty"`
	URL            string   `json:"url,omitempty"`
	Area           string   `json:"area,omitempty"`
	Subareas       []string `json:"subareas,omitempty"`
	Modules        []string `json:"modules,omitempty"`
	Decls          int      `json:"decls"`
	Megatheorems   int      `json:"megatheorems"`
	HasCorrection  bool     `json:"has_correction,omitempty"`
	CorrectionNote string   `json:"correction_note,omitempty"`
	Repo           string   `json:"repo,omitempty"`
}

// AuthorSummary describes a first-class extracted paper author for the Authors directory.
type AuthorSummary struct {
	Name           string   `json:"name"`
	Norm           string   `json:"norm"`
	Papers         int      `json:"papers"`
	Decls          int      `json:"decls"`
	CoauthorsCount int      `json:"coauthors_count"`
	Corrections    int      `json:"corrections,omitempty"`
	TopAreas       []string `json:"top_areas,omitempty"`
	YearMin        int      `json:"year_min,omitempty"`
	YearMax        int      `json:"year_max,omitempty"`
}

// AuthorCoauthor represents a collaboration graph edge between two authors.
type AuthorCoauthor struct {
	Name         string `json:"name"`
	Norm         string `json:"norm"`
	SharedPapers int    `json:"shared_papers"`
}

// AuthorDetail is stored under `author:<norm>` for rich Author Room + Collaboration Graph exploration.
type AuthorDetail struct {
	Name        string           `json:"name"`
	Norm        string           `json:"norm"`
	Papers      []PaperSummary   `json:"papers"`
	Coauthors   []AuthorCoauthor `json:"coauthors"`
	Areas       []FacetCount     `json:"areas"`
	TotalDecls  int              `json:"total_decls"`
	Corrections int              `json:"corrections,omitempty"`
}

// AuthorsDirectoryResult is returned by Engine.Authors.
type AuthorsDirectoryResult struct {
	Authors   []AuthorSummary `json:"authors"`
	Total     int             `json:"total"`
	ElapsedMS float64         `json:"elapsedMs"`
}

// AuthorDetailResult is returned by Engine.AuthorDetail.
type AuthorDetailResult struct {
	Author    AuthorDetail `json:"author"`
	ElapsedMS float64      `json:"elapsedMs"`
}

// AtlasData is stored under meta:atlas and returned by Engine.Atlas.
type AtlasData struct {
	Areas    []AreaAtlasEntry `json:"areas"`
	Featured []DeclRecord     `json:"featured"`
}

// AreaDetailResult is returned by Engine.AreaDetail.
type AreaDetailResult struct {
	Area      AreaAtlasEntry `json:"area"`
	Papers    []PaperSummary `json:"papers"`
	Landmarks []DeclRecord   `json:"landmarks"`
	ElapsedMS float64        `json:"elapsedMs"`
}

// ProofGraphNode is a compact node in a paper's precomputed proof dependency DAG.
type ProofGraphNode struct {
	ID     uint32 `json:"id"`
	Name   string `json:"name"`
	Short  string `json:"short"`
	Kind   string `json:"kind"`
	Mega   bool   `json:"mega,omitempty"`
	Line   int    `json:"line"`
	Module string `json:"module"`
	File   string `json:"file"`
}

// ProofGraphEdge is a directed dependency edge (From is referenced by To).
type ProofGraphEdge struct {
	From uint32 `json:"from"`
	To   uint32 `json:"to"`
}

// PaperProofGraph is stored under `paper_graph:<paperID>` when a paper has at
// least one resolved intra-paper proof-body dependency edge.
type PaperProofGraph struct {
	Nodes      []ProofGraphNode `json:"nodes"`
	Edges      []ProofGraphEdge `json:"edges"`
	MainIDs    []uint32         `json:"mainIds,omitempty"`
	TotalDecls int              `json:"totalDecls"`
}

// PaperDetailResult is returned by Engine.PaperDetail.
type PaperDetailResult struct {
	Paper     PaperSummary     `json:"paper"`
	Decls     []DeclRecord     `json:"decls"`
	Total     int              `json:"total"`
	Graph     *PaperProofGraph `json:"graph,omitempty"`
	ElapsedMS float64          `json:"elapsedMs"`
}

// DeclDetailResult is returned by Engine.DeclDetail.
type DeclDetailResult struct {
	Decl        DeclRecord   `json:"decl"`
	ModuleDecls []DeclRecord `json:"moduleDecls"`
	ElapsedMS   float64      `json:"elapsedMs"`
}

// RandomMegaResult is returned by Engine.RandomMega.
type RandomMegaResult struct {
	Decl       *DeclRecord `json:"decl"`
	TotalMegas int         `json:"totalMegas"`
	ElapsedMS  float64     `json:"elapsedMs"`
}

func KeyDeclBlock(blockID uint32) []byte {
	k := make([]byte, 5+4)
	copy(k, "dblk:")
	binary.BigEndian.PutUint32(k[5:], blockID)
	return k
}

func KeyModRefs(module string) []byte {
	return []byte("modrefs:" + module)
}

func KeyTok(tok string) []byte {
	k := make([]byte, 4+len(tok))
	copy(k, "tok:")
	copy(k[4:], tok)
	return k
}

func KeyLab(lab string) []byte {
	return []byte("lab:" + lab)
}

func KeyRepo(repo string) []byte {
	return []byte("repo:" + repo)
}

func KeyAuthorDetail(norm string) []byte {
	return []byte("author:" + norm)
}

func KeyArea(area string) []byte {
	return []byte("area:" + area)
}

func KeySubarea(area, subarea string) []byte {
	return []byte("subarea:" + area + "/" + subarea)
}

func KeyAreaPapers(area string) []byte {
	return []byte("area_papers:" + area)
}

func KeyPaperMeta(paperID string) []byte {
	return []byte("paper_meta:" + paperID)
}

func KeyPaperDecls(paperID string) []byte {
	return []byte("paper_decls:" + paperID)
}

func KeyPaperGraph(paperID string) []byte {
	return []byte("paper_graph:" + paperID)
}

func KeyKind(kind string) []byte {
	return []byte("kind:" + kind)
}

func KeyMod(module string) []byte {
	return []byte("mod:" + module)
}

// PaperID computes a deterministic compact identifier (`p_<10hex>`) for a
// bibliographic reference, keyed by normalized DOI when present or otherwise
// normalized Title+Year (falling back to URL).
func PaperID(ref leanparse.Ref) string {
	var canonical string
	if doi := strings.ToLower(strings.TrimSpace(ref.DOI)); doi != "" {
		canonical = "doi:" + doi
	} else if title := normalizePaperTitle(ref.Title); title != "" {
		canonical = "title:" + title + "|" + strconv.Itoa(ref.Year)
	} else if url := strings.ToLower(strings.TrimSpace(ref.URL)); url != "" {
		canonical = "url:" + url
	} else {
		return ""
	}
	sum := sha256.Sum256([]byte(canonical))
	return "p_" + hex.EncodeToString(sum[:5])
}

func normalizePaperTitle(s string) string {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(s)))
	return strings.Join(fields, " ")
}

func populateRefPaperIDs(refs []leanparse.Ref) {
	for i := range refs {
		if refs[i].PaperID == "" {
			refs[i].PaperID = PaperID(refs[i])
		}
	}
}

// EncodePostings encodes a strictly increasing uint32 slice using varint deltas.
func EncodePostings(ids []uint32) []byte {
	if len(ids) == 0 {
		return nil
	}
	buf := make([]byte, 0, len(ids)*2)
	var prev uint32
	for i, id := range ids {
		delta := id
		if i > 0 {
			delta = id - prev
		}
		buf = binary.AppendUvarint(buf, uint64(delta))
		prev = id
	}
	return buf
}

// DecodePostings decodes a varint-delta encoded uint32 posting list.
func DecodePostings(data []byte) ([]uint32, error) {
	if len(data) == 0 {
		return nil, nil
	}
	out := make([]uint32, 0, len(data)/2+1)
	var prev uint32
	for len(data) > 0 {
		v, n := binary.Uvarint(data)
		if n <= 0 {
			return nil, errors.New("corrupt varint posting list")
		}
		data = data[n:]
		cur := uint32(v)
		if len(out) > 0 {
			cur += prev
		}
		out = append(out, cur)
		prev = cur
	}
	return out, nil
}

const facetsBundleMagic = "FCT1"

// FacetsBundle holds all precomputed facet posting lists packed under meta:facets.
type FacetsBundle struct {
	Labs       map[string][]uint32
	Areas      map[string][]uint32
	Kinds      map[string][]uint32
	Mega       []uint32
	Carrier    []uint32
	Correction []uint32
}

// EncodeFacetsBundle packs all facet posting lists into a compact binary format
// using length-prefixed varint-delta sections (reusing EncodePostings, zero JSON).
func EncodeFacetsBundle(b *FacetsBundle) []byte {
	buf := make([]byte, 0, 1024)
	buf = append(buf, facetsBundleMagic...)

	appendPostings := func(ids []uint32) {
		enc := EncodePostings(ids)
		buf = binary.AppendUvarint(buf, uint64(len(enc)))
		buf = append(buf, enc...)
	}
	appendMap := func(m map[string][]uint32) {
		buf = binary.AppendUvarint(buf, uint64(len(m)))
		if len(m) == 0 {
			return
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			buf = binary.AppendUvarint(buf, uint64(len(k)))
			buf = append(buf, k...)
			appendPostings(m[k])
		}
	}

	if b == nil {
		appendMap(nil)
		appendMap(nil)
		appendMap(nil)
		appendPostings(nil)
		appendPostings(nil)
		appendPostings(nil)
		return buf
	}
	appendMap(b.Labs)
	appendMap(b.Areas)
	appendMap(b.Kinds)
	appendPostings(b.Mega)
	appendPostings(b.Carrier)
	appendPostings(b.Correction)
	return buf
}

// DecodeFacetsBundle unpacks a binary facets bundle produced by EncodeFacetsBundle.
func DecodeFacetsBundle(data []byte) (*FacetsBundle, error) {
	if len(data) < len(facetsBundleMagic) || string(data[:len(facetsBundleMagic)]) != facetsBundleMagic {
		return nil, errors.New("corrupt facets bundle: invalid magic")
	}
	rem := data[len(facetsBundleMagic):]

	readUvarint := func() (uint64, error) {
		v, n := binary.Uvarint(rem)
		if n <= 0 {
			return 0, errors.New("corrupt facets bundle: invalid varint")
		}
		rem = rem[n:]
		return v, nil
	}
	readBytes := func() ([]byte, error) {
		l, err := readUvarint()
		if err != nil {
			return nil, err
		}
		if l > uint64(len(rem)) {
			return nil, errors.New("corrupt facets bundle: truncated section")
		}
		out := rem[:l]
		rem = rem[l:]
		return out, nil
	}
	readPostings := func() ([]uint32, error) {
		raw, err := readBytes()
		if err != nil {
			return nil, err
		}
		return DecodePostings(raw)
	}
	readMap := func() (map[string][]uint32, error) {
		cnt, err := readUvarint()
		if err != nil {
			return nil, err
		}
		if cnt > uint64(len(rem)) {
			return nil, errors.New("corrupt facets bundle: map count exceeds payload")
		}
		m := make(map[string][]uint32, cnt)
		for i := uint64(0); i < cnt; i++ {
			nameBytes, err := readBytes()
			if err != nil {
				return nil, err
			}
			ids, err := readPostings()
			if err != nil {
				return nil, err
			}
			m[string(nameBytes)] = ids
		}
		return m, nil
	}

	labs, err := readMap()
	if err != nil {
		return nil, err
	}
	areas, err := readMap()
	if err != nil {
		return nil, err
	}
	kinds, err := readMap()
	if err != nil {
		return nil, err
	}
	mega, err := readPostings()
	if err != nil {
		return nil, err
	}
	carrier, err := readPostings()
	if err != nil {
		return nil, err
	}
	correction, err := readPostings()
	if err != nil {
		return nil, err
	}
	if len(rem) != 0 {
		return nil, errors.New("corrupt facets bundle: trailing bytes")
	}
	return &FacetsBundle{
		Labs:       labs,
		Areas:      areas,
		Kinds:      kinds,
		Mega:       mega,
		Carrier:    carrier,
		Correction: correction,
	}, nil
}

// IntersectPostings intersects two sorted uint32 slices, returning a new slice.
func IntersectPostings(a, b []uint32) []uint32 {
	if len(a) == 0 || len(b) == 0 {
		return nil
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	out := make([]uint32, 0, len(a))
	// Use binary search when b is significantly larger than a.
	if len(b) > len(a)*4 {
		lo := 0
		for _, x := range a {
			idx := sort.Search(len(b)-lo, func(i int) bool { return b[lo+i] >= x })
			lo += idx
			if lo >= len(b) {
				break
			}
			if b[lo] == x {
				out = append(out, x)
				lo++
			}
		}
		return out
	}
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if a[i] == b[j] {
			out = append(out, a[i])
			i++
			j++
		} else if a[i] < b[j] {
			i++
		} else {
			j++
		}
	}
	return out
}

// IntersectCount counts the intersection cardinality of two sorted uint32 slices
// without allocating.
func IntersectCount(a, b []uint32) int {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	count := 0
	if len(b) > len(a)*4 {
		lo := 0
		for _, x := range a {
			idx := sort.Search(len(b)-lo, func(i int) bool { return b[lo+i] >= x })
			lo += idx
			if lo >= len(b) {
				break
			}
			if b[lo] == x {
				count++
				lo++
			}
		}
		return count
	}
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if a[i] == b[j] {
			count++
			i++
			j++
		} else if a[i] < b[j] {
			i++
		} else {
			j++
		}
	}
	return count
}

// UnionPostings merges multiple sorted uint32 slices into a single sorted,
// deduplicated uint32 slice.
func UnionPostings(lists [][]uint32) []uint32 {
	total := 0
	nonEmpty := 0
	var single []uint32
	for _, l := range lists {
		if len(l) > 0 {
			total += len(l)
			nonEmpty++
			single = l
		}
	}
	if nonEmpty == 0 {
		return nil
	}
	if nonEmpty == 1 {
		out := make([]uint32, len(single))
		copy(out, single)
		return out
	}
	merged := make([]uint32, 0, total)
	for _, l := range lists {
		merged = append(merged, l...)
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i] < merged[j] })
	w := 1
	for i := 1; i < len(merged); i++ {
		if merged[i] != merged[w-1] {
			merged[w] = merged[i]
			w++
		}
	}
	return merged[:w]
}

var stopwords = map[string]bool{
	"the": true, "and": true, "for": true, "that": true, "with": true,
	"from": true, "this": true, "into": true, "over": true, "are": true,
	"not": true, "all": true, "any": true, "has": true, "have": true,
	"let": true, "fun": true, "prop": true, "type": true, "true": true,
	"false": true, "iff": true, "imp": true, "eq": true, "ne": true,
	"le": true, "lt": true, "ge": true, "gt": true, "of": true, "in": true,
	"to": true, "by": true, "on": true, "at": true, "as": true, "is": true,
	"be": true, "or": true, "an": true, "it": true, "we": true, "if": true,
	"paperlib": true, "given": true, "where": true, "such": true, "when": true,
	"each": true, "every": true, "then": true, "than": true, "its": true,
}

// TokenizeQuery splits a user query into normalized lowercase search tokens,
// applying the same stopword filter used during indexing so Lean identifiers
// containing stopwords (e.g. `foo_iff_bar`, `mem_of_eq`) match reliably.
// Structured OEIS/arXiv/DOI identifiers (including full URLs and prefixes) are
// extracted and masked into single canonical tokens before running identifier
// splitting on the remaining text so AND-intersection never fails on URL noise.
func TokenizeQuery(q string) []string {
	var out []string
	var fallback []string
	seen := make(map[string]struct{}, 8)
	add := func(tok string) {
		if len(tok) < 2 {
			return
		}
		if _, ok := seen[tok]; ok {
			return
		}
		seen[tok] = struct{}{}
		fallback = append(fallback, tok)
		if !stopwords[tok] {
			out = append(out, tok)
		}
	}
	matches := extractStructuredIDsWithSpans(q, true)
	if len(matches) == 0 {
		for _, raw := range splitIdentifierText(q) {
			add(strings.ToLower(raw))
		}
	} else {
		pos := 0
		for _, m := range matches {
			if m.start > pos {
				for _, raw := range splitIdentifierText(q[pos:m.start]) {
					add(strings.ToLower(raw))
				}
			}
			add(m.token)
			pos = m.end
		}
		if pos < len(q) {
			for _, raw := range splitIdentifierText(q[pos:]) {
				add(strings.ToLower(raw))
			}
		}
	}
	if len(out) == 0 {
		return fallback
	}
	return out
}

// TokenizeDecl extracts up to MaxTokensPerDecl prioritized search tokens for a DeclRecord.
func TokenizeDecl(d *DeclRecord) []string {
	return TokenizeDeclWithExtraRefs(d, nil)
}

// TokenizeDeclWithExtraRefs extracts up to MaxTokensPerDecl prioritized search
// tokens for d plus optional module-level fallback references (without storing
// those references on d).
func TokenizeDeclWithExtraRefs(d *DeclRecord, extraRefs []leanparse.Ref) []string {
	maxTokens := MaxTokensPerDecl
	if d.Kind == "manuscript" || d.Kind == "gap" || d.Kind == "discussion" || d.Kind == "pr" {
		maxTokens = MaxTokensPerRichDoc
	}
	tokens := make([]string, 0, maxTokens)
	seen := make(map[string]struct{}, maxTokens+8)
	add := func(tok string) bool {
		if len(tokens) >= maxTokens {
			return false
		}
		tok = strings.ToLower(tok)
		if len(tok) < 2 || len(tok) > 64 || stopwords[tok] {
			return true
		}
		if _, ok := seen[tok]; ok {
			return true
		}
		seen[tok] = struct{}{}
		tokens = append(tokens, tok)
		return len(tokens) < maxTokens
	}
	addID := func(tok string) bool {
		if len(tokens) >= maxTokens {
			return false
		}
		if len(tok) < 2 || len(tok) > 128 {
			return true
		}
		if _, ok := seen[tok]; ok {
			return true
		}
		seen[tok] = struct{}{}
		tokens = append(tokens, tok)
		return len(tokens) < maxTokens
	}
	addStructuredIDs := func(s string) bool {
		if s == "" {
			return len(tokens) < maxTokens
		}
		for _, tok := range extractStructuredIDTokens(s, false) {
			if !addID(tok) {
				return false
			}
			if strings.HasPrefix(tok, "doi:10.48550/arxiv.") {
				if canonID, _, ok := parseArXivCore(tok, len("doi:10.48550/arxiv.")); ok {
					if !addID("arxiv:" + canonID) {
						return false
					}
				}
			}
		}
		return len(tokens) < maxTokens
	}
	addText := func(s string) bool {
		if s == "" {
			return len(tokens) < maxTokens
		}
		for _, raw := range splitIdentifierText(s) {
			if !add(raw) {
				return false
			}
			for _, sub := range splitCamelCase(raw) {
				if !add(sub) {
					return false
				}
			}
		}
		return len(tokens) < maxTokens
	}

	// Priority order: short name, full name, structured IDs (OEIS/arXiv/DOI),
	// refs (authors/title/year), extraRefs, area/subarea/module, doc, sig.
	if !addText(d.Short) {
		return tokens
	}
	if !addText(d.Name) {
		return tokens
	}
	if !addStructuredIDs(d.Doc) {
		return tokens
	}
	for _, r := range d.Refs {
		if !addStructuredIDs(r.DOI) {
			return tokens
		}
		if !addStructuredIDs(r.URL) {
			return tokens
		}
	}
	for _, r := range extraRefs {
		if !addStructuredIDs(r.DOI) {
			return tokens
		}
		if !addStructuredIDs(r.URL) {
			return tokens
		}
	}
	if !addStructuredIDs(d.URL) {
		return tokens
	}
	for _, r := range d.Refs {
		if !addText(r.Authors) {
			return tokens
		}
		if !addText(r.Title) {
			return tokens
		}
		if r.Year > 0 {
			if !add(strconv.Itoa(r.Year)) {
				return tokens
			}
		}
	}
	for _, r := range extraRefs {
		if !addText(r.Authors) {
			return tokens
		}
		if !addText(r.Title) {
			return tokens
		}
		if r.Year > 0 {
			if !add(strconv.Itoa(r.Year)) {
				return tokens
			}
		}
	}
	if !addText(d.Area) {
		return tokens
	}
	if !addText(d.Subarea) {
		return tokens
	}
	if !addText(d.Module) {
		return tokens
	}
	if d.Kind == "gap" || d.Kind == "discussion" || d.Kind == "pr" {
		if !addText(d.Sig) {
			return tokens
		}
		addText(d.Doc)
		return tokens
	}
	if !addText(d.Doc) {
		return tokens
	}
	addText(d.Sig)
	return tokens
}

// splitIdentifierText splits text on non-alphanumeric separators (including '_', '.', '/').
func splitIdentifierText(s string) []string {
	var parts []string
	start := -1
	for i, r := range s {
		isWord := unicode.IsLetter(r) || unicode.IsDigit(r)
		if isWord {
			if start < 0 {
				start = i
			}
		} else if start >= 0 {
			parts = append(parts, s[start:i])
			start = -1
		}
	}
	if start >= 0 {
		parts = append(parts, s[start:])
	}
	return parts
}

// splitCamelCase splits camelCase / PascalCase / ACRONYMWord tokens into parts.
func splitCamelCase(s string) []string {
	if len(s) < 3 {
		return nil
	}
	runes := []rune(s)
	var parts []string
	start := 0
	for i := 1; i < len(runes); i++ {
		prev := runes[i-1]
		cur := runes[i]
		nextIsLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
		boundary := (unicode.IsLower(prev) && unicode.IsUpper(cur)) ||
			(unicode.IsUpper(prev) && unicode.IsUpper(cur) && nextIsLower) ||
			(unicode.IsDigit(prev) != unicode.IsDigit(cur))
		if boundary {
			if i > start {
				parts = append(parts, string(runes[start:i]))
			}
			start = i
		}
	}
	if start == 0 {
		return nil
	}
	if start < len(runes) {
		parts = append(parts, string(runes[start:]))
	}
	return parts
}

type structuredIDMatch struct {
	start int
	end   int
	token string
}

// extractStructuredIDTokens scans s in a single zero-regex pass and returns
// canonical lowercase structured identifier tokens:
//   - OEIS:  `a<6 digits>`
//   - arXiv: `arxiv:<YYMM>.<NNNN[N]>` (version suffix stripped, YY in 07..99, MM in 01..12)
//   - DOI:   `doi:10.<4-9 digits>/<suffix>` (trailing `.,;:)"]'` stripped)
//
// When allowLowerBareOEIS is false (indexing mode), bare OEIS IDs require
// word boundaries AND uppercase `'A'` so lowercase hex CommitSHA strings never
// emit false OEIS tokens. When true (query mode), bare `[Aa]\d{6}` is accepted.
func extractStructuredIDTokens(s string, allowLowerBareOEIS bool) []string {
	matches := extractStructuredIDsWithSpans(s, allowLowerBareOEIS)
	if len(matches) == 0 {
		return nil
	}
	out := make([]string, len(matches))
	for i, m := range matches {
		out[i] = m.token
	}
	return out
}

func extractStructuredIDsWithSpans(s string, allowLowerBareOEIS bool) []structuredIDMatch {
	if len(s) < 7 {
		return nil
	}
	var matches []structuredIDMatch
	for i := 0; i < len(s); {
		c := s[i]
		if c >= 0x80 || !isStructuredIDStartByte(c) {
			i++
			continue
		}
		if !hasWordBoundaryBefore(s, i) {
			i++
			continue
		}
		if m, ok := matchStructuredIDAt(s, i, allowLowerBareOEIS); ok {
			matches = append(matches, m)
			i = m.end
			continue
		}
		i++
	}
	return matches
}

func isStructuredIDStartByte(c byte) bool {
	return (c >= '0' && c <= '9') ||
		c == 'h' || c == 'H' ||
		c == 'o' || c == 'O' ||
		c == 'a' || c == 'A' ||
		c == 'd' || c == 'D'
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIIAlphaNum(b byte) bool {
	return isASCIIAlpha(b) || isASCIIDigit(b)
}

func hasWordBoundaryBefore(s string, i int) bool {
	if i <= 0 {
		return true
	}
	if s[i-1] < 0x80 {
		return !isASCIIAlphaNum(s[i-1])
	}
	r, _ := utf8.DecodeLastRuneInString(s[:i])
	return !(unicode.IsLetter(r) || unicode.IsDigit(r))
}

func hasWordBoundaryAfter(s string, j int) bool {
	if j >= len(s) {
		return true
	}
	if s[j] < 0x80 {
		return !isASCIIAlphaNum(s[j])
	}
	r, _ := utf8.DecodeRuneInString(s[j:])
	return !(unicode.IsLetter(r) || unicode.IsDigit(r))
}

func hasFoldPrefix(s string, i int, lowerPrefix string) bool {
	if i+len(lowerPrefix) > len(s) {
		return false
	}
	for k := 0; k < len(lowerPrefix); k++ {
		c := s[i+k]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerPrefix[k] {
			return false
		}
	}
	return true
}

func parseOEISDigits(s string, pos int, allowLower bool) (string, int, bool) {
	if pos+7 > len(s) {
		return "", 0, false
	}
	if s[pos] != 'A' && !(allowLower && s[pos] == 'a') {
		return "", 0, false
	}
	for k := pos + 1; k < pos+7; k++ {
		if !isASCIIDigit(s[k]) {
			return "", 0, false
		}
	}
	if !hasWordBoundaryAfter(s, pos+7) {
		return "", 0, false
	}
	return "a" + s[pos+1:pos+7], pos + 7, true
}

func parseArXivCore(s string, pos int) (string, int, bool) {
	if pos+9 > len(s) {
		return "", 0, false
	}
	if !isASCIIDigit(s[pos]) || !isASCIIDigit(s[pos+1]) ||
		!isASCIIDigit(s[pos+2]) || !isASCIIDigit(s[pos+3]) ||
		s[pos+4] != '.' {
		return "", 0, false
	}
	yy := int(s[pos]-'0')*10 + int(s[pos+1]-'0')
	mm := int(s[pos+2]-'0')*10 + int(s[pos+3]-'0')
	if yy < 7 || yy > 99 || mm < 1 || mm > 12 {
		return "", 0, false
	}
	for k := pos + 5; k < pos+9; k++ {
		if !isASCIIDigit(s[k]) {
			return "", 0, false
		}
	}
	idEnd := pos + 9
	if idEnd < len(s) && isASCIIDigit(s[idEnd]) {
		idEnd++
	}
	if idEnd < len(s) && isASCIIDigit(s[idEnd]) {
		return "", 0, false
	}
	end := idEnd
	if end+1 < len(s) && (s[end] == 'v' || s[end] == 'V') && isASCIIDigit(s[end+1]) {
		vEnd := end + 2
		for vEnd < len(s) && isASCIIDigit(s[vEnd]) {
			vEnd++
		}
		end = vEnd
	}
	if !hasWordBoundaryAfter(s, end) {
		return "", 0, false
	}
	return s[pos:idEnd], end, true
}

func isDOISuffixStop(b byte) bool {
	if b <= ' ' || b == 0x7f {
		return true
	}
	switch b {
	case '<', '>', '"', '`', '{', '}':
		return true
	default:
		return false
	}
}

func parseDOICore(s string, pos int) (string, int, bool) {
	if pos+8 > len(s) || s[pos] != '1' || s[pos+1] != '0' || s[pos+2] != '.' {
		return "", 0, false
	}
	p := pos + 3
	for p < len(s) && isASCIIDigit(s[p]) {
		p++
	}
	regDigits := p - (pos + 3)
	if regDigits < 4 || regDigits > 9 {
		return "", 0, false
	}
	if p >= len(s) || s[p] != '/' {
		return "", 0, false
	}
	suffixStart := p + 1
	rawEnd := suffixStart
	for rawEnd < len(s) && !isDOISuffixStop(s[rawEnd]) {
		rawEnd++
	}
	trimEnd := rawEnd
	for trimEnd > suffixStart {
		switch s[trimEnd-1] {
		case '.', ',', ';', ':', ')', '"', ']', '\'':
			trimEnd--
			continue
		}
		break
	}
	if trimEnd <= suffixStart || trimEnd-pos > 120 {
		return "", 0, false
	}
	return strings.ToLower(s[pos:trimEnd]), trimEnd, true
}

func matchStructuredIDAt(s string, i int, allowLowerBareOEIS bool) (structuredIDMatch, bool) {
	c := s[i]

	// 1. Full URLs: https?://(www.)?(oeis.org|arxiv.org|doi.org|dx.doi.org)/...
	if c == 'h' || c == 'H' {
		p := -1
		if hasFoldPrefix(s, i, "https://") {
			p = i + 8
		} else if hasFoldPrefix(s, i, "http://") {
			p = i + 7
		}
		if p >= 0 {
			if hasFoldPrefix(s, p, "www.") {
				p += 4
			}
			switch {
			case hasFoldPrefix(s, p, "oeis.org/"):
				q := p + len("oeis.org/")
				if tok, end, ok := parseOEISDigits(s, q, true); ok {
					if end < len(s) && s[end] == '/' && hasWordBoundaryAfter(s, end+1) {
						end++
					}
					return structuredIDMatch{start: i, end: end, token: tok}, true
				}
			case hasFoldPrefix(s, p, "arxiv.org/"):
				q := p + len("arxiv.org/")
				switch {
				case hasFoldPrefix(s, q, "abs/"):
					q += 4
				case hasFoldPrefix(s, q, "pdf/"):
					q += 4
				case hasFoldPrefix(s, q, "html/"):
					q += 5
				default:
					return structuredIDMatch{}, false
				}
				if canonID, end, ok := parseArXivCore(s, q); ok {
					if hasFoldPrefix(s, end, ".pdf") && hasWordBoundaryAfter(s, end+4) {
						end += 4
					}
					if end < len(s) && s[end] == '/' && hasWordBoundaryAfter(s, end+1) {
						end++
					}
					return structuredIDMatch{start: i, end: end, token: "arxiv:" + canonID}, true
				}
			case hasFoldPrefix(s, p, "doi.org/"):
				q := p + len("doi.org/")
				if canonDOI, end, ok := parseDOICore(s, q); ok {
					return structuredIDMatch{start: i, end: end, token: "doi:" + canonDOI}, true
				}
			case hasFoldPrefix(s, p, "dx.doi.org/"):
				q := p + len("dx.doi.org/")
				if canonDOI, end, ok := parseDOICore(s, q); ok {
					return structuredIDMatch{start: i, end: end, token: "doi:" + canonDOI}, true
				}
			}
		}
		return structuredIDMatch{}, false
	}

	// 2. Prefixed forms: oeis:, arxiv:, doi:
	if (c == 'o' || c == 'O') && hasFoldPrefix(s, i, "oeis:") {
		q := i + 5
		for q < len(s) && s[q] == ' ' {
			q++
		}
		if tok, end, ok := parseOEISDigits(s, q, true); ok {
			return structuredIDMatch{start: i, end: end, token: tok}, true
		}
		return structuredIDMatch{}, false
	}
	if (c == 'a' || c == 'A') && hasFoldPrefix(s, i, "arxiv:") {
		q := i + 6
		for q < len(s) && s[q] == ' ' {
			q++
		}
		if canonID, end, ok := parseArXivCore(s, q); ok {
			return structuredIDMatch{start: i, end: end, token: "arxiv:" + canonID}, true
		}
		return structuredIDMatch{}, false
	}
	if (c == 'd' || c == 'D') && hasFoldPrefix(s, i, "doi:") {
		q := i + 4
		for q < len(s) && s[q] == ' ' {
			q++
		}
		if canonDOI, end, ok := parseDOICore(s, q); ok {
			return structuredIDMatch{start: i, end: end, token: "doi:" + canonDOI}, true
		}
		return structuredIDMatch{}, false
	}

	// 3. Bare forms: DOI (before bare arXiv), bare arXiv, bare OEIS.
	if isASCIIDigit(c) {
		if !(i >= 2 && s[i-1] == '.' && isASCIIDigit(s[i-2])) {
			if c == '1' {
				if canonDOI, end, ok := parseDOICore(s, i); ok {
					return structuredIDMatch{start: i, end: end, token: "doi:" + canonDOI}, true
				}
			}
			if canonID, end, ok := parseArXivCore(s, i); ok {
				if !(end+1 < len(s) && s[end] == '.' && isASCIIDigit(s[end+1])) {
					return structuredIDMatch{start: i, end: end, token: "arxiv:" + canonID}, true
				}
			}
		}
		return structuredIDMatch{}, false
	}

	if c == 'A' || (allowLowerBareOEIS && c == 'a') {
		if tok, end, ok := parseOEISDigits(s, i, allowLowerBareOEIS); ok {
			return structuredIDMatch{start: i, end: end, token: tok}, true
		}
	}
	return structuredIDMatch{}, false
}
