import release from "./remote_http.mjs";

const mount = "/release/v1";

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (url.pathname === "/release/manifest.json") {
      return new Response(null, {
        status: 301,
        headers: {
          Location: mount + "/manifest.json",
          "Cache-Control": "public, max-age=300",
        },
      });
    }
    if (url.pathname === mount) {
      return new Response(null, {
        status: 301,
        headers: {
          Location: mount + "/",
          "Cache-Control": "public, max-age=300",
        },
      });
    }
    if (url.pathname.startsWith(mount + "/")) {
      return release.fetch(request, { PUBLIC_PREFIX: mount, SNAPSHOTS: env.SNAPSHOTS });
    }
    if (url.pathname === "/release" || url.pathname.startsWith("/release/")) {
      return new Response(null, {
        status: 404,
        headers: { "Cache-Control": "no-store" },
      });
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
    return new Response(null, {
      status: 404,
      headers: { "Cache-Control": "no-store" },
    });
  },
};
