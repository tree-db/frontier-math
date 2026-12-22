package objsearch

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	jsonlInitialBufSize = 64 * 1024
	jsonlMaxLineBytes   = 16 * 1024 * 1024
)

// Adapter loads generic Object-Storage Search documents from a corpus source.
type Adapter interface {
	Name() string
	Load(ctx context.Context, src string) ([]Document, error)
}

// JSONLAdapter reads newline-delimited JSON Document records from a file or
// io.Reader, strictly validating each record and sorting the result
// deterministically.
type JSONLAdapter struct {
	URLTemplate string
}

// NewJSONLAdapter constructs a JSONLAdapter with an optional URL template for
// documents that do not already specify a URL.
func NewJSONLAdapter(urlTemplate string) *JSONLAdapter {
	return &JSONLAdapter{URLTemplate: urlTemplate}
}

// Name returns the adapter identifier.
func (a *JSONLAdapter) Name() string {
	return "jsonl"
}

// Load opens src and reads all JSONL documents from it.
func (a *JSONLAdapter) Load(ctx context.Context, src string) ([]Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := os.Open(src)
	if err != nil {
		return nil, fmt.Errorf("jsonl adapter: open %q: %w", src, err)
	}
	defer f.Close()

	docs, err := a.LoadReader(ctx, f)
	if err != nil {
		return nil, fmt.Errorf("jsonl adapter: %s: %w", src, err)
	}
	return docs, nil
}

// LoadReader strictly decodes, validates, renders missing URLs, and
// deterministically sorts JSONL documents from r.
func (a *JSONLAdapter) LoadReader(ctx context.Context, r io.Reader) ([]Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, jsonlInitialBufSize), jsonlMaxLineBytes)

	var docs []Document
	seenIDs := make(map[string]int)
	lineNum := 0

	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		lineNum++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		var doc Document
		dec := json.NewDecoder(bytes.NewBufferString(line))
		dec.DisallowUnknownFields()
		dec.UseNumber()
		if err := dec.Decode(&doc); err != nil {
			return nil, fmt.Errorf("line %d: decode document: %w", lineNum, err)
		}
		if err := ensureEOF(dec); err != nil {
			return nil, fmt.Errorf("line %d: trailing data: %w", lineNum, err)
		}
		if err := doc.Validate(); err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNum, err)
		}
		if prev, dup := seenIDs[doc.ID]; dup {
			return nil, fmt.Errorf("line %d: duplicate document id %q (first seen on line %d)", lineNum, doc.ID, prev)
		}
		seenIDs[doc.ID] = lineNum

		if doc.URL == "" && a.URLTemplate != "" {
			doc.URL = RenderURL(a.URLTemplate, doc)
		}
		docs = append(docs, doc)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan jsonl: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	SortDocuments(docs)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return docs, nil
}
