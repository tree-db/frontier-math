package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/snissn/frontier-math/tools/internal/mcpserver"
	"github.com/snissn/frontier-math/tools/internal/remotestore"
)

func runMCP(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	remoteURL := fs.String("remote", "", "manifest.json URL for zero-download HTTP Range streaming (defaults to "+remotestore.DefaultManifestURL+" when --db and --pack are unset)")
	dbDir := fs.String("db", "", "path to unpacked TreeDB directory (mutually exclusive with --pack and --remote)")
	packPath := fs.String("pack", "", "path to formal-papers-treedb.tar.gz (mutually exclusive with --db and --remote)")
	cacheDir := fs.String("cache-dir", "", "optional cache directory for --remote metadata and Range blocks")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := checkNoExtraArgs(fs); err != nil {
		return err
	}

	rURL := strings.TrimSpace(*remoteURL)
	if strings.TrimSpace(*dbDir) == "" && strings.TrimSpace(*packPath) == "" && rURL == "" {
		rURL = remotestore.DefaultManifestURL
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var srv *mcpserver.Server
	if rURL != "" {
		if strings.TrimSpace(*dbDir) != "" || strings.TrimSpace(*packPath) != "" {
			return errors.New("specify only one of --db, --pack, or --remote")
		}
		reader, err := remotestore.OpenSessionReader(ctx, remotestore.OpenOptions{
			ManifestURL: rURL,
			CacheDir:    *cacheDir,
		})
		if err != nil {
			return err
		}
		defer func() { _ = reader.Close() }()
		srv = mcpserver.NewWithReader(reader.Read)
	} else {
		eng, cleanup, err := openEngine(ctx, *dbDir, *packPath, "", *cacheDir)
		if err != nil {
			return err
		}
		defer cleanup()
		srv = mcpserver.New(eng)
	}
	if err := srv.Serve(ctx, stdin, stdout); err != nil {
		if errors.Is(err, context.Canceled) && ctx.Err() != nil {
			return nil
		}
		return err
	}
	return nil
}
