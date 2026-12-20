package searchdb

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"treedb.dev/engine/iterator"
)

func normalizeToInt8(src []float64) []int8 {
	var normSq float64
	for _, v := range src {
		normSq += v * v
	}
	out := make([]int8, len(src))
	if normSq == 0 {
		return out
	}
	inv := 127.0 / math.Sqrt(normSq)
	for i, v := range src {
		r := math.Round(v * inv)
		if r > 127 {
			r = 127
		} else if r < -127 {
			r = -127
		}
		out[i] = int8(r)
	}
	return out
}

func TestSQ4QuantizeAndDotAccuracy(t *testing.T) {
	if got := sq4CodeSize(64); got != 40 {
		t.Fatalf("sq4CodeSize(64) = %d, want 40", got)
	}
	if got := sq4CodeSize(63); got != 40 {
		t.Fatalf("sq4CodeSize(63) = %d, want 40", got)
	}

	// Constant vector (span == 0) edge case.
	constVec := make([]int8, 17)
	for i := range constVec {
		constVec[i] = -12
	}
	constCode := make([]byte, sq4CodeSize(len(constVec)))
	quantizeSQ4(constVec, constCode)
	qConst := make([]int8, 17)
	for i := range qConst {
		qConst[i] = 5
	}
	qfC, qSumC := int8ToFloat32Query(qConst)
	gotConst := dotSQ4(qfC, qSumC, constCode, len(constVec))
	wantConst := float32(dotInt8(qConst, constVec))
	if math.Abs(float64(gotConst-wantConst)) > 1e-3 {
		t.Fatalf("constant vector dotSQ4=%v want=%v", gotConst, wantConst)
	}

	// Accuracy over 200 random unit-normalized 64-dim vector pairs.
	rng := rand.New(rand.NewSource(12345))
	const dims = 64
	const pairs = 200
	exact := make([]float64, pairs)
	approx := make([]float64, pairs)
	var sumAbsCosErr float64
	code := make([]byte, sq4CodeSize(dims))
	rawF := make([]float64, dims)

	for p := 0; p < pairs; p++ {
		for d := 0; d < dims; d++ {
			rawF[d] = rng.NormFloat64()
		}
		v := normalizeToInt8(rawF)
		for d := 0; d < dims; d++ {
			rawF[d] = rng.NormFloat64()
		}
		q := normalizeToInt8(rawF)

		quantizeSQ4(v, code)
		qf, qSum := int8ToFloat32Query(q)
		eDot := float64(dotInt8(q, v))
		aDot := float64(dotSQ4(qf, qSum, code, dims))
		exact[p] = eDot
		approx[p] = aDot
		sumAbsCosErr += math.Abs(eDot-aDot) / 16129.0
	}

	meanCosErr := sumAbsCosErr / pairs
	if meanCosErr > 0.03 {
		t.Fatalf("SQ4 mean abs cosine error = %.4f, want <= 0.03", meanCosErr)
	}

	// Pearson correlation between exact and SQ4 dots.
	var meanE, meanA float64
	for i := 0; i < pairs; i++ {
		meanE += exact[i]
		meanA += approx[i]
	}
	meanE /= pairs
	meanA /= pairs
	var cov, varE, varA float64
	for i := 0; i < pairs; i++ {
		de := exact[i] - meanE
		da := approx[i] - meanA
		cov += de * da
		varE += de * de
		varA += da * da
	}
	corr := cov / math.Sqrt(varE*varA)
	if corr < 0.985 {
		t.Fatalf("SQ4 Pearson correlation = %.5f, want >= 0.985", corr)
	}

	// Verify zero heap allocations in dotSQ4.
	qf, qSum := int8ToFloat32Query(make([]int8, dims))
	allocs := testing.AllocsPerRun(100, func() {
		_ = dotSQ4(qf, qSum, code, dims)
	})
	if allocs != 0 {
		t.Fatalf("dotSQ4 allocs = %.1f, want 0", allocs)
	}
}

type countingReadStore struct {
	inner ReadStore

	mu           sync.Mutex
	hnswAnyGets  map[string]int
	hnswBlkGets  map[string]int
	vecChunkGets map[string]int
}

func newCountingReadStore(inner ReadStore) *countingReadStore {
	return &countingReadStore{
		inner:        inner,
		hnswAnyGets:  make(map[string]int),
		hnswBlkGets:  make(map[string]int),
		vecChunkGets: make(map[string]int),
	}
}

