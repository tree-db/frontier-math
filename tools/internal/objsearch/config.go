package objsearch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
)

// SearchConfig defines the metadata, navigation tabs, and facet schema for an
// Object-Storage Search instance.
type SearchConfig struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description,omitempty"`
	SiteURL     string     `json:"site_url,omitempty"`
	RepoURL     string     `json:"repo_url,omitempty"`
	URLTemplate string     `json:"url_template,omitempty"`
	ManifestURL string     `json:"manifest_url,omitempty"`
	Facets      []FacetDef `json:"facets,omitempty"`
	Tabs        []TabDef   `json:"tabs,omitempty"`
}

// FacetDef describes a filterable facet exposed by an Object-Storage Search instance.
type FacetDef struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Multi       bool   `json:"multi,omitempty"`
}

// TabDef describes a top-level view or navigation tab in an Object-Storage Search UI.
type TabDef struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind,omitempty"`
	Path  string `json:"path,omitempty"`
}

// LoadConfig reads, strictly decodes, and validates a SearchConfig JSON file.
func LoadConfig(path string) (SearchConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return SearchConfig{}, fmt.Errorf("read search config %q: %w", path, err)
	}
	cfg, err := ParseConfig(data)
	if err != nil {
		return SearchConfig{}, fmt.Errorf("parse search config %q: %w", path, err)
	}
	return cfg, nil
}

// ParseConfig strictly decodes JSON bytes into a SearchConfig and validates it.
// Unknown fields and trailing non-whitespace tokens are rejected.
func ParseConfig(data []byte) (SearchConfig, error) {
	var cfg SearchConfig
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return SearchConfig{}, fmt.Errorf("decode search config: %w", err)
	}
	if err := ensureEOF(dec); err != nil {
		return SearchConfig{}, fmt.Errorf("trailing data in search config: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return SearchConfig{}, err
	}
	return cfg, nil
}

// Validate checks that required config fields, URLs, URL templates, facets, and
// tabs are well-formed.
func (c SearchConfig) Validate() error {
	if err := validateIdentifier(c.ID, "id"); err != nil {
		return err
	}
	if strings.TrimSpace(c.Name) == "" {
		return errors.New("search config: name is required")
	}
	if err := validateOptionalHTTPURL(c.SiteURL, "site_url"); err != nil {
		return err
	}
	if err := validateOptionalHTTPURL(c.RepoURL, "repo_url"); err != nil {
		return err
	}
	if err := validateOptionalHTTPURL(c.ManifestURL, "manifest_url"); err != nil {
		return err
	}
	if err := validateURLTemplate(c.URLTemplate); err != nil {
		return err
	}

	facetIDs := make(map[string]struct{}, len(c.Facets))
	for i, f := range c.Facets {
		if err := validateIdentifier(f.ID, fmt.Sprintf("facets[%d].id", i)); err != nil {
			return err
		}
		if strings.TrimSpace(f.Label) == "" {
			return fmt.Errorf("search config: facets[%d].label is required", i)
		}
		if _, dup := facetIDs[f.ID]; dup {
			return fmt.Errorf("search config: duplicate facet id %q", f.ID)
		}
		facetIDs[f.ID] = struct{}{}
	}

	tabIDs := make(map[string]struct{}, len(c.Tabs))
	for i, t := range c.Tabs {
		if err := validateIdentifier(t.ID, fmt.Sprintf("tabs[%d].id", i)); err != nil {
			return err
		}
		if strings.TrimSpace(t.Label) == "" {
			return fmt.Errorf("search config: tabs[%d].label is required", i)
		}
		if _, dup := tabIDs[t.ID]; dup {
			return fmt.Errorf("search config: duplicate tab id %q", t.ID)
		}
		tabIDs[t.ID] = struct{}{}
	}

	return nil
}

func validateIdentifier(val, field string) error {
	if val == "" {
		return fmt.Errorf("search config: %s is required", field)
	}
	for i := 0; i < len(val); i++ {
		ch := val[i]
		isLower := ch >= 'a' && ch <= 'z'
		isDigit := ch >= '0' && ch <= '9'
		isSep := ch == '-' || ch == '_' || ch == '.'
		if i == 0 && !(isLower || isDigit) {
			return fmt.Errorf("search config: %s %q must start with lowercase letter or digit", field, val)
		}
		if !(isLower || isDigit || isSep) {
			return fmt.Errorf("search config: %s %q contains invalid character %q", field, val, ch)
		}
	}
	return nil
}

func validateOptionalHTTPURL(raw, field string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("search config: invalid %s %q: %w", field, raw, err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("search config: %s %q must be an absolute http(s) URL", field, raw)
	}
	return nil
}

func validateURLTemplate(tmpl string) error {
	if tmpl == "" {
		return nil
	}
	if strings.TrimSpace(tmpl) != tmpl || strings.ContainsAny(tmpl, " \t\r\n") {
		return fmt.Errorf("search config: url_template %q must not contain whitespace", tmpl)
	}
	// Validate placeholders strictly so typos fail closed.
	rest := tmpl
	hasPlaceholder := false
	for {
		start := strings.IndexByte(rest, '{')
		if start < 0 {
			if strings.ContainsRune(rest, '}') {
				return fmt.Errorf("search config: url_template %q has unmatched '}'", tmpl)
			}
			break
		}
		if strings.ContainsRune(rest[:start], '}') {
			return fmt.Errorf("search config: url_template %q has unmatched '}'", tmpl)
		}
		end := strings.IndexByte(rest[start:], '}')
		if end < 0 {
			return fmt.Errorf("search config: url_template %q has unclosed placeholder", tmpl)
		}
		token := rest[start : start+end+1]
		if token != "{id}" && token != "{slug}" {
			return fmt.Errorf("search config: url_template %q has unsupported placeholder %q", tmpl, token)
		}
		hasPlaceholder = true
		rest = rest[start+end+1:]
	}
	if !hasPlaceholder {
		return fmt.Errorf("search config: url_template %q must contain {id} or {slug}", tmpl)
	}
	sample := strings.NewReplacer("{id}", "sample", "{slug}", "sample").Replace(tmpl)
	if strings.HasPrefix(sample, "/") && !strings.HasPrefix(sample, "//") {
		return nil
	}
	if idx := strings.Index(tmpl, "://"); idx >= 0 {
		authority := tmpl[idx+3:]
		if cut := strings.IndexAny(authority, "/?#"); cut >= 0 {
			authority = authority[:cut]
		}
		if strings.ContainsAny(authority, "{}") {
			return fmt.Errorf("search config: url_template %q must not contain placeholders in authority component", tmpl)
		}
	}
	if err := validateOptionalHTTPURL(sample, "url_template"); err != nil {
		return fmt.Errorf("search config: url_template %q must be an absolute http(s) URL or root-relative path", tmpl)
	}
	return nil
}

func ensureEOF(dec *json.Decoder) error {
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("unexpected trailing JSON token")
		}
		return err
	}
	return nil
}
