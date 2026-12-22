package objsearch

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var _ Adapter = (*JSONLAdapter)(nil)

func TestParseAndLoadConfig(t *testing.T) {
	raw := `{
		"id": "us-law-index",
		"name": "US Law Index",
		"description": "Searchable federal statutes",
		"site_url": "https://law.treedb.dev",
		"repo_url": "https://github.com/tree-db/lean-us-law-index",
		"url_template": "https://law.treedb.dev/statute/{slug}",
		"manifest_url": "https://law.treedb.dev/manifest.json",
		"facets": [
			{"id": "title", "label": "USC Title", "multi": false},
			{"id": "topic", "label": "Topic", "description": "Subject tag", "multi": true}
		],
		"tabs": [
			{"id": "search", "label": "Search", "kind": "search", "path": "/"},
			{"id": "titles", "label": "Titles", "kind": "browse", "path": "/titles"}
		]
	}`

	cfg, err := ParseConfig([]byte(raw))
	if err != nil {
		t.Fatalf("ParseConfig valid: unexpected error: %v", err)
	}
	if cfg.ID != "us-law-index" || cfg.Name != "US Law Index" {
		t.Fatalf("unexpected identity: %+v", cfg)
	}
	if len(cfg.Facets) != 2 || len(cfg.Tabs) != 2 {
		t.Fatalf("unexpected facets/tabs lengths: %d/%d", len(cfg.Facets), len(cfg.Tabs))
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "search.config.json")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig valid: unexpected error: %v", err)
	}
	if loaded.ID != cfg.ID || loaded.URLTemplate != cfg.URLTemplate {
		t.Fatalf("LoadConfig mismatch: got %+v want %+v", loaded, cfg)
	}
}

func TestParseConfigStrictErrors(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "unknown field",
			raw:  `{"id":"demo","name":"Demo","bogus":true}`,
			want: "unknown field",
		},
		{
			name: "trailing token",
			raw:  `{"id":"demo","name":"Demo"} {"extra":1}`,
			want: "trailing data",
		},
		{
			name: "missing id",
			raw:  `{"name":"Demo"}`,
			want: "id is required",
		},
		{
			name: "invalid id chars",
			raw:  `{"id":"Bad ID","name":"Demo"}`,
			want: "must start with lowercase letter or digit",
		},
		{
			name: "missing name",
			raw:  `{"id":"demo"}`,
			want: "name is required",
		},
		{
			name: "invalid site url",
			raw:  `{"id":"demo","name":"Demo","site_url":"ftp://example.com"}`,
			want: "site_url",
		},
		{
			name: "invalid repo url",
			raw:  `{"id":"demo","name":"Demo","repo_url":"/relative"}`,
			want: "repo_url",
		},
		{
			name: "invalid manifest url",
			raw:  `{"id":"demo","name":"Demo","manifest_url":"not-a-url"}`,
			want: "manifest_url",
		},
		{
			name: "url template missing placeholder",
			raw:  `{"id":"demo","name":"Demo","url_template":"https://example.com/doc"}`,
			want: "{id} or {slug}",
		},
		{
			name: "url template unknown placeholder",
			raw:  `{"id":"demo","name":"Demo","url_template":"https://example.com/{name}"}`,
			want: "unsupported placeholder",
		},
		{
			name: "url template whitespace",
			raw:  `{"id":"demo","name":"Demo","url_template":"https://example.com/{id} bad"}`,
			want: "whitespace",
		},
		{
			name: "url template unclosed brace",
			raw:  `{"id":"demo","name":"Demo","url_template":"https://example.com/{id"}`,
			want: "unclosed placeholder",
		},
		{
			name: "url template unmatched close brace",
			raw:  `{"id":"demo","name":"Demo","url_template":"https://example.com/{id}}"}`,
			want: "unmatched '}'",
		},
		{
			name: "url template unmatched close brace before placeholder",
			raw:  `{"id":"demo","name":"Demo","url_template":"https://example.com/}/{id}"}`,
			want: "unmatched '}'",
		},
		{
			name: "url template network path reference",
			raw:  `{"id":"demo","name":"Demo","url_template":"//evil.example/{id}"}`,
			want: "absolute http(s) URL or root-relative path",
		},
		{
			name: "url template placeholder in hostname",
			raw:  `{"id":"demo","name":"Demo","url_template":"https://{id}.example.com/doc"}`,
			want: "authority component",
		},
		{
			name: "url template placeholder in userinfo",
			raw:  `{"id":"demo","name":"Demo","url_template":"https://{id}@example.com/doc"}`,
			want: "authority component",
		},
		{
			name: "url template placeholder in port",
			raw:  `{"id":"demo","name":"Demo","url_template":"https://example.com:{id}/doc"}`,
			want: "authority component",
		},
		{
			name: "url template slug placeholder in hostname",
			raw:  `{"id":"demo","name":"Demo","url_template":"https://{slug}.example.com/doc"}`,
			want: "authority component",
		},
		{
			name: "duplicate facet id",
			raw:  `{"id":"demo","name":"Demo","facets":[{"id":"kind","label":"Kind"},{"id":"kind","label":"Kind 2"}]}`,
			want: "duplicate facet id",
		},
		{
			name: "missing facet label",
			raw:  `{"id":"demo","name":"Demo","facets":[{"id":"kind","label":"  "}]}`,
			want: "facets[0].label is required",
		},
		{
			name: "duplicate tab id",
			raw:  `{"id":"demo","name":"Demo","tabs":[{"id":"all","label":"All"},{"id":"all","label":"All 2"}]}`,
			want: "duplicate tab id",
		},
		{
			name: "missing tab label",
			raw:  `{"id":"demo","name":"Demo","tabs":[{"id":"all","label":""}]}`,
			want: "tabs[0].label is required",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseConfig([]byte(tc.raw))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %q", tc.want, err.Error())
			}
		})
	}
}

