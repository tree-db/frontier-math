package objsearch

import (
	"cmp"
	"errors"
	"net/url"
	"slices"
	"strings"
)

// Document is the generic corpus record consumed by Object-Storage Search adapters and indexers.
type Document struct {
	ID      string              `json:"id"`
	Title   string              `json:"title"`
	Kind    string              `json:"kind,omitempty"`
	Summary string              `json:"summary,omitempty"`
	Body    string              `json:"body,omitempty"`
	URL     string              `json:"url,omitempty"`
	Tags    []string            `json:"tags,omitempty"`
	Author  string              `json:"author,omitempty"`
	Source  string              `json:"source,omitempty"`
	Facets  map[string][]string `json:"facets,omitempty"`
	Links   []string            `json:"links,omitempty"`
	Extra   map[string]any      `json:"extra,omitempty"`
}

// Validate checks that required Document fields are present.
func (d Document) Validate() error {
	if strings.TrimSpace(d.ID) == "" {
		return errors.New("document: id is required")
	}
	if strings.TrimSpace(d.Title) == "" {
		return errors.New("document: title is required")
	}
	return nil
}

// SortDocuments orders docs deterministically by ID, Kind, Title, and URL.
func SortDocuments(docs []Document) {
	slices.SortFunc(docs, func(a, b Document) int {
		return cmp.Or(
			cmp.Compare(a.ID, b.ID),
			cmp.Compare(a.Kind, b.Kind),
			cmp.Compare(a.Title, b.Title),
			cmp.Compare(a.URL, b.URL),
		)
	})
}

// Slugify converts s into a lowercase ASCII hyphen-separated slug.
func Slugify(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastDash := true // suppress leading hyphen
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch >= 'A' && ch <= 'Z' {
			ch += 'a' - 'A'
		}
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			b.WriteByte(ch)
			lastDash = false
		} else if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	out := b.String()
	return strings.TrimRight(out, "-")
}

// RenderURL renders tmpl by substituting {id} and {slug} for doc using
// component-aware URL escaping (query escaping in query values, path escaping
// in path segments and fragments). If tmpl is empty, doc.URL is returned
// unchanged.
func RenderURL(tmpl string, doc Document) string {
	if tmpl == "" {
		return doc.URL
	}
	slug := Slugify(doc.ID)
	if slug == "" {
		slug = Slugify(doc.Title)
	}
	if slug == "" {
		slug = doc.ID
	}
	var b strings.Builder
	b.Grow(len(tmpl) + len(doc.ID) + len(slug))
	inQuery := false
	inFragment := false
	for i := 0; i < len(tmpl); {
		switch {
		case strings.HasPrefix(tmpl[i:], "{id}"):
			b.WriteString(escapeURLComponent(doc.ID, inQuery && !inFragment))
			i += len("{id}")
		case strings.HasPrefix(tmpl[i:], "{slug}"):
			b.WriteString(escapeURLComponent(slug, inQuery && !inFragment))
			i += len("{slug}")
		default:
			ch := tmpl[i]
			if ch == '#' {
				inFragment = true
			} else if ch == '?' && !inFragment {
				inQuery = true
			}
			b.WriteByte(ch)
			i++
		}
	}
	return b.String()
}

func escapeURLComponent(val string, isQuery bool) string {
	if isQuery {
		return url.QueryEscape(val)
	}
	return url.PathEscape(val)
}
