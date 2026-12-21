//go:build !(js && wasm)

package remotestore

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/snissn/frontier-math/tools/internal/searchdb"
	"treedb.dev/readonly/remote"
)

// DefaultManifestURL is the currently published Frontier release pointer.
const DefaultManifestURL = "https://math.treedb.dev/release/v1/manifest.json"

type OpenOptions struct {
	ManifestURL string
	CacheDir    string
	Transport   http.RoundTripper
}

// requestClient applies the Frontier CLI request timeout. Redirects must
// return to the snapshot opener, which validates the origin status.
type requestClient struct {
	*http.Client
}

func (c requestClient) RoundTrip(req *http.Request) (*http.Response, error) {
	return c.Do(req)
}

type snapshotStore struct {
	searchdb.ReadStore
	handle *remote.Handle
}

func (s snapshotStore) Close() error {
	return s.handle.Close()
}

// OpenEngine opens one pinned generation through the upstream snapshot reader.
// The returned Engine owns the entire handle, including its staging directory.
func OpenEngine(ctx context.Context, opts OpenOptions) (*searchdb.Engine, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	manifestURL := strings.TrimSpace(opts.ManifestURL)
	if manifestURL == "" {
		manifestURL = DefaultManifestURL
	}
	cacheDir := strings.TrimSpace(opts.CacheDir)
	if cacheDir == "" {
		base, err := os.UserCacheDir()
		if err != nil || base == "" {
			base = os.TempDir()
		}
		cacheDir = filepath.Join(base, "frontier-math-treedb")
	}

	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		return nil, err
	}

	handle, err := remote.Open(ctx, remote.Options{
		ManifestURL: manifestURL,
		CacheDir:    cacheDir,
		Transport: requestClient{&http.Client{
			Transport: opts.Transport,
			Timeout:   60 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}},
	})
	if err != nil {
		return nil, err
	}
	engine, err := searchdb.NewEngine(snapshotStore{ReadStore: handle.DB, handle: handle})
	if err != nil {
		_ = handle.Close()
		return nil, err
	}
	return engine, nil
}
