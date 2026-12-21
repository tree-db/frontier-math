//go:build !(js && wasm)

package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/snissn/frontier-math/tools/internal/remotestore"
	"github.com/snissn/frontier-math/tools/internal/searchdb"
)

type mcpTestFixture struct {
	workDir  string
	outDir   string
	manifest *searchdb.Manifest
}

func setupMCPFixture(t *testing.T) mcpTestFixture {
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

	workDir := filepath.Join(t.TempDir(), "workdb")
	outDir := filepath.Join(t.TempDir(), "releaseout")

	m, err := searchdb.BuildIndex(searchdb.BuildOptions{
		WorkDir:   workDir,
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
	packed, err := searchdb.PackDir(workDir, outDir, m, searchdb.DefaultMaxPackMB)
	if err != nil {
		t.Fatalf("PackDir: %v", err)
	}
	return mcpTestFixture{workDir: workDir, outDir: outDir, manifest: packed}
}

type decodedRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error"`
}

func runSession(t *testing.T, srv *Server, lines ...string) []decodedRPCResponse {
	t.Helper()
	input := strings.Join(lines, "\n") + "\n"
	var out bytes.Buffer
	if err := srv.Serve(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	var resps []decodedRPCResponse
	for _, rawLine := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if strings.TrimSpace(rawLine) == "" {
			continue
		}
		var r decodedRPCResponse
		if err := json.Unmarshal([]byte(rawLine), &r); err != nil {
			t.Fatalf("invalid JSON response line %q: %v", rawLine, err)
		}
		if r.JSONRPC != "2.0" {
			t.Fatalf("expected jsonrpc 2.0, got %q", r.JSONRPC)
		}
		resps = append(resps, r)
	}
	return resps
}

func decodeToolResult(t *testing.T, resp decodedRPCResponse) callToolResult {
	t.Helper()
	if resp.Error != nil {
		t.Fatalf("unexpected JSON-RPC error: %+v", resp.Error)
	}
	var ctr callToolResult
	if err := json.Unmarshal(resp.Result, &ctr); err != nil {
		t.Fatalf("unmarshal callToolResult: %v\nraw=%s", err, string(resp.Result))
	}
	if len(ctr.Content) != 1 || ctr.Content[0].Type != "text" {
		t.Fatalf("expected 1 text content item, got %+v", ctr)
	}
	return ctr
}

func TestServer_LifecycleProtocolAndErrors(t *testing.T) {
	fx := setupMCPFixture(t)
	eng, err := searchdb.OpenEngine(fx.workDir)
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer func() { _ = eng.Close() }()

	srv := New(eng)
	resps := runSession(t, srv,
		// 1. initialize with integer ID and supported protocolVersion
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		// 2. initialize with string ID and unsupported protocolVersion -> default 2024-11-05
		`{"jsonrpc":"2.0","id":"init-default","method":"initialize","params":{"protocolVersion":"1999-01-01"}}`,
		// 3. notification (no id) -> must produce NO response
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		// 4. unknown notification (no id) -> must produce NO response
		`{"jsonrpc":"2.0","method":"notifications/custom"}`,
		// 5. ping with string ID
		`{"jsonrpc":"2.0","id":"ping-1","method":"ping"}`,
		// 6. tools/list with integer ID
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		// 7. invalid JSON -> -32700
		`{not valid json`,
		// 8. unknown method -> -32601
		`{"jsonrpc":"2.0","id":3,"method":"does/not/exist"}`,
		// 9. tools/call invalid params (missing name) -> -32602
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{}}`,
		// 10. tools/call unknown tool -> -32602
		`{"jsonrpc":"2.0","id":"bad-tool","method":"tools/call","params":{"name":"unknown_tool","arguments":{}}}`,
		// 11. tools/call non-object arguments -> -32602
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"frontier_math_stats","arguments":[1,2,3]}}`,
	)

	// 11 lines minus 2 notifications = 9 responses.
	if len(resps) != 9 {
		t.Fatalf("expected 9 responses (notifications suppressed), got %d: %+v", len(resps), resps)
	}

	// Response 0: initialize (id=1, echoed 2025-03-26)
	if string(resps[0].ID) != "1" || resps[0].Error != nil {
		t.Fatalf("resp[0] unexpected: %+v", resps[0])
	}
	var init0 struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := json.Unmarshal(resps[0].Result, &init0); err != nil || init0.ProtocolVersion != "2025-03-26" {
		t.Fatalf("expected echoed protocolVersion 2025-03-26, got %q (err=%v)", init0.ProtocolVersion, err)
	}

	// Response 1: initialize (id="init-default", defaulted 2024-11-05)
	if string(resps[1].ID) != `"init-default"` || resps[1].Error != nil {
		t.Fatalf("resp[1] unexpected: %+v", resps[1])
	}
	var init1 struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := json.Unmarshal(resps[1].Result, &init1); err != nil || init1.ProtocolVersion != DefaultProtocolVersion {
		t.Fatalf("expected default protocolVersion %s, got %q (err=%v)", DefaultProtocolVersion, init1.ProtocolVersion, err)
	}

	// Response 2: ping
	if string(resps[2].ID) != `"ping-1"` || resps[2].Error != nil {
		t.Fatalf("ping unexpected: %+v", resps[2])
	}

	// Response 3: tools/list has all 7 tools
	if string(resps[3].ID) != "2" || resps[3].Error != nil {
		t.Fatalf("tools/list unexpected: %+v", resps[3])
	}
	var listRes struct {
		Tools []toolDefinition `json:"tools"`
	}
	if err := json.Unmarshal(resps[3].Result, &listRes); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	wantTools := map[string]bool{
		"frontier_math_search":         false,
		"frontier_math_get_decl":       false,
		"frontier_math_get_module":     false,
		"frontier_math_get_paper":      false,
		"frontier_math_search_authors": false,
		"frontier_math_get_author":     false,
		"frontier_math_stats":          false,
	}
	for _, td := range listRes.Tools {
		if _, ok := wantTools[td.Name]; !ok {
			t.Fatalf("unexpected tool %q in tools/list", td.Name)
		}
		wantTools[td.Name] = true
	}
	for name, seen := range wantTools {
		if !seen {
			t.Fatalf("missing tool %q in tools/list", name)
		}
	}

	// Response 4: -32700 parse error
	if resps[4].Error == nil || resps[4].Error.Code != -32700 || string(resps[4].ID) != "null" {
		t.Fatalf("expected -32700 parse error with id=null, got %+v", resps[4])
	}

	// Response 5: -32601 unknown method
	if resps[5].Error == nil || resps[5].Error.Code != -32601 || string(resps[5].ID) != "3" {
		t.Fatalf("expected -32601 unknown method with id=3, got %+v", resps[5])
	}

	// Responses 6, 7, 8: -32602 invalid params
	for idx, wantID := range map[int]string{6: "4", 7: `"bad-tool"`, 8: "5"} {
		if resps[idx].Error == nil || resps[idx].Error.Code != -32602 || string(resps[idx].ID) != wantID {
			t.Fatalf("resp[%d]: expected -32602 with id=%s, got %+v", idx, wantID, resps[idx])
		}
	}
}