func (c *countingReadStore) Get(key []byte) ([]byte, error) {
	if bytes.HasPrefix(key, []byte("vec:hnsw:")) {
		c.mu.Lock()
		c.hnswAnyGets[string(key)]++
		if bytes.HasPrefix(key, []byte("vec:hnsw:blk:")) {
			c.hnswBlkGets[string(key)]++
		}
		c.mu.Unlock()
	} else if bytes.HasPrefix(key, []byte("vec:chunk:")) {
		c.mu.Lock()
		c.vecChunkGets[string(key)]++
		c.mu.Unlock()
	}
	return c.inner.Get(key)
}

func (c *countingReadStore) Iterator(start, end []byte) (iterator.Iterator, error) {
	return c.inner.Iterator(start, end)
}

func (c *countingReadStore) Close() error {
	return c.inner.Close()
}

func writeTestManifest(t *testing.T, dir string, totalDocs int) {
	t.Helper()
	db, err := OpenForBuild(dir)
	if err != nil {
		t.Fatalf("OpenForBuild: %v", err)
	}
	defer func() { _ = db.Close() }()
	m := Manifest{
		SchemaVersion: 1,
		TotalFiles:    totalDocs,
	}
	mb, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := db.Set(KeyManifest, mb); err != nil {
		t.Fatalf("set manifest: %v", err)
	}
	if err := db.Checkpoint(); err != nil {
		t.Fatalf("checkpoint manifest: %v", err)
	}
}

func writeSyntheticPotionBins(t *testing.T, dir string, dims, numDocs, numClusters int) (vocabPath, docsPath string, docIDs []uint32, docVecs [][]int8, centroids [][]int8) {
	t.Helper()
	rng := rand.New(rand.NewSource(2026))

	centroidsF := make([][]float64, numClusters)
	centroids = make([][]int8, numClusters)
	for c := 0; c < numClusters; c++ {
		v := make([]float64, dims)
		for d := 0; d < dims; d++ {
			v[d] = rng.NormFloat64()
		}
		// Normalize centroid
		var norm float64
		for d := 0; d < dims; d++ {
			norm += v[d] * v[d]
		}
		norm = math.Sqrt(norm)
		for d := 0; d < dims; d++ {
			v[d] /= norm
		}
		centroidsF[c] = v
		centroids[c] = normalizeToInt8(v)
	}

	// Write vocab bin with one token per cluster ("cluster0" .. "cluster11").
	vocabPath = filepath.Join(dir, "vocab.bin")
	var vb bytes.Buffer
	vb.WriteString("PVOC")
	_ = binary.Write(&vb, binary.LittleEndian, uint32(dims))
	_ = binary.Write(&vb, binary.LittleEndian, uint32(numClusters))
	for c := 0; c < numClusters; c++ {
		tok := fmt.Sprintf("cluster%d", c)
		_ = binary.Write(&vb, binary.LittleEndian, uint16(len(tok)))
		vb.WriteString(tok)
		for d := 0; d < dims; d++ {
			vb.WriteByte(byte(centroids[c][d]))
		}
	}
	if err := os.WriteFile(vocabPath, vb.Bytes(), 0o644); err != nil {
		t.Fatalf("write vocab.bin: %v", err)
	}

	// Generate clustered vectors in cluster order (matching realistic corpus ordering).
	docIDs = make([]uint32, numDocs)
	docVecs = make([][]int8, numDocs)
	docsPath = filepath.Join(dir, "docs.bin")
	var db bytes.Buffer
	db.WriteString("PDOC")
	_ = binary.Write(&db, binary.LittleEndian, uint32(dims))
	_ = binary.Write(&db, binary.LittleEndian, uint32(numDocs))

	tmp := make([]float64, dims)
	for i := 0; i < numDocs; i++ {
		c := (i * numClusters) / numDocs
		if c >= numClusters {
			c = numClusters - 1
		}
		for d := 0; d < dims; d++ {
			tmp[d] = centroidsF[c][d] + 0.06*rng.NormFloat64()
		}
		iv := normalizeToInt8(tmp)
		id := uint32(1000 + i*3) // non-identity docID != nodeID
		docIDs[i] = id
		docVecs[i] = iv
		_ = binary.Write(&db, binary.LittleEndian, id)
		for d := 0; d < dims; d++ {
			db.WriteByte(byte(iv[d]))
		}
	}
	if err := os.WriteFile(docsPath, db.Bytes(), 0o644); err != nil {
		t.Fatalf("write docs.bin: %v", err)
	}
	return vocabPath, docsPath, docIDs, docVecs, centroids
}

