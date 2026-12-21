package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/snissn/frontier-math/tools/internal/searchdb"
)

const (
	// DefaultProtocolVersion is the MCP protocol version returned when a client
	// omits or requests an unsupported protocolVersion.
	DefaultProtocolVersion = "2024-11-05"

	// MaxLineBytes caps a single JSON-RPC stdio message line at 4 MiB.
	MaxLineBytes = 4 << 20

	errCodeParseError     = -32700
	errCodeInvalidRequest = -32600
	errCodeMethodNotFound = -32601
	errCodeInvalidParams  = -32602
)

var supportedProtocolVersions = map[string]bool{
	"2024-11-05": true,
	"2025-03-26": true,
	"2025-06-18": true,
}

var errStaleDeclID = errors.New("snapshot refreshed since declaration IDs were issued; numeric decl_id may have shifted — re-run frontier_math_search, frontier_math_get_module, or frontier_math_get_paper before calling frontier_math_get_decl")

// Server serves the Frontier Math TreeDB index over MCP JSON-RPC 2.0 stdio.
type Server struct {
	read        func(context.Context, func(*searchdb.Engine) error) error
	name        string
	version     string
	mu          sync.Mutex
	lastListEng *searchdb.Engine
	engTokens   map[*searchdb.Engine]string
	nextGen     uint64
}

func (s *Server) snapshotToken(eng *searchdb.Engine) string {
	if eng == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.engTokens == nil {
		s.engTokens = make(map[*searchdb.Engine]string)
	}
	if tok, ok := s.engTokens[eng]; ok {
		return tok
	}
	s.nextGen++
	tok := fmt.Sprintf("gen-%d", s.nextGen)
	s.engTokens[eng] = tok
	return tok
}

func (s *Server) setLastListEngine(eng *searchdb.Engine) {
	if eng == nil {
		return
	}
	s.mu.Lock()
	s.lastListEng = eng
	s.mu.Unlock()
}

func (s *Server) getLastListEngine() *searchdb.Engine {
	s.mu.Lock()
	eng := s.lastListEng
	s.mu.Unlock()
	return eng
}

// New creates a new MCP Server backed by eng.
func New(eng *searchdb.Engine) *Server {
	var read func(context.Context, func(*searchdb.Engine) error) error
	if eng != nil {
		read = func(_ context.Context, fn func(*searchdb.Engine) error) error {
			return fn(eng)
		}
	}
	return NewWithReader(read)
}