func TestServer_AllSevenToolsAndDomainErrors(t *testing.T) {
	fx := setupMCPFixture(t)
	eng, err := searchdb.OpenEngine(fx.workDir)
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer func() { _ = eng.Close() }()

	srv := New(eng)

	// 1. frontier_math_stats
	resps := runSession(t, srv,
		`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"frontier_math_stats","arguments":{}}}`,
	)
	ctr := decodeToolResult(t, resps[0])
	if ctr.IsError {
		t.Fatalf("stats returned isError: %s", ctr.Content[0].Text)
	}
	var statsRes searchdb.StatsResult
	if err := json.Unmarshal([]byte(ctr.Content[0].Text), &statsRes); err != nil {
		t.Fatalf("unmarshal stats: %v", err)
	}
	if statsRes.Manifest.TotalDecls != fx.manifest.TotalDecls || statsRes.Manifest.TotalDecls < 4 {
		t.Fatalf("unexpected stats TotalDecls=%d", statsRes.Manifest.TotalDecls)
	}

	// 2. frontier_math_search (valid + subarea-without-area isError)
	resps = runSession(t, srv,
		`{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"frontier_math_search","arguments":{"q":"bialgebra","area":"Algebra","subarea":"Lie","limit":10}}}`,
		`{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"frontier_math_search","arguments":{"subarea":"Lie"}}}`,
		`{"jsonrpc":"2.0","id":13,"method":"tools/call","params":{"name":"frontier_math_search","arguments":{"corrections_only":true}}}`,
	)
	ctrSearch := decodeToolResult(t, resps[0])
	if ctrSearch.IsError {
		t.Fatalf("search returned isError: %s", ctrSearch.Content[0].Text)
	}
	var searchRes searchdb.SearchResult
	if err := json.Unmarshal([]byte(ctrSearch.Content[0].Text), &searchRes); err != nil {
		t.Fatalf("unmarshal search: %v", err)
	}
	if searchRes.Total == 0 || len(searchRes.Hits) == 0 {
		t.Fatalf("expected search hits for bialgebra, got %+v", searchRes)
	}
	declID := searchRes.Hits[0].ID

	ctrSubErr := decodeToolResult(t, resps[1])
	if !ctrSubErr.IsError || !strings.Contains(ctrSubErr.Content[0].Text, "subarea requires area") {
		t.Fatalf("expected isError for subarea without area, got %+v", ctrSubErr)
	}

	ctrCorr := decodeToolResult(t, resps[2])
	if ctrCorr.IsError {
		t.Fatalf("corrections search returned isError: %s", ctrCorr.Content[0].Text)
	}
	var corrRes searchdb.SearchResult
	if err := json.Unmarshal([]byte(ctrCorr.Content[0].Text), &corrRes); err != nil {
		t.Fatalf("unmarshal corrections search: %v", err)
	}
	if corrRes.Total == 0 {
		t.Fatal("expected at least 1 correction hit")
	}

	// 3. frontier_math_get_decl (valid + invalid IDs)
	validDeclReq, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      20,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "frontier_math_get_decl",
			"arguments": map[string]any{"decl_id": declID},
		},
	})
	resps = runSession(t, srv,
		string(validDeclReq),
		`{"jsonrpc":"2.0","id":21,"method":"tools/call","params":{"name":"frontier_math_get_decl","arguments":{"decl_id":0}}}`,
		`{"jsonrpc":"2.0","id":22,"method":"tools/call","params":{"name":"frontier_math_get_decl","arguments":{"decl_id":-1}}}`,
		`{"jsonrpc":"2.0","id":23,"method":"tools/call","params":{"name":"frontier_math_get_decl","arguments":{"decl_id":4294967296}}}`,
		`{"jsonrpc":"2.0","id":24,"method":"tools/call","params":{"name":"frontier_math_get_decl","arguments":{"decl_id":1.5}}}`,
		`{"jsonrpc":"2.0","id":25,"method":"tools/call","params":{"name":"frontier_math_get_decl","arguments":{"decl_id":"1"}}}`,
		`{"jsonrpc":"2.0","id":26,"method":"tools/call","params":{"name":"frontier_math_get_decl","arguments":{}}}`,
	)
	ctrDecl := decodeToolResult(t, resps[0])
	if ctrDecl.IsError {
		t.Fatalf("get_decl returned isError: %s", ctrDecl.Content[0].Text)
	}
	var declRes searchdb.DeclDetailResult
	if err := json.Unmarshal([]byte(ctrDecl.Content[0].Text), &declRes); err != nil {
		t.Fatalf("unmarshal decl: %v", err)
	}
	if declRes.Decl.ID != declID || len(declRes.Decl.Refs) == 0 {
		t.Fatalf("unexpected decl detail: %+v", declRes)
	}
	paperID := declRes.Decl.Refs[0].PaperID
	for i := 1; i < len(resps); i++ {
		bad := decodeToolResult(t, resps[i])
		if !bad.IsError {
			t.Fatalf("expected isError=true for invalid get_decl case %d, got %+v", i, bad)
		}
	}

	// 4. frontier_math_get_module (valid + missing module isError)
	resps = runSession(t, srv,
		`{"jsonrpc":"2.0","id":30,"method":"tools/call","params":{"name":"frontier_math_get_module","arguments":{"module":"PaperLib.Algebra.Lie.Bialgebra"}}}`,
		`{"jsonrpc":"2.0","id":31,"method":"tools/call","params":{"name":"frontier_math_get_module","arguments":{"module":"No.Such.Module"}}}`,
	)
	ctrMod := decodeToolResult(t, resps[0])
	if ctrMod.IsError {
		t.Fatalf("get_module returned isError: %s", ctrMod.Content[0].Text)
	}
	var modRes searchdb.ModuleResult
	if err := json.Unmarshal([]byte(ctrMod.Content[0].Text), &modRes); err != nil {
		t.Fatalf("unmarshal module: %v", err)
	}
	if len(modRes.Decls) != 3 {
		t.Fatalf("expected 3 decls in Bialgebra module, got %d", len(modRes.Decls))
	}
	ctrMissingMod := decodeToolResult(t, resps[1])
	if !ctrMissingMod.IsError || !strings.Contains(ctrMissingMod.Content[0].Text, "not found") {
		t.Fatalf("expected isError 'not found' for missing module, got %+v", ctrMissingMod)
	}

	// 5. frontier_math_get_paper (valid + unknown isError)
	validPaperReq, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      40,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "frontier_math_get_paper",
			"arguments": map[string]any{"paper_id": paperID, "limit": 10},
		},
	})
	resps = runSession(t, srv,
		string(validPaperReq),
		`{"jsonrpc":"2.0","id":41,"method":"tools/call","params":{"name":"frontier_math_get_paper","arguments":{"paper_id":"p_0000000000"}}}`,
	)
	ctrPaper := decodeToolResult(t, resps[0])
	if ctrPaper.IsError {
		t.Fatalf("get_paper returned isError: %s", ctrPaper.Content[0].Text)
	}
	var paperRes searchdb.PaperDetailResult
	if err := json.Unmarshal([]byte(ctrPaper.Content[0].Text), &paperRes); err != nil {
		t.Fatalf("unmarshal paper: %v", err)
	}
	if paperRes.Paper.ID != paperID || len(paperRes.Decls) == 0 {
		t.Fatalf("unexpected paper detail: %+v", paperRes)
	}
	ctrMissingPaper := decodeToolResult(t, resps[1])
	if !ctrMissingPaper.IsError {
		t.Fatalf("expected isError for unknown paper_id, got %+v", ctrMissingPaper)
	}

	// 6 & 7. frontier_math_search_authors & frontier_math_get_author
	resps = runSession(t, srv,
		`{"jsonrpc":"2.0","id":50,"method":"tools/call","params":{"name":"frontier_math_search_authors","arguments":{"q":"kaneko","limit":10,"offset":0}}}`,
		`{"jsonrpc":"2.0","id":51,"method":"tools/call","params":{"name":"frontier_math_get_author","arguments":{"norm":"ikuya kaneko"}}}`,
		`{"jsonrpc":"2.0","id":52,"method":"tools/call","params":{"name":"frontier_math_get_author","arguments":{"norm":"nobody here"}}}`,
	)
	ctrAuthors := decodeToolResult(t, resps[0])
	if ctrAuthors.IsError {
		t.Fatalf("search_authors returned isError: %s", ctrAuthors.Content[0].Text)
	}
	var authorsRes searchdb.AuthorsDirectoryResult
	if err := json.Unmarshal([]byte(ctrAuthors.Content[0].Text), &authorsRes); err != nil {
		t.Fatalf("unmarshal authors: %v", err)
	}
	if authorsRes.Total != 1 || authorsRes.Authors[0].Norm != "ikuya kaneko" {
		t.Fatalf("unexpected authors result: %+v", authorsRes)
	}

	ctrAuthor := decodeToolResult(t, resps[1])
	if ctrAuthor.IsError {
		t.Fatalf("get_author returned isError: %s", ctrAuthor.Content[0].Text)
	}
	var authorRes searchdb.AuthorDetailResult
	if err := json.Unmarshal([]byte(ctrAuthor.Content[0].Text), &authorRes); err != nil {
		t.Fatalf("unmarshal author: %v", err)
	}
	if authorRes.Author.Norm != "ikuya kaneko" || len(authorRes.Author.Coauthors) != 1 {
		t.Fatalf("unexpected author detail: %+v", authorRes)
	}

	ctrMissingAuthor := decodeToolResult(t, resps[2])
	if !ctrMissingAuthor.IsError {
		t.Fatalf("expected isError for unknown author, got %+v", ctrMissingAuthor)
	}
}

