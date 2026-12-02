# Serve Roost behind an existing web server

If a web server already serves `/` and other paths such as `/store`, you can
serve Roost on the same origin under `/roost/`. Run Roost on a separate loopback
port and have the web server forward only `/roost/…`, stripping `/roost` before
forwarding. For example, `https://docs.example.com/roost/mcp` reaches Roost as
`http://127.0.0.1:8484/mcp`. Roost does not need a base-path setting.

## 1. Run Roost on loopback

Follow the [quick start](../README.md#quick-start) to install Roost, configure
your collections, and create a collection-scoped token. In `roost.toml`
(`/etc/roost/roost.toml` for package installs), use the default listener:

```toml
[server]
listen = "127.0.0.1:8484"
```

Start Roost with `roost serve`, or follow the [Linux service guide](services.md)
to run it at boot. If the port is already in use, pick an unused loopback port
and update your proxy rule to match.

Use HTTPS on the existing web server so bearer tokens and documents aren't
sent in cleartext. If clients connect by IP address, they need a trusted
certificate valid for that IP; otherwise use a hostname covered by the
certificate. Leave Roost's TLS settings unset and `allow_plaintext` off. HTTP
between the proxy and Roost works on loopback without that override. These
examples assume the proxy and Roost share the same loopback interface; separate
containers typically do not.

## 2. Add one route to the existing HTTPS site

Keep the site's existing `/` and `/store` rules. Forward request methods,
bodies, query strings, the `Authorization` header, and MCP headers to Roost.
If your site overrides or strips `Authorization`, make an exception for this
route so Roost can verify its own bearer token.

### Nginx

Add this inside the existing HTTPS `server` block, alongside the other
`location` blocks:

```nginx
location ^~ /roost/ {
    proxy_pass http://127.0.0.1:8484/;
}
```

The trailing slash in [`proxy_pass`](https://nginx.org/en/docs/http/ngx_http_proxy_module.html#proxy_pass)
replaces the matched `/roost/` prefix with `/`. Nginx normally redirects the
bare `/roost` path to `/roost/`. Run `sudo nginx -t` before reloading Nginx.

### Apache HTTP Server

Enable `mod_proxy` and `mod_proxy_http` if they aren't already loaded. Add
these directives to the existing HTTPS virtual host. Put the specific
`ProxyPass` before any catch-all `ProxyPass` for `/` in that virtual host:

```apache
ProxyPass        "/roost/" "http://127.0.0.1:8484/"
ProxyPassReverse "/roost/" "http://127.0.0.1:8484/"
```

Keep the trailing slash on both sides of [`ProxyPass`](https://httpd.apache.org/docs/2.4/mod/mod_proxy.html#proxypass).
Run `sudo apachectl configtest` before reloading Apache.

### Caddy

Add this inside the existing site block, alongside any existing `handle`
blocks. Keep any fallback handler for the rest of the site:

```caddyfile
handle_path /roost/* {
    reverse_proxy 127.0.0.1:8484
}
```

[`handle_path`](https://caddyserver.com/docs/caddyfile/directives/handle_path)
strips `/roost` before proxying. If your site uses a `route` block to control
ordering, put this handler before the fallback inside that block. Run
`caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile` with your
actual Caddyfile path before reloading Caddy.

## 3. Verify the routes and connect clients

Run the loopback check on the host running Roost. Set `ORIGIN` to the existing
HTTPS origin without a trailing slash, and set `ROOST_TOKEN` to your token
before running the authenticated check:

```sh
ORIGIN=https://docs.example.com
curl -i http://127.0.0.1:8484/healthz
curl -i "$ORIGIN/roost/healthz"
curl -i "$ORIGIN/roost/v1/collections"
curl -i -H "Authorization: Bearer $ROOST_TOKEN" "$ORIGIN/roost/v1/collections"
```

Both health checks should return `200` and `ok`. The collections request should
return `401` without a token and `200` with a valid token. If the local health
check works but the prefixed one returns `404`, check that the proxy matches
`/roost/` and strips the prefix. Compare the existing routes before and after
the proxy change:

```sh
curl -i "$ORIGIN/"
curl -i "$ORIGIN/store"
```

| Client | URL |
|---|---|
| MCP over HTTP | `https://docs.example.com/roost/mcp` |
| REST search | `POST https://docs.example.com/roost/v1/search` |
| OpenAPI document | `https://docs.example.com/roost/openapi.json` |

Use the exact MCP URL (no trailing slash) with `Authorization: Bearer …`, and
try listing collections in your MCP client. For OpenAPI clients, set the server
URL to `https://docs.example.com/roost`; the spec lists `/v1/...` without the
proxy prefix. There is no browser UI at `/roost` or `/roost/`.

Roost's audit log records the proxy's address for proxied calls, not the
original client's IP. If you keep proxy logs for client addresses, don't log
bearer tokens or sensitive request bodies.