func TestHNSWRoundTripRecallAndSublinearBlocks(t *testing.T) {
	tmpDir := t.TempDir()
	dbDir := filepath.Join(tmpDir, "db")
	const (
		dims        = 64
		numDocs     = 1500
		numClusters = 12
		topK        = 10
	)

	writeTestManifest(t, dbDir, numDocs)
	vocabPath, docsPath, _, _, centroids := writeSyntheticPotionBins(t, tmpDir, dims, numDocs, numClusters)

	vmeta, err := IngestPotionVectors(dbDir, vocabPath, docsPath, "synthetic-64d")
	if err != nil {
		t.Fatalf("IngestPotionVectors: %v", err)
	}
	if vmeta.Count != numDocs || vmeta.Dims != dims {
		t.Fatalf("unexpected VectorMeta: %+v", vmeta)
	}

	// Reopen in read-only mode (same readonly.DB path as WASM).
	roDB, err := OpenReadOnly(dbDir)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	counted := newCountingReadStore(roDB)
	eng, err := NewEngine(counted)
	if err != nil {
		_ = roDB.Close()
		t.Fatalf("NewEngine: %v", err)
	}
	defer func() { _ = eng.Close() }()

	// 1. Verify sublinear block visits on a single cold query.
	totalBlocks := (numDocs + hnswDefaultBlockSize - 1) / hnswDefaultBlockSize // 6 blocks
	hits0, err := eng.vectorSearch([]string{"cluster11"}, nil, topK)
	if err != nil {
		t.Fatalf("vectorSearch(cluster11): %v", err)
	}
	if len(hits0) != topK {
		t.Fatalf("got %d hits, want %d", len(hits0), topK)
	}

	counted.mu.Lock()
	coldBlocksVisited := len(counted.hnswBlkGets)
	coldBlkGetsTotal := 0
	for _, n := range counted.hnswBlkGets {
		coldBlkGetsTotal += n
	}
	coldVecChunkGets := 0
	for _, n := range counted.vecChunkGets {
		coldVecChunkGets += n
	}
	counted.mu.Unlock()
	t.Logf("cold query visited %d / %d HNSW blocks (%d Get calls), vec:chunk:* reads = %d", coldBlocksVisited, totalBlocks, coldBlkGetsTotal, coldVecChunkGets)
	if coldBlocksVisited == 0 || coldBlocksVisited >= totalBlocks {
		t.Fatalf("expected sublinear block visits: visited %d of %d total blocks", coldBlocksVisited, totalBlocks)
	}
	if coldVecChunkGets != 0 {
		t.Fatalf("expected 0 vec:chunk:* reads during cold HNSW search, got %d", coldVecChunkGets)
	}

	// 2. Verify repeat query uses cached blocks (0 additional block Get calls, 0 vec:chunk:* reads).
	_, err = eng.vectorSearch([]string{"cluster11"}, nil, topK)
	if err != nil {
		t.Fatalf("repeat vectorSearch(cluster11): %v", err)
	}
	counted.mu.Lock()
	afterRepeatGets := 0
	for _, n := range counted.hnswBlkGets {
		afterRepeatGets += n
	}
	afterRepeatVecChunks := 0
	for _, n := range counted.vecChunkGets {
		afterRepeatVecChunks += n
	}
	counted.mu.Unlock()
	if afterRepeatGets != coldBlkGetsTotal {
		t.Fatalf("repeat query fetched extra blocks: before=%d after=%d", coldBlkGetsTotal, afterRepeatGets)
	}
	if afterRepeatVecChunks != 0 {
		t.Fatalf("expected 0 vec:chunk:* reads after repeat HNSW search, got %d", afterRepeatVecChunks)
	}

	// 3. Measure recall@10 across 24 queries (12 cluster centroids + 12 perturbed queries)
	// against exact int8 ground truth, asserting 0 vec:chunk:* reads during all HNSW searches.
	emeta, err := eng.ensureVecMeta()
	if err != nil || emeta == nil {
		t.Fatalf("ensureVecMeta: %v", err)
	}
	rng := rand.New(rand.NewSource(999))
	queries := make([][]int8, 0, numClusters*2)
	for c := 0; c < numClusters; c++ {
		queries = append(queries, centroids[c])
		qf := make([]float64, dims)
		for d := 0; d < dims; d++ {
			qf[d] = float64(centroids[c][d])/127.0 + 0.05*rng.NormFloat64()
		}
		queries = append(queries, normalizeToInt8(qf))
	}

	gotAll := make([][]vecScore, len(queries))
	for qi, qvec := range queries {
		got, err := eng.vectorSearchByVec(emeta, qvec, nil, topK)
		if err != nil {
			t.Fatalf("query %d HNSW search: %v", qi, err)
		}
		gotAll[qi] = got
	}

	counted.mu.Lock()
	totalHNSWVecChunkGets := 0
	for _, n := range counted.vecChunkGets {
		totalHNSWVecChunkGets += n
	}
	counted.mu.Unlock()
	t.Logf("total vec:chunk:* reads across all HNSW queries = %d", totalHNSWVecChunkGets)
	if totalHNSWVecChunkGets != 0 {
		t.Fatalf("expected 0 vec:chunk:* reads during HNSW search, got %d", totalHNSWVecChunkGets)
	}

	_, chunks, err := eng.ensureVectors()
	if err != nil {
		t.Fatalf("ensureVectors: %v", err)
	}
	var totalRecallVsSQ4 float64
	var totalRecallVsInt8 float64
	var totalCosineRatio float64
	code := make([]byte, sq4CodeSize(dims))

	for qi, qvec := range queries {
		got := gotAll[qi]
		want, err := eng.vectorSearchBruteForce(qvec, nil, topK)
		if err != nil {
			t.Fatalf("query %d brute-force search: %v", qi, err)
		}
		if len(want) == 0 {
			continue
		}

		// Compute exact brute-force SQ4 top-K and exact int8 cosine for every doc.
		qf, qSum := int8ToFloat32Query(qvec)
		sq4All := make([]vecScore, 0, numDocs)
		exactCosByID := make(map[uint32]float64, numDocs)
		for ci := range chunks {
			for i, id := range chunks[ci].ids {
				vec := chunks[ci].vecs[i*dims : (i+1)*dims]
				exactCosByID[id] = float64(dotInt8(qvec, vec)) / 16129.0
				quantizeSQ4(vec, code)
				sc := dotSQ4(qf, qSum, code, dims)
				if sc >= float32(vecMinDot) {
					sq4All = append(sq4All, vecScore{id: id, score: sc / 16129.0})
				}
			}
		}
		sort.Slice(sq4All, func(i, j int) bool {
			if sq4All[i].score != sq4All[j].score {
				return sq4All[i].score > sq4All[j].score
			}
			return sq4All[i].id < sq4All[j].id
		})
		sq4Top := sq4All
		if len(sq4Top) > topK {
			sq4Top = sq4Top[:topK]
		}
		sq4Set := make(map[uint32]struct{}, len(sq4Top))
		for _, s := range sq4Top {
			sq4Set[s.id] = struct{}{}
		}
		wantSet := make(map[uint32]float32, len(want))
		var wantCosSum float64
		for _, w := range want {
			wantSet[w.id] = w.score
			wantCosSum += float64(w.score)
		}

		matchedSQ4 := 0
		matchedInt8 := 0
		var gotCosSum float64
		for i, g := range got {
			if i > 0 && got[i].score > got[i-1].score {
				t.Fatalf("query %d results not sorted descending at %d: %v > %v", qi, i, got[i].score, got[i-1].score)
			}
			if _, ok := sq4Set[g.id]; ok {
				matchedSQ4++
			}
			exactCos := exactCosByID[g.id]
			gotCosSum += exactCos
			if ws, ok := wantSet[g.id]; ok {
				matchedInt8++
				if math.Abs(float64(g.score-ws)) > 0.10 {
					t.Fatalf("query %d doc %d SQ4 score drift too large: hnsw=%v brute=%v", qi, g.id, g.score, ws)
				}
			}
		}
		totalRecallVsSQ4 += float64(matchedSQ4) / float64(len(sq4Top))
		totalRecallVsInt8 += float64(matchedInt8) / float64(len(want))
		if len(got) > 0 && wantCosSum > 0 {
			gotMeanCos := gotCosSum / float64(len(got))
			wantMeanCos := wantCosSum / float64(len(want))
			totalCosineRatio += gotMeanCos / wantMeanCos
		}
	}
	avgRecallVsSQ4 := totalRecallVsSQ4 / float64(len(queries))
	avgRecallVsInt8 := totalRecallVsInt8 / float64(len(queries))
	avgCosineRatio := totalCosineRatio / float64(len(queries))
	t.Logf("HNSW inline SQ4 over %d queries: recall@%d vs SQ4=%.4f, recall@%d vs int8=%.4f, exact-int8 cosine ratio=%.4f (vec:chunk:* reads=%d)",
		len(queries), topK, avgRecallVsSQ4, topK, avgRecallVsInt8, avgCosineRatio, totalHNSWVecChunkGets)
	if avgRecallVsSQ4 < 0.90 {
		t.Fatalf("recall@%d vs exact SQ4 = %.4f, want >= 0.90", topK, avgRecallVsSQ4)
	}
	if avgCosineRatio < 0.98 {
		t.Fatalf("exact-int8 mean cosine ratio = %.4f, want >= 0.98", avgCosineRatio)
	}
	if avgRecallVsInt8 < 0.55 {
		t.Fatalf("recall@%d vs exact int8 = %.4f, want >= 0.55", topK, avgRecallVsInt8)
	}
}