// NewWithReader creates a new MCP Server that executes each tool call through
// read. Long-lived remote servers use this with a session reader so stale
// snapshot reads can refresh and replay cleanly.
func NewWithReader(read func(context.Context, func(*searchdb.Engine) error) error) *Server {
	return &Server{
		read:    read,
		name:    "frontier-math-treedb",
		version: "1.0.0",
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type toolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type callToolResult struct {
	Content []toolContent `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

var errLineTooLong = errors.New("JSON-RPC line exceeds maximum length")

type lineReadResult struct {
	line []byte
	eof  bool
	err  error
}

// Serve reads newline-delimited JSON-RPC 2.0 messages from r and writes
// single-line JSON-RPC responses to w until EOF or ctx cancellation.
// Blocking reads on r run in a dedicated goroutine so ctx cancellation
// unblocks Serve immediately even if r (e.g. stdin) remains open.
// It never writes diagnostic logs to w.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	br := bufio.NewReaderSize(r, 64*1024)
	bw := bufio.NewWriter(w)

	lines := make(chan lineReadResult)
	done := make(chan struct{})
	defer close(done)

	go func() {
		defer close(lines)
		for {
			line, eof, err := readLineLimited(br, MaxLineBytes)
			select {
			case lines <- lineReadResult{line: line, eof: eof, err: err}:
			case <-done:
				return
			}
			if eof || (err != nil && !errors.Is(err, errLineTooLong)) {
				return
			}
		}
	}()

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		var res lineReadResult
		select {
		case <-ctx.Done():
			return ctx.Err()
		case got, ok := <-lines:
			if !ok {
				return nil
			}
			res = got
		}

		if res.err != nil {
			if errors.Is(res.err, errLineTooLong) {
				resp := rpcResponse{
					JSONRPC: "2.0",
					ID:      json.RawMessage("null"),
					Error:   &rpcError{Code: errCodeParseError, Message: fmt.Sprintf("message exceeds %d byte limit", MaxLineBytes)},
				}
				if wErr := writeResponse(bw, resp); wErr != nil {
					return wErr
				}
				if res.eof {
					return nil
				}
				continue
			}
			return res.err
		}

		trimmed := bytes.TrimSpace(res.line)
		if len(trimmed) > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			if resp, send := s.handleMessage(ctx, trimmed); send {
				if wErr := writeResponse(bw, resp); wErr != nil {
					return wErr
				}
			}
		}

		if res.eof {
			return nil
		}
	}
}

// readLineLimited reads up to maxBytes until '\n' or EOF using bufio.Reader.ReadSlice
// (avoiding bufio.Scanner's 64 KiB cap and preventing unbounded memory allocation).
func readLineLimited(br *bufio.Reader, maxBytes int) ([]byte, bool, error) {
	var buf []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if err == nil {
			if len(buf)+len(chunk) > maxBytes {
				return nil, false, errLineTooLong
			}
			if len(buf) == 0 {
				out := make([]byte, len(chunk))
				copy(out, chunk)
				return out, false, nil
			}
			buf = append(buf, chunk...)
			return buf, false, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			if len(buf)+len(chunk) > maxBytes {
				// Drain remainder of oversized line cleanly.
				eof, drainErr := drainUntilNewline(br)
				if drainErr != nil {
					return nil, eof, drainErr
				}
				return nil, eof, errLineTooLong
			}
			buf = append(buf, chunk...)
			continue
		}
		if errors.Is(err, io.EOF) {
			if len(buf)+len(chunk) > maxBytes {
				return nil, true, errLineTooLong
			}
			if len(chunk) > 0 {
				buf = append(buf, chunk...)
			}
			return buf, true, nil
		}
		return nil, false, err
	}
}

func drainUntilNewline(br *bufio.Reader) (bool, error) {
	for {
		_, err := br.ReadSlice('\n')
		if err == nil {
			return false, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			return true, nil
		}
		return false, err
	}
}

func writeResponse(bw *bufio.Writer, resp rpcResponse) error {
	raw, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	if _, err := bw.Write(raw); err != nil {
		return err
	}
	if err := bw.WriteByte('\n'); err != nil {
		return err
	}
	return bw.Flush()
}

func (s *Server) handleMessage(ctx context.Context, raw []byte) (rpcResponse, bool) {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &rpcError{Code: errCodeParseError, Message: fmt.Sprintf("parse error: %v", err)},
		}, true
	}

	id := bytes.TrimSpace(req.ID)
	isNotification := len(id) == 0

	if req.JSONRPC != "2.0" || strings.TrimSpace(req.Method) == "" {
		if isNotification {
			id = json.RawMessage("null")
		}
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &rpcError{Code: errCodeInvalidRequest, Message: "invalid JSON-RPC 2.0 request"},
		}, true
	}

	switch req.Method {
	case "notifications/initialized", "notifications/cancelled":
		if isNotification {
			return rpcResponse{}, false
		}
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result:  map[string]any{},
		}, true

	case "initialize":
		res, rpcErr := s.handleInitialize(req.Params)
		if isNotification {
			return rpcResponse{}, false
		}
		return makeRPCResponse(id, res, rpcErr), true

	case "ping":
		if isNotification {
			return rpcResponse{}, false
		}
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result:  map[string]any{},
		}, true

	case "tools/list":
		if isNotification {
			return rpcResponse{}, false
		}
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: map[string]any{
				"tools": toolDefinitions(),
			},
		}, true

	case "tools/call":
		res, rpcErr := s.handleToolsCall(ctx, req.Params)
		if isNotification {
			return rpcResponse{}, false
		}
		return makeRPCResponse(id, res, rpcErr), true

	default:
		if isNotification {
			return rpcResponse{}, false
		}
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error: &rpcError{
				Code:    errCodeMethodNotFound,
				Message: fmt.Sprintf("method %q not found", req.Method),
			},
		}, true
	}
}

func makeRPCResponse(id json.RawMessage, result any, rpcErr *rpcError) rpcResponse {
	if rpcErr != nil {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error:   rpcErr,
		}
	}
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	}
}

func (s *Server) handleInitialize(rawParams json.RawMessage) (any, *rpcError) {
	protocolVersion := DefaultProtocolVersion
	if trimmed := bytes.TrimSpace(rawParams); len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if err := json.Unmarshal(trimmed, &p); err != nil {
			return nil, &rpcError{Code: errCodeInvalidParams, Message: fmt.Sprintf("invalid initialize params: %v", err)}
		}
		if v := strings.TrimSpace(p.ProtocolVersion); supportedProtocolVersions[v] {
			protocolVersion = v
		}
	}

	return map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities": map[string]any{
			"tools": map[string]any{},
		},
		"serverInfo": map[string]any{
			"name":    s.name,
			"version": s.version,
		},
	}, nil
}

func (s *Server) handleToolsCall(ctx context.Context, rawParams json.RawMessage) (any, *rpcError) {
	trimmed := bytes.TrimSpace(rawParams)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, &rpcError{Code: errCodeInvalidParams, Message: "tools/call requires params"}
	}
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments,omitempty"`
	}
	if err := json.Unmarshal(trimmed, &params); err != nil {
		return nil, &rpcError{Code: errCodeInvalidParams, Message: fmt.Sprintf("invalid tools/call params: %v", err)}
	}
	name := strings.TrimSpace(params.Name)
	if name == "" {
		return nil, &rpcError{Code: errCodeInvalidParams, Message: "tools/call requires non-empty tool name"}
	}

	argsRaw := bytes.TrimSpace(params.Arguments)
	if len(argsRaw) == 0 || bytes.Equal(argsRaw, []byte("null")) {
		argsRaw = []byte("{}")
	} else if argsRaw[0] != '{' {
		return nil, &rpcError{Code: errCodeInvalidParams, Message: "tools/call arguments must be a JSON object"}
	}

	if s.read == nil {
		return toolError("TreeDB search engine is not initialized"), nil
	}

	switch name {
	case "frontier_math_search":
		return s.callSearch(ctx, argsRaw), nil
	case "frontier_math_get_decl":
		return s.callGetDecl(ctx, argsRaw), nil
	case "frontier_math_get_module":
		return s.callGetModule(ctx, argsRaw), nil
	case "frontier_math_get_paper":
		return s.callGetPaper(ctx, argsRaw), nil
	case "frontier_math_search_authors":
		return s.callSearchAuthors(ctx, argsRaw), nil
	case "frontier_math_get_author":
		return s.callGetAuthor(ctx, argsRaw), nil
	case "frontier_math_stats":
		return s.callStats(ctx, argsRaw), nil
	default:
		return nil, &rpcError{Code: errCodeInvalidParams, Message: fmt.Sprintf("unknown tool %q", name)}
	}
}

func toolJSON(v any) callToolResult {
	b, err := json.Marshal(v)
	if err != nil {
		return toolError(fmt.Sprintf("marshal tool result: %v", err))
	}
	return callToolResult{
		Content: []toolContent{{Type: "text", Text: string(b)}},
	}
}

func toolJSONWithSnapshot(v any, snapshotID string) callToolResult {
	b, err := json.Marshal(v)
	if err != nil {
		return toolError(fmt.Sprintf("marshal tool result: %v", err))
	}
	if snapshotID == "" || len(b) < 2 || b[0] != '{' {
		return callToolResult{
			Content: []toolContent{{Type: "text", Text: string(b)}},
		}
	}
	tokJSON, err := json.Marshal(snapshotID)
	if err != nil {
		return toolError(fmt.Sprintf("marshal snapshot_id: %v", err))
	}
	var out bytes.Buffer
	out.Grow(len(b) + len(tokJSON) + 18)
	out.Write(b[:len(b)-1])
	if len(b) > 2 {
		out.WriteByte(',')
	}
	out.WriteString(`"snapshot_id":`)
	out.Write(tokJSON)
	out.WriteByte('}')
	return callToolResult{
		Content: []toolContent{{Type: "text", Text: out.String()}},
	}
}

func toolError(msg string) callToolResult {
	return callToolResult{
		Content: []toolContent{{Type: "text", Text: msg}},
		IsError: true,
	}
}

func (s *Server) callSearch(ctx context.Context, argsRaw []byte) callToolResult {
	var args struct {
		Q                    string `json:"q"`
		Lab                  string `json:"lab"`
		Repo                 string `json:"repo"`
		Area                 string `json:"area"`
		Subarea              string `json:"subarea"`
		Kind                 string `json:"kind"`
		MegaOnly             bool   `json:"mega_only"`
		MegaOnlyCamel        bool   `json:"megaOnly"`
		CarriersOnly         bool   `json:"carriers_only"`
		CarriersOnlyCamel    bool   `json:"carriersOnly"`
		CorrectionsOnly      bool   `json:"corrections_only"`
		CorrectionsOnlyCamel bool   `json:"correctionsOnly"`
		Semantic             bool   `json:"semantic"`
		Sort                 string `json:"sort"`
		Limit                int    `json:"limit"`
		Offset               int    `json:"offset"`
	}
	if err := json.Unmarshal(argsRaw, &args); err != nil {
		return toolError(fmt.Sprintf("invalid frontier_math_search arguments: %v", err))
	}
	if strings.TrimSpace(args.Subarea) != "" && strings.TrimSpace(args.Area) == "" {
		return toolError("subarea requires area")
	}

	var (
		res     searchdb.SearchResult
		usedEng *searchdb.Engine
	)
	if err := s.read(ctx, func(eng *searchdb.Engine) error {
		var err error
		res, err = eng.Search(searchdb.SearchQuery{
			Q:               args.Q,
			Lab:             args.Lab,
			Repo:            args.Repo,
			Area:            args.Area,
			Subarea:         args.Subarea,
			Kind:            args.Kind,
			MegaOnly:        args.MegaOnly || args.MegaOnlyCamel,
			CarriersOnly:    args.CarriersOnly || args.CarriersOnlyCamel,
			CorrectionsOnly: args.CorrectionsOnly || args.CorrectionsOnlyCamel,
			Semantic:        args.Semantic,
			Sort:            args.Sort,
			Limit:           args.Limit,
			Offset:          args.Offset,
		})
		if err == nil {
			usedEng = eng
		}
		return err
	}); err != nil {
		return toolError(err.Error())
	}
	if len(res.Hits) > 0 {
		s.setLastListEngine(usedEng)
	}
	return toolJSONWithSnapshot(res, s.snapshotToken(usedEng))
}

func (s *Server) callGetDecl(ctx context.Context, argsRaw []byte) callToolResult {
	var args struct {
		DeclID     json.RawMessage `json:"decl_id"`
		SnapshotID string          `json:"snapshot_id"`
	}
	if err := json.Unmarshal(argsRaw, &args); err != nil {
		return toolError(fmt.Sprintf("invalid frontier_math_get_decl arguments: %v", err))
	}
	id, err := parsePositiveUint32JSON(args.DeclID)
	if err != nil {
		return toolError(err.Error())
	}
	wantSnapshot := strings.TrimSpace(args.SnapshotID)
	expectedEng := s.getLastListEngine()
	var (
		res       *searchdb.DeclDetailResult
		firstEng  *searchdb.Engine
		staleSwap bool
	)
	if err := s.read(ctx, func(eng *searchdb.Engine) error {
		if firstEng == nil {
			firstEng = eng
		}
		if eng != firstEng {
			staleSwap = true
			return errStaleDeclID
		}
		if wantSnapshot != "" {
			if s.snapshotToken(eng) != wantSnapshot {
				staleSwap = true
				return errStaleDeclID
			}
		} else if expectedEng != nil && eng != expectedEng {
			staleSwap = true
			return errStaleDeclID
		}
		var err error
		res, err = eng.DeclDetail(id)
		return err
	}); err != nil {
		if staleSwap {
			return toolError(errStaleDeclID.Error())
		}
		return toolError(err.Error())
	}
	return toolJSON(res)
}

func parsePositiveUint32JSON(raw json.RawMessage) (uint32, error) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0, errors.New("decl_id is required and must be a positive uint32")
	}
	if strings.HasPrefix(s, `"`) {
		return 0, fmt.Errorf("decl_id must be a positive integer, got %s", s)
	}
	if strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("decl_id must be > 0, got %s", s)
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		if errors.Is(err, strconv.ErrRange) {
			return 0, fmt.Errorf("decl_id %s overflows uint32", s)
		}
		return 0, fmt.Errorf("decl_id must be a positive uint32 integer, got %s", s)
	}
	if v == 0 {
		return 0, errors.New("decl_id must be > 0")
	}
	if v > math.MaxUint32 {
		return 0, fmt.Errorf("decl_id %d overflows uint32", v)
	}
	return uint32(v), nil
}