func TestServer_HandlesLargeLinesAbove64KiBAndCapsAt4MiB(t *testing.T) {
	fx := setupMCPFixture(t)
	eng, err := searchdb.OpenEngine(fx.workDir)
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer func() { _ = eng.Close() }()

	srv := New(eng)

	// Construct a valid request > 80 KiB (exceeding bufio.Scanner's 64 KiB cap).
	longQuery := strings.Repeat("a", 80*1024)
	largeReq, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      "large-ok",
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "frontier_math_search",
			"arguments": map[string]any{"q": longQuery},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Also construct an oversized line (> MaxLineBytes) followed by a valid ping.
	oversized := strings.Repeat("x", MaxLineBytes+128)
	pingReq := `{"jsonrpc":"2.0","id":"after-oversize","method":"ping"}`

	resps := runSession(t, srv, string(largeReq), oversized, pingReq)
	if len(resps) != 3 {
		t.Fatalf("expected 3 responses, got %d", len(resps))
	}
	if string(resps[0].ID) != `"large-ok"` || resps[0].Error != nil {
		t.Fatalf("large 80 KiB line failed: %+v", resps[0])
	}
	if resps[1].Error == nil || resps[1].Error.Code != -32700 {
		t.Fatalf("expected -32700 for oversized >4MiB line, got %+v", resps[1])
	}
	if string(resps[2].ID) != `"after-oversize"` || resps[2].Error != nil {
		t.Fatalf("expected server to recover cleanly after oversized line, got %+v", resps[2])
	}
}

