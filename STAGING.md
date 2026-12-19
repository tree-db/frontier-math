# Atlas snapshot staging

This branch has no deployment job. Keep it local until the TreeDB release
owner qualifies a version. Pin that version in tools/go.mod, regenerate
go.sum, and run with GOWORK=off. Build the CLI, the worker and the edge
adapter from the same module. Run cloudflare/stage.sh before bundling.
Do not hand-edit the generated remote_http.mjs.

Build-index stages the site and an offline CLI pack. Its release directory
contains a canonical TreeDB export. frontier.json carries domain statistics
for scripts/render_skill_md.py. Deploy-web builds only app assets unless
given a specific trusted index workflow run ID. It then checks the archived
export and renders the skill using the accompanying domain manifest.
Neither workflow writes a rolling release or changes Pages. The browser
uses the release manifest directly. The previous experimental ?pack= URL
override is retired. Use the CLI --pack option for an offline archive.

## Rehearsal

Use Python 3.11 or later. A and B are unpacked canonical release directories
from two independently checked artifacts. Budget only the bytes left after
app assets, old URLs and operational headroom. Use new output paths.

```sh
python3 scripts/stage_retained.py B A forward/release --budget "$REMAINING"
python3 scripts/stage_retained.py A B rollback/release --budget "$REMAINING"
```

Both artifacts keep both generations. Include any other retained snapshots
as additional arguments before the output directory. Preserve each matching
app, domain manifest and rendered skill. Verify total site sizes separately.
Use the staged site as DIST for the browser test and check native CLI and MCP
algebra results against the same data. To replay the interrupted-read test,
install Playwright, build the TreeDB remote_snapshot example as SITE and
export a second fixture with the same 4096-byte key value and a second key
before closing the writer. Run `node scripts/test_retained.mjs "$SITE" "$B"`.

## Compatibility and promotion hold

Preserve the original manifest, metadata gzip, checksum file and all legacy
segments. For a custom-host alias rehearsal, run
`python3 scripts/legacy_routes.py LEGACY forward/release > routes.tmp`.
Only after success, copy that file to cloudflare/legacy.mjs in a disposable
Worker bundle and repeat the edge tests. Verify the same aliases against
rollback. Each route is pinned to the legacy bytes. Never regenerate aliases
from the new active manifest. This covers the custom hostname only. Check
direct Pages URL retention separately. Test with old app assets before any
cutover, including a reload, a cached 404 and a manifest refresh.

Promotion stays disabled until a real pair fits, all public URLs and hashes
verify, and atomic artifact replacement and rollback are proven on the
target origin. Only a future serialized build-index promotion job may
change the live pointer. Preserve the previous artifact and deployment ID.
If reads diverge, restore the verified rollback artifact with both sets
of objects and the corresponding app. Recheck both old and new readers
before considering removal of any object.