func (s *Server) callGetModule(ctx context.Context, argsRaw []byte) callToolResult {
	var args struct {
		Module string `json:"module"`
	}
	if err := json.Unmarshal(argsRaw, &args); err != nil {
		return toolError(fmt.Sprintf("invalid frontier_math_get_module arguments: %v", err))
	}
	name := strings.TrimSpace(args.Module)
	if name == "" {
		return toolError("module is required")
	}
	var (
		res     searchdb.ModuleResult
		usedEng *searchdb.Engine
	)
	if err := s.read(ctx, func(eng *searchdb.Engine) error {
		var err error
		res, err = eng.Module(name)
		if err == nil {
			usedEng = eng
		}
		return err
	}); err != nil {
		return toolError(err.Error())
	}
	if len(res.Decls) == 0 {
		return toolError(fmt.Sprintf("module %q not found", name))
	}
	s.setLastListEngine(usedEng)
	return toolJSONWithSnapshot(res, s.snapshotToken(usedEng))
}

func (s *Server) callGetPaper(ctx context.Context, argsRaw []byte) callToolResult {
	var args struct {
		PaperID string `json:"paper_id"`
		Limit   int    `json:"limit"`
	}
	if err := json.Unmarshal(argsRaw, &args); err != nil {
		return toolError(fmt.Sprintf("invalid frontier_math_get_paper arguments: %v", err))
	}
	id := strings.TrimSpace(args.PaperID)
	if id == "" {
		return toolError("paper_id is required")
	}
	var (
		res     *searchdb.PaperDetailResult
		usedEng *searchdb.Engine
	)
	if err := s.read(ctx, func(eng *searchdb.Engine) error {
		var err error
		res, err = eng.PaperDetail(id, args.Limit)
		if err == nil {
			usedEng = eng
		}
		return err
	}); err != nil {
		return toolError(err.Error())
	}
	if len(res.Decls) > 0 {
		s.setLastListEngine(usedEng)
	}
	return toolJSONWithSnapshot(res, s.snapshotToken(usedEng))
}

