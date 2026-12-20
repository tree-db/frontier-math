//go:build js && wasm

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path"
	"syscall/js"
	"time"

	"github.com/snissn/frontier-math/tools/internal/searchdb"
	"treedb.dev/readonly"
	"treedb.dev/readonly/remote"
)

// Report the time to HTTP 206 headers without consuming the SDK's streaming body.
type observedFetch struct{ remote.FetchTransport }

func (t observedFetch) RoundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	resp, err := t.FetchTransport.RoundTrip(req)
	if err == nil && resp.StatusCode == http.StatusPartialContent {
		var first, last int64
		if n, _ := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/", &first, &last); n == 2 && first >= 0 && last >= first {
			js.Global().Call("snapshotRange", path.Base(req.URL.Path), first, last-first+1, time.Since(start).Seconds()*1000)
		}
	}
	return resp, err
}

type request struct {
	args  js.Value
	reply js.Value
}

func main() {
	queue := make(chan request, 1)
	handler := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) != 2 || args[1].Type() != js.TypeFunction {
			return false
		}
		select {
		case queue <- request{args[0], args[1]}:
			return true
		default:
			return false
		}
	})
	defer handler.Release()

	js.Global().Set("treedbRequest", handler)
	js.Global().Call("treedbReady")

	var app atlas
	for req := range queue {
		result, err := app.run(req.args)
		if err != nil {
			req.reply.Invoke(jsError(err), js.Null())
		} else {
			req.reply.Invoke(js.Null(), result)
		}
	}
}

func jsError(err error) js.Value {
	obj := js.Global().Get("Object").New()
	obj.Set("error", err.Error())
	return obj
}

func jsJSON(v any) (js.Value, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return js.Null(), err
	}
	return js.Global().Get("JSON").Call("parse", string(b)), nil
}

func stringField(a js.Value, key, def string) string {
	v := a.Get(key)
	if v.Type() == js.TypeString {
		return v.String()
	}
	return def
}

func boolField(a js.Value, key string) bool {
	v := a.Get(key)
	if v.Type() == js.TypeBoolean {
		return v.Bool()
	}
	return false
}

func intField(a js.Value, key string, def int) int {
	v := a.Get(key)
	if v.Type() == js.TypeNumber {
		return v.Int()
	}
	return def
}

func uint64Field(a js.Value, key string) uint64 {
	v := a.Get(key)
	if v.Type() == js.TypeNumber {
		f := v.Float()
		if f > 0 {
			return uint64(f)
		}
	}
	return 0
}

func positiveUint32Field(a js.Value, key string) (uint32, bool) {
	v := a.Get(key)
	if v.Type() != js.TypeNumber {
		return 0, false
	}
	f := v.Float()
	if math.IsNaN(f) || math.IsInf(f, 0) || f < 1 || f > float64(math.MaxUint32) || math.Trunc(f) != f {
		return 0, false
	}
	return uint32(f), true
}

// The worker serializes UI requests. TreeDB owns every database and reader.
// Keep search caches only while the pinned generation is unchanged.
type atlas struct {
	session *remote.Session
	db      *readonly.DB
	engine  *searchdb.Engine
}

func (a *atlas) query(ctx context.Context, req js.Value) (js.Value, error) {
	var result js.Value
	err := a.session.Read(ctx, func(db *readonly.DB) error {
		if db != a.db {
			engine, err := searchdb.NewEngine(db)
			if err != nil {
				return err
			}
			a.engine, a.db = engine, db
		}
		if req.Get("op").String() == "hydrate" {
			return nil
		}
		var err error
		result, err = dispatch(a.engine, req)
		return err
	})
	return result, err
}