func TestHNSWFilteredSearch(t *testing.T) {
	tmpDir := t.TempDir()
	dbDir := filepath.Join(tmpDir, "db")
	const (
		dims        = 64
		numDocs     = 1500
		numClusters = 12
		topK        = 10
	)

	writeTestManifest(t, dbDir, numDocs)
	vocabPath, docsPath, docIDs, _, _ := writeSyntheticPotionBins(t, tmpDir, dims, numDocs, numClusters)
	if _, err := IngestPotionVectors(dbDir, vocabPath, docsPath, "synthetic-64d"); err != nil {
		t.Fatalf("IngestPotionVectors: %v", err)
	}

	eng, err := OpenEngine(dbDir)
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer func() { _ = eng.Close() }()

	// Allow every 3rd document (~33% selectivity).
	allowed := make(map[uint32]struct{}, numDocs/3)
	for i := 0; i < numDocs; i += 3 {
		allowed[docIDs[i]] = struct{}{}
	}

	got, err := eng.vectorSearch([]string{"cluster5"}, allowed, topK)
	if err != nil {
		t.Fatalf("filtered vectorSearch: %v", err)
	}
	if len(got) != topK {
		t.Fatalf("filtered vectorSearch returned %d hits, want %d", len(got), topK)
	}
	for i, h := range got {
		if _, ok := allowed[h.id]; !ok {
			t.Fatalf("hit %d docID=%d not in allowedSet", i, h.id)
		}
		if i > 0 && got[i].score > got[i-1].score {
			t.Fatalf("results not sorted descending at %d: %v > %v", i, got[i].score, got[i-1].score)
		}
	}

	// Check recall against filtered brute-force.
	qvec, ok := eng.embedQuery([]string{"cluster5"}, dims)
	if !ok {
		t.Fatal("embedQuery failed")
	}
	want, err := eng.vectorSearchBruteForce(qvec, allowed, topK)
	if err != nil {
		t.Fatalf("filtered brute force: %v", err)
	}
	wantSet := make(map[uint32]struct{}, len(want))
	for _, w := range want {
		wantSet[w.id] = struct{}{}
	}
	matched := 0
	for _, g := range got {
		if _, ok := wantSet[g.id]; ok {
			matched++
		}
	}
	recall := float64(matched) / float64(len(want))
	t.Logf("filtered recall@%d (33%% selectivity) = %.4f", topK, recall)
	if recall < 0.80 {
		t.Fatalf("filtered recall@%d = %.4f, want >= 0.80", topK, recall)
	}
}