func TestSlugifyAndRenderURL(t *testing.T) {
	if got := Slugify("Title 17 § 107 / Fair Use!"); got != "title-17-107-fair-use" {
		t.Fatalf("Slugify got %q", got)
	}
	if got := Slugify("  ---  "); got != "" {
		t.Fatalf("Slugify empty got %q", got)
	}

	doc := Document{ID: "USC-17-107", Title: "Fair Use", URL: "https://override.example/1"}
	if got := RenderURL("", doc); got != "https://override.example/1" {
		t.Fatalf("RenderURL empty tmpl got %q", got)
	}
	if got := RenderURL("https://law.treedb.dev/doc/{id}", doc); got != "https://law.treedb.dev/doc/USC-17-107" {
		t.Fatalf("RenderURL {id} got %q", got)
	}
	if got := RenderURL("/statute/{slug}", doc); got != "/statute/usc-17-107" {
		t.Fatalf("RenderURL {slug} got %q", got)
	}
	docPunct := Document{ID: "---", Title: "Hello World"}
	if got := RenderURL("/doc/{slug}", docPunct); got != "/doc/hello-world" {
		t.Fatalf("RenderURL fallback slug got %q", got)
	}
	docNonASCII := Document{ID: "§日本語", Title: "日本語"}
	if got := RenderURL("/doc/{slug}", docNonASCII); got != "/doc/%C2%A7%E6%97%A5%E6%9C%AC%E8%AA%9E" {
		t.Fatalf("RenderURL non-ASCII fallback slug got %q, want %q", got, "/doc/%C2%A7%E6%97%A5%E6%9C%AC%E8%AA%9E")
	}

	// Component-aware escaping for reserved URL characters.
	escapeCases := []struct {
		name string
		tmpl string
		id   string
		want string
	}{
		{name: "path hash", tmpl: "/doc/{id}", id: "section#12", want: "/doc/section%2312"},
		{name: "path query char", tmpl: "/doc/{id}", id: "a?b", want: "/doc/a%3Fb"},
		{name: "path space", tmpl: "/doc/{id}", id: "foo bar", want: "/doc/foo%20bar"},
		{name: "path slash", tmpl: "/doc/{id}", id: "us/title-1", want: "/doc/us%2Ftitle-1"},
		{name: "query ampersand and hash", tmpl: "/doc?id={id}", id: "a?b&c#12", want: "/doc?id=a%3Fb%26c%2312"},
		{name: "query space and slash", tmpl: "/doc?id={id}", id: "foo bar/baz", want: "/doc?id=foo+bar%2Fbaz"},
		{name: "path and query combined", tmpl: "/doc/{id}?ref={id}", id: "a/b c&d", want: "/doc/a%2Fb%20c&d?ref=a%2Fb+c%26d"},
		{name: "fragment escaping", tmpl: "/doc#{id}", id: "section 1#2", want: "/doc#section%201%232"},
		{name: "query and fragment slug", tmpl: "/doc?id={id}#{slug}", id: "A&B #1", want: "/doc?id=A%26B+%231#a-b-1"},
	}
	for _, tc := range escapeCases {
		t.Run(tc.name, func(t *testing.T) {
			got := RenderURL(tc.tmpl, Document{ID: tc.id, Title: "Title"})
			if got != tc.want {
				t.Fatalf("RenderURL(%q, %q) = %q, want %q", tc.tmpl, tc.id, got, tc.want)
			}
		})
	}
}

