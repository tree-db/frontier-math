//go:build !(js && wasm)

package remotestore

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/snissn/frontier-math/tools/internal/searchdb"
	"treedb.dev/readonly"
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

func prepareRemoteOptions(opts OpenOptions) (remote.Options, error) {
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
		return remote.Options{}, err
	}

	return remote.Options{
		ManifestURL: manifestURL,
		CacheDir:    cacheDir,
		Transport: requestClient{&http.Client{
			Transport: opts.Transport,
			Timeout:   60 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}},
	}, nil
}

// OpenEngine opens one pinned generation through the upstream snapshot reader.
// The returned Engine owns the entire handle, including its staging directory.
func OpenEngine(ctx context.Context, opts OpenOptions) (*searchdb.Engine, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ropts, err := prepareRemoteOptions(opts)
	if err != nil {
		return nil, err
	}

	handle, err := remote.Open(ctx, ropts)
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

// SessionReader wraps a long-lived remote.Session and caches a searchdb.Engine
// for the active snapshot generation. When the session swaps to a new
// *readonly.DB (for example after an HTTP 404 triggers a manifest refresh),
// Read rebuilds the Engine without wrapping db in snapshotStore or closing the
// previous Engine; remote.Session exclusively owns and drains *readonly.DB handles.
type SessionReader struct {
	session *remote.Session

	mu       sync.Mutex
	db       *readonly.DB
	engine   *searchdb.Engine
	rebuilds int
}

// OpenSessionReader opens a remote.Session whose ctx governs network reads
// (pass context.Background() or a server-lifetime context, not a single short
// tool-call timeout). Call Close to abort pending staging and close all handles.
func OpenSessionReader(ctx context.Context, opts OpenOptions) (*SessionReader, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ropts, err := prepareRemoteOptions(opts)
	if err != nil {
		return nil, err
	}

	session, err := remote.OpenSession(ctx, ropts)
	if err != nil {
		return nil, err
	}
	sr := &SessionReader{session: session}
	if err := sr.Read(ctx, func(*searchdb.Engine) error { return nil }); err != nil {
		_ = session.Close()
		return nil, err
	}
	return sr, nil
}

// Read executes fn against the searchdb.Engine for the session's active
// snapshot generation. On rangehttp.ErrStale (HTTP 404), remote.Session
// refreshes the manifest once and replays fn against a rebuilt Engine.
// ctx governs waiting on refresh.
func (r *SessionReader) Read(ctx context.Context, fn func(*searchdb.Engine) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	return r.session.Read(ctx, func(db *readonly.DB) error {
		eng, err := r.engineFor(db)
		if err != nil {
			return err
		}
		return fn(eng)
	})
}

func (r *SessionReader) engineFor(db *readonly.DB) (*searchdb.Engine, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if db == r.db && r.engine != nil {
		return r.engine, nil
	}
	eng, err := searchdb.NewEngine(db)
	if err != nil {
		return nil, err
	}
	r.db = db
	r.engine = eng
	r.rebuilds++
	return eng, nil
}

// Close closes the underlying remote.Session and drains all handles.
func (r *SessionReader) Close() error {
	if r == nil || r.session == nil {
		return nil
	}
	return r.session.Close()
}
