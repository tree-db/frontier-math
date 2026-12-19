import release from "./remote_http.mjs";

import legacy from "./legacy.mjs";

const origin = "https://tree-db.github.io/frontier-math";
const config = {
  PUBLIC_PREFIX: "/release",
  ORIGIN_PREFIX: origin + "/release",
};

export default {
  async fetch(request) {
    const url = new URL(request.url);
    if (url.pathname === "/release" || url.pathname.startsWith("/release/")) {
      const alias = legacy[url.pathname];
      if (alias && ["GET", "HEAD"].includes(request.method)) {
        url.pathname = alias;
        return release.fetch(new Request(url, request), config);
      }
      return release.fetch(request, config);
    }
    if (!["GET", "HEAD"].includes(request.method)) {
      return new Response(null, {
        status: 405,
        headers: { Allow: "GET, HEAD" },
      });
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