func (s *Server) callSearchAuthors(ctx context.Context, argsRaw []byte) callToolResult {
	var args struct {
		Q      string `json:"q"`
		Limit  int    `json:"limit"`
		Offset int    `json:"offset"`
	}
	if err := json.Unmarshal(argsRaw, &args); err != nil {
		return toolError(fmt.Sprintf("invalid frontier_math_search_authors arguments: %v", err))
	}
	var res *searchdb.AuthorsDirectoryResult
	if err := s.read(ctx, func(eng *searchdb.Engine) error {
		var err error
		res, err = eng.Authors(args.Q, args.Limit, args.Offset)
		return err
	}); err != nil {
		return toolError(err.Error())
	}
	return toolJSON(res)
}

func (s *Server) callGetAuthor(ctx context.Context, argsRaw []byte) callToolResult {
	var args struct {
		Norm string `json:"norm"`
	}
	if err := json.Unmarshal(argsRaw, &args); err != nil {
		return toolError(fmt.Sprintf("invalid frontier_math_get_author arguments: %v", err))
	}
	norm := strings.TrimSpace(args.Norm)
	if norm == "" {
		return toolError("norm is required")
	}
	var res *searchdb.AuthorDetailResult
	if err := s.read(ctx, func(eng *searchdb.Engine) error {
		var err error
		res, err = eng.AuthorDetail(norm)
		return err
	}); err != nil {
		return toolError(err.Error())
	}
	return toolJSON(res)
}