func TestDocumentValidateAndSort(t *testing.T) {
	if err := (Document{ID: "a", Title: "Alpha"}).Validate(); err != nil {
		t.Fatalf("valid doc: %v", err)
	}
	if err := (Document{ID: " ", Title: "Alpha"}).Validate(); err == nil {
		t.Fatal("expected error for blank id")
	}
	if err := (Document{ID: "a", Title: "   "}).Validate(); err == nil {
		t.Fatal("expected error for blank title")
	}

	docs := []Document{
		{ID: "b", Kind: "post", Title: "Bravo"},
		{ID: "a", Kind: "statute", Title: "Alpha 2"},
		{ID: "a", Kind: "note", Title: "Alpha 1"},
		{ID: "a", Kind: "note", Title: "Alpha 1", URL: "/0"},
	}
	SortDocuments(docs)
	if docs[0].ID != "a" || docs[0].Kind != "note" || docs[0].URL != "" {
		t.Fatalf("unexpected docs[0]: %+v", docs[0])
	}
	if docs[1].ID != "a" || docs[1].Kind != "note" || docs[1].URL != "/0" {
		t.Fatalf("unexpected docs[1]: %+v", docs[1])
	}
	if docs[2].ID != "a" || docs[2].Kind != "statute" {
		t.Fatalf("unexpected docs[2]: %+v", docs[2])
	}
	if docs[3].ID != "b" {
		t.Fatalf("unexpected docs[3]: %+v", docs[3])
	}
}

func TestJSONLAdapterLoadDeterministic(t *testing.T) {
	adapter := NewJSONLAdapter("https://example.com/doc/{slug}")
	if adapter.Name() != "jsonl" {
		t.Fatalf("Name() = %q, want jsonl", adapter.Name())
	}

	content := strings.Join([]string{
		`{"id":"DOC-2","title":"Second","kind":"post","tags":["go"],"facets":{"section":["blog"]},"links":["DOC-1"],"extra":{"year":2026}}`,
		``,
		`   `,
		`{"id":"DOC-1","title":"First","kind":"guide","url":"https://custom.example/first","summary":"Intro","author":"alice","source":"fixture"}`,
	}, "\n") + "\n"

	dir := t.TempDir()
	path := filepath.Join(dir, "corpus.jsonl")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write jsonl: %v", err)
	}

	docs, err := adapter.Load(context.Background(), path)
	if err != nil {
		t.Fatalf("Load valid: %v", err)
	}
	if len(docs) != 2 {
		t.Fatalf("got %d docs, want 2", len(docs))
	}
	if docs[0].ID != "DOC-1" || docs[0].URL != "https://custom.example/first" {
		t.Fatalf("unexpected docs[0]: %+v", docs[0])
	}
	if docs[1].ID != "DOC-2" || docs[1].URL != "https://example.com/doc/doc-2" {
		t.Fatalf("unexpected docs[1]: %+v", docs[1])
	}
}