func (a *atlas) run(req js.Value) (js.Value, error) {
	ctx := context.Background()
	op := req.Get("op").String()
	null := js.Null()
	if op == "hydrate" {
		if a.session == nil {
			s, err := remote.OpenSession(ctx, remote.Options{
				ManifestURL: req.Get("manifestUrl").String(), CacheDir: "/cache",
				Transport: observedFetch{remote.FetchTransport{OnBytes: func(n int) { js.Global().Call("snapshotProgress", n) }}},
			})
			if err != nil {
				return null, err
			}
			a.session = s
		} else if err := a.session.Refresh(ctx); err != nil {
			return null, err
		}
		if _, err := a.query(ctx, req); err != nil {
			return null, err
		}
		pin, err := a.session.Pin()
		if err != nil {
			return null, err
		}
		defer pin.Release()
		return jsJSON(map[string]any{"manifest": a.engine.Manifest(), "cached": pin.Handle.MetadataCached, "mode": "lazy-range", "metadata": pin.Handle.MetadataBytes, "snapshot": pin.SnapshotID})
	}
	if op == "wipeCache" {
		// The worker owns this mount exclusively. Drop every generation, even
		// when the first OpenSession failed before assigning a session.
		if a.session != nil {
			err := a.session.Close()
			*a = atlas{}
			if err != nil {
				return null, err
			}
		}
		return null, os.RemoveAll("/cache")
	}
	if a.session == nil {
		return null, errors.New("TreeDB is not open")
	}
	switch op {
	case "close":
		err := a.session.Close()
		*a = atlas{}
		return null, err
	case "clearCache":
		return null, a.session.Clear(ctx)
	case "cacheStatus", "evictSegment", "evictColdest", "clearValueLogCache":
		pin, err := a.session.Pin()
		if err != nil {
			return null, err
		}
		defer pin.Release()
		h := pin.Handle
		switch op {
		case "evictSegment":
			return null, h.EvictSegment(stringField(req, "path", ""))
		case "evictColdest":
			return null, h.EvictOldest(req.Get("fraction").Float())
		case "clearValueLogCache":
			return null, h.EvictOldest(1)
		}
		inventory, err := h.CacheInventory()
		if err != nil {
			return null, err
		}
		return jsJSON(map[string]any{"inventory": inventory, "stats": h.Stats(), "metadata": h.MetadataBytes})
	}
	prev := a.db
	before := a.session.Stats()
	out, err := a.query(ctx, req)
	if err != nil {
		return null, err
	}
	if prev != a.db {
		before = remote.SessionStats{}
		manifest, err := jsJSON(a.engine.Manifest())
		if err != nil {
			return null, err
		}
		js.Global().Call("snapshotChanged", manifest)
	}
	after := a.session.Stats()
	if out.Type() == js.TypeObject && !out.IsNull() && !js.Global().Get("Array").Call("isArray", out).Bool() {
		out.Set("rangeTelemetry", map[string]any{
			"hits":   after.RAMHits + after.DiskHits - before.RAMHits - before.DiskHits,
			"misses": after.RangeCalls - before.RangeCalls, "netBytes": after.OriginBytesRead - before.OriginBytesRead})
	}
	return out, nil
}

func dispatch(eng *searchdb.Engine, a js.Value) (js.Value, error) {
	null := js.Null()
	op := a.Get("op").String()
	switch op {
	case "stats":
		out, err := jsJSON(eng.Stats())
		return out, err

	case "search":
		q := searchdb.SearchQuery{
			Q:               stringField(a, "q", ""),
			Lab:             stringField(a, "lab", ""),
			Repo:            stringField(a, "repo", ""),
			Area:            stringField(a, "area", ""),
			Subarea:         stringField(a, "subarea", ""),
			Kind:            stringField(a, "kind", ""),
			MegaOnly:        boolField(a, "megaOnly"),
			CarriersOnly:    boolField(a, "carriersOnly"),
			CorrectionsOnly: boolField(a, "correctionsOnly"),
			Semantic:        boolField(a, "semantic"),
			Sort:            stringField(a, "sort", "relevance"),
			Limit:           intField(a, "limit", searchdb.DefaultSearchLimit),
			Offset:          intField(a, "offset", 0),
		}
		res, err := eng.Search(q)
		if err != nil {
			return null, err
		}
		out, err := jsJSON(res)
		return out, err

	case "module":
		mod := stringField(a, "module", "")
		if mod == "" {
			return null, errors.New("module parameter is required")
		}
		res, err := eng.Module(mod)
		if err != nil {
			return null, err
		}
		out, err := jsJSON(res)
		return out, err

	case "atlas":
		res, err := eng.Atlas()
		if err != nil {
			return null, err
		}
		out, err := jsJSON(res)
		return out, err

	case "areaDetail":
		area := stringField(a, "area", "")
		if area == "" {
			return null, errors.New("area parameter is required")
		}
		subarea := stringField(a, "subarea", "")
		res, err := eng.AreaDetail(area, subarea)
		if err != nil {
			return null, err
		}
		out, err := jsJSON(res)
		return out, err

	case "paper":
		id := stringField(a, "id", "")
		if id == "" {
			return null, errors.New("id parameter is required")
		}
		limit := intField(a, "limit", 60)
		res, err := eng.PaperDetail(id, limit)
		if err != nil {
			return null, err
		}
		out, err := jsJSON(res)
		return out, err

	case "decl":
		declID, ok := positiveUint32Field(a, "declId")
		if !ok {
			return null, errors.New("declId parameter must be a positive uint32")
		}
		res, err := eng.DeclDetail(declID)
		if err != nil {
			return null, err
		}
		out, err := jsJSON(res)
		return out, err

	case "authors":
		q := stringField(a, "q", "")
		limit := intField(a, "limit", 60)
		offset := intField(a, "offset", 0)
		res, err := eng.Authors(q, limit, offset)
		if err != nil {
			return null, err
		}
		out, err := jsJSON(res)
		return out, err

	case "authorDetail":
		norm := stringField(a, "norm", "")
		if norm == "" {
			return null, errors.New("norm parameter is required")
		}
		res, err := eng.AuthorDetail(norm)
		if err != nil {
			return null, err
		}
		out, err := jsJSON(res)
		return out, err

	case "randomMega":
		area := stringField(a, "area", "")
		seed := uint64Field(a, "seed")
		res, err := eng.RandomMega(area, seed)
		if err != nil {
			return null, err
		}
		out, err := jsJSON(res)
		return out, err

	default:
		return null, fmt.Errorf("unknown TreeDB operation %q", op)
	}
}