func TestServer_RemoteBackedEndToEndSearch(t *testing.T) {
	fx := setupMCPFixture(t)

	const mountPrefix = "/frontier-math/release/"
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, mountPrefix) {
			http.NotFound(w, r)
			return
		}
		rel := strings.TrimPrefix(r.URL.Path, mountPrefix)
		http.ServeFile(w, r, filepath.Join(fx.outDir, filepath.FromSlash(rel)))
	}))
	defer httpSrv.Close()

	eng, err := remotestore.OpenEngine(context.Background(), remotestore.OpenOptions{
		ManifestURL: httpSrv.URL + mountPrefix + "manifest.json",
		CacheDir:    filepath.Join(t.TempDir(), "cache"),
		Transport:   httpSrv.Client().Transport,
	})
	if err != nil {
		t.Fatalf("remotestore.OpenEngine: %v", err)
	}
	defer func() { _ = eng.Close() }()

	srv := New(eng)
	resps := runSession(t, srv,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":"remote-search","method":"tools/call","params":{"name":"frontier_math_search","arguments":{"q":"bialgebra","limit":5}}}`,
		`{"jsonrpc":"2.0","id":"remote-author","method":"tools/call","params":{"name":"frontier_math_get_author","arguments":{"norm":"ikuya kaneko"}}}`,
	)
	if len(resps) != 3 {
		t.Fatalf("expected 3 responses, got %d", len(resps))
	}

	ctrSearch := decodeToolResult(t, resps[1])
	if ctrSearch.IsError {
		t.Fatalf("remote MCP search error: %s", ctrSearch.Content[0].Text)
	}
	var searchRes searchdb.SearchResult
	if err := json.Unmarshal([]byte(ctrSearch.Content[0].Text), &searchRes); err != nil {
		t.Fatalf("unmarshal remote search: %v", err)
	}
	if searchRes.Total == 0 || searchRes.Hits[0].Short != "LieBialgebra" {
		t.Fatalf("unexpected remote search result: %+v", searchRes)
	}

	ctrAuthor := decodeToolResult(t, resps[2])
	if ctrAuthor.IsError {
		t.Fatalf("remote MCP get_author error: %s", ctrAuthor.Content[0].Text)
	}
	var authorRes searchdb.AuthorDetailResult
	if err := json.Unmarshal([]byte(ctrAuthor.Content[0].Text), &authorRes); err != nil {
		t.Fatalf("unmarshal remote author: %v", err)
	}
	if authorRes.Author.Norm != "ikuya kaneko" {
		t.Fatalf("unexpected remote author result: %+v", authorRes)
	}
}

