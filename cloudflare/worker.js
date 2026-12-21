import release from "./remote_http.mjs";

import legacy from "./legacy.mjs";

const origin = "https://tree-db.github.io/frontier-math";
const pages = {
  PUBLIC_PREFIX: "/release",
  ORIGIN_PREFIX: origin + "/release",
};

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (url.pathname === "/release" || url.pathname.startsWith("/release/")) {
      // Only the pinned legacy revision belongs to this mapping. Leave
      // unversioned requests and other revisions on their original origin.
      const pinned = legacy[url.pathname];
      const alias = pinned && url.searchParams.get("v") === pinned.split("/")[4].slice(0, 12)
        ? pinned : null;
      const mount = "/release/v1";
      if (env?.SNAPSHOTS && (alias || url.pathname.startsWith(mount + "/"))) {
        const config = { PUBLIC_PREFIX: mount, SNAPSHOTS: env.SNAPSHOTS };
        if (alias) {
          url.pathname = mount + alias.slice("/release".length);
          return release.fetch(new Request(url, request), config);
        }
        return release.fetch(request, config);
      }
      return release.fetch(request, pages);
    }
    if (!["GET", "HEAD"].includes(request.method)) {
      return new Response(null, {
        status: 405,
        headers: { Allow: "GET, HEAD" },
      });
    }
    if (env?.ASSETS) {
      return env.ASSETS.fetch(request);
    }
    const response = await fetch(origin + url.pathname + url.search, {
      method: request.method,
      redirect: "manual",
      cache: "no-store",
    });
    const headers = new Headers(response.headers);
    headers.set("Cache-Control", response.ok ? "no-cache" : "no-store");
    headers.set("Access-Control-Allow-Origin", "*");
    return new Response(response.body, { status: response.status, headers });
  },
};