func TestHNSWFallbackWithoutMeta(t *testing.T) {
	tmpDir := t.TempDir()
	dbDir := filepath.Join(tmpDir, "db")
	const dims = 32

	// Create an "old pack" containing vec:meta, vec:tok:*, vec:chunk:0 but NO vec:hnsw:meta.
	writeTestManifest(t, dbDir, 3)
	db, err := OpenForBuild(dbDir)
	if err != nil {
		t.Fatalf("OpenForBuild: %v", err)
	}

	q := make([]int8, dims)
	for d := 0; d < dims; d++ {
		q[d] = 22
	}
	tokBytes := make([]byte, dims)
	for d := 0; d < dims; d++ {
		tokBytes[d] = byte(q[d])
	}
	if err := db.Set(KeyVecTok("algebra"), tokBytes); err != nil {
		t.Fatalf("set vec:tok: %v", err)
	}

	// Write 3 docs in vec:chunk:0 with descending similarity to q.
	var chunk bytes.Buffer
	docScales := []struct {
		id    uint32
		scale int8
	}{
		{id: 10, scale: 10},
		{id: 20, scale: 22},
		{id: 30, scale: 15},
	}
	for _, ds := range docScales {
		_ = binary.Write(&chunk, binary.LittleEndian, ds.id)
		for d := 0; d < dims; d++ {
			chunk.WriteByte(byte(ds.scale))
		}
	}
	if err := db.Set(KeyVecChunk(0), chunk.Bytes()); err != nil {
		t.Fatalf("set vec:chunk:0: %v", err)
	}
	metaBytes, _ := json.Marshal(&VectorMeta{
		Model:     "legacy",
		Dims:      dims,
		Count:     3,
		ChunkSize: vecChunkSize,
		Chunks:    1,
	})
	if err := db.Set(KeyVecMeta, metaBytes); err != nil {
		t.Fatalf("set vec:meta: %v", err)
	}
	if err := db.Checkpoint(); err != nil {
		t.Fatalf("checkpoint: %v", err)
	}
	_ = db.Close()

	eng, err := OpenEngine(dbDir)
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer func() { _ = eng.Close() }()

	hits, err := eng.vectorSearch([]string{"algebra"}, nil, 3)
	if err != nil {
		t.Fatalf("fallback vectorSearch: %v", err)
	}
	if len(hits) != 3 {
		t.Fatalf("got %d hits, want 3", len(hits))
	}
	if hits[0].id != 20 || hits[1].id != 30 || hits[2].id != 10 {
		t.Fatalf("unexpected fallback ranking: %+v", hits)
	}
}