func TestServer_CancelUnblocksIdleStdin(t *testing.T) {
	srv := New(nil)

	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	defer func() { _ = pr.Close() }()

	outR, outW := io.Pipe()
	defer func() { _ = outW.Close() }()
	defer func() { _ = outR.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ctx, pr, outW)
	}()

	// Round-trip one ping so we know Serve has started and is now idle on open stdin.
	if _, err := io.WriteString(pw, `{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n"); err != nil {
		t.Fatalf("write ping: %v", err)
	}
	line, err := bufio.NewReader(outR).ReadString('\n')
	if err != nil {
		t.Fatalf("read ping response: %v", err)
	}
	if !strings.Contains(line, `"id":1`) {
		t.Fatalf("unexpected ping response: %q", line)
	}

	// Keep pw OPEN (idle stdin) and cancel ctx; Serve must return promptly.
	cancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled from Serve, got %v", err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Serve blocked on idle stdin after context cancellation")
	}
}

func TestServer_NewWithReaderStaleRetryAndErrorPropagation(t *testing.T) {
	fx := setupMCPFixture(t)
	eng, err := searchdb.OpenEngine(fx.workDir)
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer func() { _ = eng.Close() }()

	// 1. Verify stale-retry semantics (callback invoked twice before succeeding).
	attempts := 0
	retrySrv := NewWithReader(func(_ context.Context, fn func(*searchdb.Engine) error) error {
		attempts++
		if attempts == 1 {
			// First attempt simulates a stale generation triggering replay.
			_ = fn(eng)
			attempts++
			return fn(eng)
		}
		return fn(eng)
	})

	resps := runSession(t, retrySrv,
		`{"jsonrpc":"2.0","id":"search-retry","method":"tools/call","params":{"name":"frontier_math_search","arguments":{"q":"bialgebra","limit":5}}}`,
		`{"jsonrpc":"2.0","id":"stats-ok","method":"tools/call","params":{"name":"frontier_math_stats","arguments":{}}}`,
	)
	if len(resps) != 2 {
		t.Fatalf("expected 2 responses, got %d", len(resps))
	}
	ctrSearch := decodeToolResult(t, resps[0])
	if ctrSearch.IsError {
		t.Fatalf("expected search retry to succeed, got isError: %s", ctrSearch.Content[0].Text)
	}
	if attempts < 2 {
		t.Fatalf("expected at least 2 read attempts on retry path, got %d", attempts)
	}
	ctrStats := decodeToolResult(t, resps[1])
	if ctrStats.IsError {
		t.Fatalf("expected stats to succeed, got isError: %s", ctrStats.Content[0].Text)
	}

	// 2. Verify reader errors propagate cleanly as isError: true for both search and stats.
	wantErr := errors.New("stale snapshot refresh failed: 503 Service Unavailable")
	errSrv := NewWithReader(func(_ context.Context, _ func(*searchdb.Engine) error) error {
		return wantErr
	})
	resps = runSession(t, errSrv,
		`{"jsonrpc":"2.0","id":"search-err","method":"tools/call","params":{"name":"frontier_math_search","arguments":{"q":"bialgebra","limit":5}}}`,
		`{"jsonrpc":"2.0","id":"stats-err","method":"tools/call","params":{"name":"frontier_math_stats","arguments":{}}}`,
	)
	if len(resps) != 2 {
		t.Fatalf("expected 2 responses, got %d", len(resps))
	}
	for i, name := range []string{"frontier_math_search", "frontier_math_stats"} {
		ctr := decodeToolResult(t, resps[i])
		if !ctr.IsError {
			t.Fatalf("%s: expected isError=true on reader error, got %+v", name, ctr)
		}
		if !strings.Contains(ctr.Content[0].Text, wantErr.Error()) {
			t.Fatalf("%s: expected error %q, got %q", name, wantErr.Error(), ctr.Content[0].Text)
		}
	}
}

func buildSingleRepoEngine(t *testing.T, commitSHA, leanBody string) *searchdb.Engine {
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
	mustWrite("scripts/canonical_l2_taxonomy.json", `{"schema_version":1,"areas":{"Algebra":{}}}`)
	mustWrite("PaperLib/Algebra/Lie/Bialgebra.lean", leanBody)

	workDir := filepath.Join(t.TempDir(), "workdb")
	if _, err := searchdb.BuildIndex(searchdb.BuildOptions{
		RepoDir:   repoDir,
		WorkDir:   workDir,
		CommitSHA: commitSHA,
		Workers:   2,
	}); err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}
	eng, err := searchdb.OpenEngine(workDir)
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	return eng
}

func TestServer_GetDeclRejectsStaleNumericIDAfterRefresh(t *testing.T) {
	eng1 := buildSingleRepoEngine(t, "1111111111111111", `module
namespace PaperLib.Algebra.Lie

/-- A Lie bialgebra structure over a commutative ring. -/
structure LieBialgebra (R L : Type*) where
  cobracket : L → L

end PaperLib.Algebra.Lie
`)
	defer func() { _ = eng1.Close() }()

	// Insert a new declaration BEFORE LieBialgebra so sequential nextID++ shifts IDs.
	eng2 := buildSingleRepoEngine(t, "2222222222222222", `module
namespace PaperLib.Algebra.Lie

/-- Newly inserted declaration shifting subsequent IDs. -/
theorem aaa_inserted_before (x : Nat) : x = x := rfl

/-- A Lie bialgebra structure over a commutative ring. -/
structure LieBialgebra (R L : Type*) where
  cobracket : L → L

end PaperLib.Algebra.Lie
`)
	defer func() { _ = eng2.Close() }()

	// Confirm the shifted ID actually points to the wrong declaration on eng2.
	search1, err := eng1.Search(searchdb.SearchQuery{Q: "LieBialgebra", Limit: 5})
	if err != nil || len(search1.Hits) == 0 {
		t.Fatalf("eng1 search LieBialgebra: res=%+v err=%v", search1, err)
	}
	oldID := search1.Hits[0].ID
	shifted, err := eng2.DeclDetail(oldID)
	if err != nil {
		t.Fatalf("eng2 DeclDetail(%d): %v", oldID, err)
	}
	if shifted.Decl.Short == "LieBialgebra" {
		t.Fatalf("test fixture did not shift decl_id=%d across generations", oldID)
	}

	// Case 1: Refresh happens DURING frontier_math_get_decl replay (eng1 -> eng2).
	replaySrv := NewWithReader(func(_ context.Context, fn func(*searchdb.Engine) error) error {
		_ = fn(eng1)
		return fn(eng2)
	})
	declReq, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      "replay-decl",
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "frontier_math_get_decl",
			"arguments": map[string]any{"decl_id": oldID},
		},
	})
	resps := runSession(t, replaySrv, string(declReq))
	ctrReplay := decodeToolResult(t, resps[0])
	if !ctrReplay.IsError || !strings.Contains(ctrReplay.Content[0].Text, "snapshot refreshed") {
		t.Fatalf("expected stale-ID error on replay across refresh, got %+v", ctrReplay)
	}

	// Case 2: Refresh happens BETWEEN search (eng1) and get_decl (eng2).
	active := eng1
	swapSrv := NewWithReader(func(_ context.Context, fn func(*searchdb.Engine) error) error {
		return fn(active)
	})
	resps = runSession(t, swapSrv,
		`{"jsonrpc":"2.0","id":"search-g1","method":"tools/call","params":{"name":"frontier_math_search","arguments":{"q":"LieBialgebra","limit":5}}}`,
	)
	ctrSearch1 := decodeToolResult(t, resps[0])
	if ctrSearch1.IsError {
		t.Fatalf("search-g1 error: %+v", ctrSearch1)
	}
	var search1Snap struct {
		SnapshotID string `json:"snapshot_id"`
	}
	if err := json.Unmarshal([]byte(ctrSearch1.Content[0].Text), &search1Snap); err != nil || search1Snap.SnapshotID == "" {
		t.Fatalf("expected snapshot_id in search-g1 response, got %s (err=%v)", ctrSearch1.Content[0].Text, err)
	}

	// Another tool refreshes the session to eng2.
	active = eng2
	resps = runSession(t, swapSrv, string(declReq))
	ctrStale := decodeToolResult(t, resps[0])
	if !ctrStale.IsError || !strings.Contains(ctrStale.Content[0].Text, "snapshot refreshed") {
		t.Fatalf("expected stale-ID error after session refresh between search and get_decl, got %+v", ctrStale)
	}

	// An unrelated zero-hit search on eng2 must NOT overwrite lastListEng.
	resps = runSession(t, swapSrv,
		`{"jsonrpc":"2.0","id":"search-g2-empty","method":"tools/call","params":{"name":"frontier_math_search","arguments":{"q":"no_such_symbol_anywhere","limit":5}}}`,
		string(declReq),
	)
	if ctrEmpty := decodeToolResult(t, resps[0]); ctrEmpty.IsError {
		t.Fatalf("search-g2-empty error: %+v", ctrEmpty)
	}
	ctrAfterEmpty := decodeToolResult(t, resps[1])
	if !ctrAfterEmpty.IsError || !strings.Contains(ctrAfterEmpty.Content[0].Text, "snapshot refreshed") {
		t.Fatalf("expected zero-hit gen2 search not to clear stale-ID protection, got %+v", ctrAfterEmpty)
	}

	// An unrelated non-zero-hit search on eng2 runs; after any refresh:
	// - omitting snapshot_id MUST return errStaleDeclID,
	// - passing gen1's snapshot_id MUST return errStaleDeclID.
	resps = runSession(t, swapSrv,
		`{"jsonrpc":"2.0","id":"search-g2-other","method":"tools/call","params":{"name":"frontier_math_search","arguments":{"q":"aaa_inserted_before","limit":5}}}`,
		string(declReq),
	)
	if ctrOther := decodeToolResult(t, resps[0]); ctrOther.IsError {
		t.Fatalf("search-g2-other error: %+v", ctrOther)
	}
	ctrOmittedAfterOther := decodeToolResult(t, resps[1])
	if !ctrOmittedAfterOther.IsError || !strings.Contains(ctrOmittedAfterOther.Content[0].Text, "snapshot refreshed") {
		t.Fatalf("expected stale-ID error when snapshot_id is omitted after refresh + unrelated nonempty search, got %+v", ctrOmittedAfterOther)
	}
	boundOldReq, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      "bound-old-decl",
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "frontier_math_get_decl",
			"arguments": map[string]any{"decl_id": oldID, "snapshot_id": search1Snap.SnapshotID},
		},
	})
	resps = runSession(t, swapSrv, string(boundOldReq))
	ctrBoundOld := decodeToolResult(t, resps[0])
	if !ctrBoundOld.IsError || !strings.Contains(ctrBoundOld.Content[0].Text, "snapshot refreshed") {
		t.Fatalf("expected stale-ID error when gen1 snapshot_id is presented on gen2, got %+v", ctrBoundOld)
	}

	// Re-running search on eng2 returns eng2's snapshot_id and allows the new ID.
	resps = runSession(t, swapSrv,
		`{"jsonrpc":"2.0","id":"search-g2","method":"tools/call","params":{"name":"frontier_math_search","arguments":{"q":"LieBialgebra","limit":5}}}`,
	)
	ctrSearch2 := decodeToolResult(t, resps[0])
	if ctrSearch2.IsError {
		t.Fatalf("search-g2 error: %+v", ctrSearch2)
	}
	var res2 struct {
		searchdb.SearchResult
		SnapshotID string `json:"snapshot_id"`
	}
	if err := json.Unmarshal([]byte(ctrSearch2.Content[0].Text), &res2); err != nil {
		t.Fatalf("unmarshal search-g2: %v", err)
	}
	if res2.SnapshotID == "" || res2.SnapshotID == search1Snap.SnapshotID {
		t.Fatalf("expected distinct snapshot_id on gen2, g1=%q g2=%q", search1Snap.SnapshotID, res2.SnapshotID)
	}
	newID := res2.Hits[0].ID
	newDeclReq, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      "new-decl",
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "frontier_math_get_decl",
			"arguments": map[string]any{"decl_id": newID, "snapshot_id": res2.SnapshotID},
		},
	})
	resps = runSession(t, swapSrv, string(newDeclReq))
	ctrNew := decodeToolResult(t, resps[0])
	if ctrNew.IsError {
		t.Fatalf("expected get_decl(%d) after re-search to succeed, got %+v", newID, ctrNew)
	}
	var gotDetail searchdb.DeclDetailResult
	if err := json.Unmarshal([]byte(ctrNew.Content[0].Text), &gotDetail); err != nil {
		t.Fatalf("unmarshal new-decl: %v", err)
	}
	if gotDetail.Decl.Short != "LieBialgebra" {
		t.Fatalf("expected LieBialgebra after re-search, got %q", gotDetail.Decl.Short)
	}

	// Case 3: Token issued by server #1 must be rejected by a newly constructed server #2.
	srv2 := New(eng1)
	resps = runSession(t, srv2, string(boundOldReq))
	ctrCrossRestart := decodeToolResult(t, resps[0])
	if !ctrCrossRestart.IsError || !strings.Contains(ctrCrossRestart.Content[0].Text, "snapshot refreshed") {
		t.Fatalf("expected server #1 snapshot_id to be rejected by server #2, got %+v", ctrCrossRestart)
	}

	// Case 4: Repeated refreshes retain only the single curEng pointer (bounded state).
	engines := []*searchdb.Engine{eng1, eng2, &searchdb.Engine{}, &searchdb.Engine{}, &searchdb.Engine{}}
	boundedSrv := New(nil)
	var lastTok string
	for i, e := range engines {
		tok, refreshed := boundedSrv.observeEngine(e)
		if i > 0 && !refreshed {
			t.Fatalf("expected refreshed=true after swap %d", i)
		}
		if tok == lastTok {
			t.Fatalf("expected distinct token on swap %d, got %q", i, tok)
		}
		lastTok = tok
	}
	if boundedSrv.curEng != engines[len(engines)-1] {
		t.Fatalf("expected curEng to track only the latest engine")
	}
	if boundedSrv.nextGen != uint64(len(engines)) {
		t.Fatalf("expected nextGen=%d, got %d", len(engines), boundedSrv.nextGen)
	}
}