func TestJSONLAdapterPreservesNumericPrecision(t *testing.T) {
	adapter := NewJSONLAdapter("")
	const bigInt = "9007199254740993"
	data := `{"id":"big","title":"Big Integer","extra":{"seq":` + bigInt + `}}` + "\n"

	docs, err := adapter.LoadReader(context.Background(), strings.NewReader(data))
	if err != nil {
		t.Fatalf("LoadReader: %v", err)
	}
	if len(docs) != 1 {
		t.Fatalf("got %d docs, want 1", len(docs))
	}
	num, ok := docs[0].Extra["seq"].(json.Number)
	if !ok {
		t.Fatalf("expected json.Number for extra.seq, got %T (%v)", docs[0].Extra["seq"], docs[0].Extra["seq"])
	}
	if num.String() != bigInt {
		t.Fatalf("extra.seq = %q, want %q", num.String(), bigInt)
	}
	reencoded, err := json.Marshal(docs[0])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(reencoded), `"seq":`+bigInt) {
		t.Fatalf("re-encoded JSON lost precision: %s", reencoded)
	}
}

func TestJSONLAdapterFailClosedErrors(t *testing.T) {
	adapter := NewJSONLAdapter("")

	cases := []struct {
		name string
		data string
		want string
	}{
		{
			name: "invalid json syntax",
			data: "{not-json}\n",
			want: "line 1: decode document",
		},
		{
			name: "unknown field",
			data: `{"id":"1","title":"One","unexpected":123}` + "\n",
			want: "unknown field",
		},
		{
			name: "trailing token",
			data: `{"id":"1","title":"One"} {"id":"2"}` + "\n",
			want: "line 1: trailing data",
		},
		{
			name: "missing id",
			data: `{"title":"No ID"}` + "\n",
			want: "id is required",
		},
		{
			name: "missing title",
			data: `{"id":"1"}` + "\n",
			want: "title is required",
		},
		{
			name: "duplicate id",
			data: "{\"id\":\"1\",\"title\":\"One\"}\n{\"id\":\"1\",\"title\":\"Dup\"}\n",
			want: "duplicate document id",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := adapter.LoadReader(context.Background(), strings.NewReader(tc.data))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %q", tc.want, err.Error())
			}
		})
	}

	// Cancelled context must fail closed.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := adapter.LoadReader(ctx, strings.NewReader(`{"id":"1","title":"One"}`)); err == nil {
		t.Fatal("expected context canceled error")
	}

	// Missing file must fail closed.
	if _, err := adapter.Load(context.Background(), filepath.Join(t.TempDir(), "missing.jsonl")); err == nil {
		t.Fatal("expected error for missing file")
	}
}

type cancelOnEOFReader struct {
	data   []byte
	cancel context.CancelFunc
	sent   bool
}

func (r *cancelOnEOFReader) Read(p []byte) (int, error) {
	if !r.sent && len(r.data) > 0 {
		n := copy(p, r.data)
		r.data = r.data[n:]
		if len(r.data) == 0 {
			r.sent = true
			r.cancel()
			return n, io.EOF
		}
		return n, nil
	}
	r.sent = true
	r.cancel()
	return 0, io.EOF
}

func TestJSONLAdapterCancelOnEOF(t *testing.T) {
	adapter := NewJSONLAdapter("")

	for _, tc := range []struct {
		name string
		data string
	}{
		{name: "empty reader cancels on EOF", data: ""},
		{name: "non-empty reader cancels on EOF", data: `{"id":"1","title":"One"}` + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r := &cancelOnEOFReader{data: []byte(tc.data), cancel: cancel}
			_, err := adapter.LoadReader(ctx, r)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("expected context.Canceled, got %v", err)
			}
		})
	}
}