func TestHNSWConcurrentQueries(t *testing.T) {
	tmpDir := t.TempDir()
	dbDir := filepath.Join(tmpDir, "db")
	const (
		dims        = 64
		numDocs     = 600
		numClusters = 8
	)

	writeTestManifest(t, dbDir, numDocs)
	vocabPath, docsPath, _, _, _ := writeSyntheticPotionBins(t, tmpDir, dims, numDocs, numClusters)
	if _, err := IngestPotionVectors(dbDir, vocabPath, docsPath, "synthetic-64d"); err != nil {
		t.Fatalf("IngestPotionVectors: %v", err)
	}

	eng, err := OpenEngine(dbDir)
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer func() { _ = eng.Close() }()

	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for r := 0; r < 4; r++ {
				tok := fmt.Sprintf("cluster%d", (id+r)%numClusters)
				hits, err := eng.vectorSearch([]string{strings.ToLower(tok)}, nil, 10)
				if err != nil {
					errs <- err
					return
				}
				if len(hits) == 0 {
					errs <- fmt.Errorf("empty hits for %s", tok)
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent query error: %v", err)
	}
}

func TestSelectTopIDs_PreservesHighVecRankBoostWithHighDocIDs(t *testing.T) {
	eng := &Engine{
		megaSet:    map[uint32]struct{}{1: {}, 2: {}, 3: {}},
		carrierSet: map[uint32]struct{}{1: {}, 4: {}},
	}

	candidates := make([]uint32, 0, 200)
	for id := uint32(1); id <= 197; id++ {
		candidates = append(candidates, id)
	}
	// High docIDs that would be truncated by docID ordering without vecRankBoost.
	highVecIDs := []uint32{90001, 90002, 90003}
	candidates = append(candidates, highVecIDs...)

	exactLastSet := map[uint32]struct{}{1: {}, 2: {}}
	vecRankBoost := map[uint32]float64{
		90002: 35.0,
		90003: 28.0,
		90001: 15.0,
	}

	got := eng.selectTopIDs(candidates, nil, exactLastSet, vecRankBoost, maxRankHydrate)
	if len(got) != maxRankHydrate {
		t.Fatalf("selectTopIDs returned %d IDs, want %d", len(got), maxRankHydrate)
	}
	// Top 3 must be the high-vecRankBoost docIDs in descending boost order.
	wantTop := []uint32{90002, 90003, 90001}
	for i, w := range wantTop {
		if got[i] != w {
			t.Fatalf("got[%d] = %d, want %d (full top 5: %v)", i, got[i], w, got[:5])
		}
	}
}

func TestDotInt8UnrolledCorrectness(t *testing.T) {
	rng := rand.New(rand.NewSource(777))
	for _, n := range []int{0, 1, 2, 7, 8, 9, 15, 16, 17, 63, 64, 255, 256} {
		a := make([]int8, n)
		b := make([]int8, n)
		var want int32
		for i := 0; i < n; i++ {
			a[i] = int8(rng.Intn(255) - 127)
			b[i] = int8(rng.Intn(255) - 127)
			want += int32(a[i]) * int32(b[i])
		}
		if got := dotInt8(a, b); got != want {
			t.Fatalf("dotInt8(len=%d) = %d, want %d", n, got, want)
		}
	}
}

func makeRandomInt8Corpus(n, dims int) ([]uint32, []int8) {
	rng := rand.New(rand.NewSource(4242))
	docIDs := make([]uint32, n)
	vecs := make([]int8, n*dims)
	raw := make([]float64, dims)
	for i := 0; i < n; i++ {
		docIDs[i] = uint32(i + 1)
		for d := 0; d < dims; d++ {
			raw[d] = rng.NormFloat64()
		}
		copy(vecs[i*dims:(i+1)*dims], normalizeToInt8(raw))
	}
	return docIDs, vecs
}

func BenchmarkBuildHNSW_4096x256(b *testing.B) {
	docIDs, vecs := makeRandomInt8Corpus(4096, 256)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		g := buildHNSW(docIDs, vecs, 256)
		if g.count != 4096 {
			b.Fatalf("unexpected count: %d", g.count)
		}
	}
}