func (s *Server) callStats(ctx context.Context, argsRaw []byte) callToolResult {
	var args map[string]any
	if err := json.Unmarshal(argsRaw, &args); err != nil {
		return toolError(fmt.Sprintf("invalid frontier_math_stats arguments: %v", err))
	}
	var res searchdb.StatsResult
	if err := s.read(ctx, func(eng *searchdb.Engine) error {
		res = eng.Stats()
		return nil
	}); err != nil {
		return toolError(err.Error())
	}
	return toolJSON(res)
}

func toolDefinitions() []toolDefinition {
	return []toolDefinition{
		{
			Name:        "frontier_math_search",
			Description: "Search indexed Lean 4 declarations, theorems, definitions, and manuscripts across frontier AI lab formal-math repositories with optional lab/repo/area/subarea/kind/correction filters and hybrid semantic ranking.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"q":                map[string]any{"type": "string", "description": "Search query string (Lean identifiers, math terms, arXiv/DOI/OEIS IDs)."},
					"lab":              map[string]any{"type": "string", "description": "Filter by source lab (e.g. 'Google DeepMind', 'Anthropic', 'OpenAI')."},
					"repo":             map[string]any{"type": "string", "description": "Filter by repository slug (e.g. 'google-deepmind/formal-papers')."},
					"area":             map[string]any{"type": "string", "description": "Filter by top-level mathematical area."},
					"subarea":          map[string]any{"type": "string", "description": "Filter by canonical subarea (requires area)."},
					"kind":             map[string]any{"type": "string", "description": "Filter by declaration kind (theorem, lemma, def, structure, manuscript, etc.)."},
					"mega_only":        map[string]any{"type": "boolean", "description": "Restrict to landmark megatheorems."},
					"carriers_only":    map[string]any{"type": "boolean", "description": "Restrict to carrier declarations (structure/class/inductive)."},
					"corrections_only": map[string]any{"type": "boolean", "description": "Restrict to records with Lean formalization corrections/discrepancies."},
					"semantic":         map[string]any{"type": "boolean", "description": "Enable Potion-8M hybrid/semantic vector ranking."},
					"sort":             map[string]any{"type": "string", "enum": []string{"relevance", "name", "area"}, "description": "Sort mode: relevance, name, or area."},
					"limit":            map[string]any{"type": "integer", "description": "Maximum hits to return (default 25, max 100)."},
					"offset":           map[string]any{"type": "integer", "description": "Pagination offset."},
				},
			},
		},
		{
			Name:        "frontier_math_get_decl",
			Description: "Hydrate a single indexed Lean declaration by its positive uint32 decl_id along with sibling declarations in its module.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"decl_id"},
				"properties": map[string]any{
					"decl_id":     map[string]any{"type": "integer", "minimum": 1, "description": "Positive uint32 declaration ID."},
					"snapshot_id": map[string]any{"type": "string", "description": "Optional snapshot_id returned by frontier_math_search, frontier_math_get_module, or frontier_math_get_paper to reject stale IDs after a snapshot refresh."},
				},
			},
		},
		{
			Name:        "frontier_math_get_module",
			Description: "Fetch all indexed declarations and file metadata for a Lean module name.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"module"},
				"properties": map[string]any{
					"module": map[string]any{"type": "string", "description": "Lean module name (e.g. 'PaperLib.Algebra.Lie.Bialgebra')."},
				},
			},
		},
		{
			Name:        "frontier_math_get_paper",
			Description: "Inspect a cited paper's metadata, prioritized Lean declarations, and intra-paper proof dependency DAG.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"paper_id"},
				"properties": map[string]any{
					"paper_id": map[string]any{"type": "string", "description": "Paper identifier (e.g. 'p_0123456789')."},
					"limit":    map[string]any{"type": "integer", "description": "Maximum declarations to return (default 60, max 120)."},
				},
			},
		},
		{
			Name:        "frontier_math_search_authors",
			Description: "Search the extracted Authors directory sorted by paper count.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"q":      map[string]any{"type": "string", "description": "Optional case-insensitive substring filter over author name or top areas."},
					"limit":  map[string]any{"type": "integer", "description": "Maximum authors to return (default 60, max 250)."},
					"offset": map[string]any{"type": "integer", "description": "Pagination offset."},
				},
			},
		},
		{
			Name:        "frontier_math_get_author",
			Description: "Load an author's full profile, formalized papers, and co-author collaboration graph.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"norm"},
				"properties": map[string]any{
					"norm": map[string]any{"type": "string", "description": "Normalized author name (e.g. 'ikuya kaneko')."},
				},
			},
		},
		{
			Name:        "frontier_math_stats",
			Description: "Return corpus manifest metadata and top-level lab, area, and declaration-kind counts.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
	}
}