func BenchmarkBuildHNSW_32768x256(b *testing.B) {
	docIDs, vecs := makeRandomInt8Corpus(32768, 256)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		g := buildHNSW(docIDs, vecs, 256)
		if g.count != 32768 {
			b.Fatalf("unexpected count: %d", g.count)
		}
	}
}

func TestSearch_OptionalSemanticToggleAndFallback(t *testing.T) {
	tmpDir := t.TempDir()
	repoDir := filepath.Join(tmpDir, "repo")
	dbDir := filepath.Join(tmpDir, "db")

	if err := os.MkdirAll(filepath.Join(repoDir, "PaperLib", "NumberTheory", "Zeta"), 0o755); err != nil {
		t.Fatal(err)
	}

	var leanSrc strings.Builder
	leanSrc.WriteString("module\nnamespace PaperLib.NumberTheory.Zeta\n\n")
	// 12 declarations matching both "riemann" and "zeta" (>= 10 exact lexical hits).
	for i := 1; i <= 12; i++ {
		fmt.Fprintf(&leanSrc, "/-- Analytic continuation of the Riemann zeta function case %d. -/\n", i)
		fmt.Fprintf(&leanSrc, "theorem riemann_zeta_case_%d (s : Nat) : s = s := rfl\n\n", i)
	}
	// 2 declarations matching "selmer" and "rank" (< 10 exact lexical hits).
	for i := 1; i <= 2; i++ {
		fmt.Fprintf(&leanSrc, "/-- Bounding the Selmer rank for elliptic curves case %d. -/\n", i)
		fmt.Fprintf(&leanSrc, "theorem selmer_rank_case_%d (n : Nat) : n = n := rfl\n\n", i)
	}
	leanSrc.WriteString("end PaperLib.NumberTheory.Zeta\n")

	leanPath := filepath.Join(repoDir, "PaperLib", "NumberTheory", "Zeta", "Basic.lean")
	if err := os.WriteFile(leanPath, []byte(leanSrc.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	manifest, err := BuildIndex(BuildOptions{
		RepoDir:   repoDir,
		WorkDir:   dbDir,
		CommitSHA: "deadbeef",
		Workers:   2,
	})
	if err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}
	if manifest.TotalDecls != 14 {
		t.Fatalf("expected 14 decls, got %d", manifest.TotalDecls)
	}

	// Ingest synthetic Potion-8M vectors + HNSW index for all 14 declarations.
	const dims = 32
	baseVec := make([]float64, dims)
	for d := 0; d < dims; d++ {
		baseVec[d] = 1.0
	}
	unitInt8 := normalizeToInt8(baseVec)

	vocabTokens := []string{"riemann", "zeta", "selmer", "rank", "analytic", "elliptic"}
	vocabPath := filepath.Join(tmpDir, "vocab.bin")
	var vb bytes.Buffer
	vb.WriteString("PVOC")
	_ = binary.Write(&vb, binary.LittleEndian, uint32(dims))
	_ = binary.Write(&vb, binary.LittleEndian, uint32(len(vocabTokens)))
	for _, tok := range vocabTokens {
		_ = binary.Write(&vb, binary.LittleEndian, uint16(len(tok)))
		vb.WriteString(tok)
		for d := 0; d < dims; d++ {
			vb.WriteByte(byte(unitInt8[d]))
		}
	}
	if err := os.WriteFile(vocabPath, vb.Bytes(), 0o644); err != nil {
		t.Fatalf("write vocab.bin: %v", err)
	}

	docsPath := filepath.Join(tmpDir, "docs.bin")
	var dbBuf bytes.Buffer
	dbBuf.WriteString("PDOC")
	_ = binary.Write(&dbBuf, binary.LittleEndian, uint32(dims))
	_ = binary.Write(&dbBuf, binary.LittleEndian, uint32(manifest.TotalDecls))
	for id := uint32(1); id <= uint32(manifest.TotalDecls); id++ {
		_ = binary.Write(&dbBuf, binary.LittleEndian, id)
		for d := 0; d < dims; d++ {
			dbBuf.WriteByte(byte(unitInt8[d]))
		}
	}
	if err := os.WriteFile(docsPath, dbBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write docs.bin: %v", err)
	}

	if _, err := IngestPotionVectors(dbDir, vocabPath, docsPath, "synthetic-32d"); err != nil {
		t.Fatalf("IngestPotionVectors: %v", err)
	}

	roDB, err := OpenReadOnly(dbDir)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	counted := newCountingReadStore(roDB)
	eng, err := NewEngine(counted)
	if err != nil {
		_ = roDB.Close()
		t.Fatalf("NewEngine: %v", err)
	}
	defer func() { _ = eng.Close() }()

	countVecReads := func() (hnswGets, chunkGets int) {
		counted.mu.Lock()
		defer counted.mu.Unlock()
		for _, n := range counted.hnswAnyGets {
			hnswGets += n
		}
		for _, n := range counted.vecChunkGets {
			chunkGets += n
		}
		return hnswGets, chunkGets
	}

	// 1. 2-word query with >= 10 exact lexical hits and Semantic: false -> lexical-only, 0 vec:hnsw:* / vec:chunk:* reads.
	resLex, err := eng.Search(SearchQuery{
		Q:        "riemann zeta",
		Semantic: false,
		Limit:    25,
	})
	if err != nil {
		t.Fatalf("Search(riemann zeta, Semantic=false): %v", err)
	}
	if resLex.SearchMode != "lexical" {
		t.Fatalf("SearchMode = %q, want %q", resLex.SearchMode, "lexical")
	}
	if resLex.Total < 10 {
		t.Fatalf("Total = %d, want >= 10", resLex.Total)
	}
	hnswGets, chunkGets := countVecReads()
	if hnswGets != 0 || chunkGets != 0 {
		t.Fatalf("lexical-first query performed vector reads: vec:hnsw:*=%d, vec:chunk:*=%d, want 0", hnswGets, chunkGets)
	}

	// 2. Same 2-word query with Semantic: true -> triggers HNSW and returns SearchMode == "hybrid".
	resHybrid, err := eng.Search(SearchQuery{
		Q:        "riemann zeta",
		Semantic: true,
		Limit:    25,
	})
	if err != nil {
		t.Fatalf("Search(riemann zeta, Semantic=true): %v", err)
	}
	if resHybrid.SearchMode != "hybrid" {
		t.Fatalf("SearchMode = %q, want %q", resHybrid.SearchMode, "hybrid")
	}
	hnswGetsAfterOptIn, chunkGetsAfterOptIn := countVecReads()
	if hnswGetsAfterOptIn == 0 {
		t.Fatalf("expected HNSW reads when Semantic=true, got 0")
	}
	if chunkGetsAfterOptIn != 0 {
		t.Fatalf("expected 0 vec:chunk:* reads with HNSW index, got %d", chunkGetsAfterOptIn)
	}

	// 3a. Query with < 10 exact lexical hits and Semantic: false -> automatic HNSW fallback ("hybrid").
	resFallbackHybrid, err := eng.Search(SearchQuery{
		Q:        "selmer rank",
		Semantic: false,
		Limit:    25,
	})
	if err != nil {
		t.Fatalf("Search(selmer rank, Semantic=false): %v", err)
	}
	if resFallbackHybrid.SearchMode != "hybrid" {
		t.Fatalf("fallback SearchMode = %q, want %q", resFallbackHybrid.SearchMode, "hybrid")
	}

	// 3b. Query with 0 exact lexical hits and Semantic: false -> automatic HNSW fallback ("semantic").
	resFallbackSemantic, err := eng.Search(SearchQuery{
		Q:        "analytic elliptic",
		Semantic: false,
		Limit:    25,
	})
	if err != nil {
		t.Fatalf("Search(analytic elliptic, Semantic=false): %v", err)
	}
	if resFallbackSemantic.SearchMode != "semantic" {
		t.Fatalf("zero-lexical fallback SearchMode = %q, want %q", resFallbackSemantic.SearchMode, "semantic")
	}
	if resFallbackSemantic.Total == 0 {
		t.Fatalf("expected semantic fallback hits, got 0")
	}
}
