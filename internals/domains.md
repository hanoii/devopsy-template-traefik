# Domains

`devopsy domains`: for each host Traefik routes, its DNS, certificate and next step, checked from the server; `domains claims`, the project users' custom domains; the wildcard URLs kept out of search engines. Code: `commands/domains`, `lib/facts` (what Traefik knows about hosts, as JSON), `lib/domains/` (the report's jq filters, `report.jq` and `text.jq`, files so the tests run them alone), `lib/doh` (DNS over HTTPS, shared with `lib/vet`), `plugins-local/.../noindex/`.

- `domains` checks from the server: DNS over HTTPS (`lib/doh`, 1.1.1.1), TLS to the server's own public IP, and a request through what DNS returns, all in the `curl` service.
- `doh_resolver` in `lib/doh` is the one resolver `domains` and `lib/vet` ask and name: a check and its hint must agree on what they ask.
- `domains claims` is `lib/vet --claims`, the vet's own reading of `mnt/claims` and the door's containers (`internals/vet.md`).
- For the outside view it prints the `devopsy --probe` line to run, since a server never drives the operator's devopsy.
- The public IP is `PROXY_PUBLIC_IP`, else 1.1.1.1's `/cdn-cgi/trace`, since behind NAT the default route's address is private.
- A certificate's validity comes from the verified handshake's verbose line.
- Only names that match a host name reach the check script, whose tab-separated lines jq turns into JSON: hosts come from every project's rules, and one stray quote breaks hand-built JSON for the whole server.
- Cloudflare's proxy is recognized by `cf-ray` on the HTTPS answer, else on plain HTTP: its free edge certificate covers one level below the zone only, so a proxied `*.prod1.example.com` fails the handshake at the edge while HTTP answers.
- A host whose routers are on `tunnel` only, `private` aside, is tunneled (`method: tunnel` in `lib/facts`), since a proxy in front of the server uses `private`: no handshake with the server's IP, the request through Cloudflare with its error code read from the body (for example `error code: 1033`), and the connectors from `docker network inspect tunnel`, by their compose health.
- A 1033 means either no connector or a record in another account than the tunnel's, so the next step tells them apart by whether this server's connectors are healthy.
- `domains` warns when `attach` is not running: nothing else says why a new site hangs.
- A held site is checked with `X-Devopsy-Hold: no` (`internals/hold.md`), so a site down reads as down.

## Search engines

- The wildcard URLs' `/robots.txt` and `X-Robots-Tag` come from the `noindex` plugin, an entrypoint middleware `static_env` puts last on `websecure`, `tunnel` and `private` while `PROXY_BASE_DOMAIN` is set and `PROXY_WILDCARD_NOINDEX` is not false: only an entrypoint middleware reaches every site's responses without the site's labels.
- `PROXY_WILDCARD_NOINDEX` covers both the robots.txt and the header, never one alone.
- The plugin sets `X-Robots-Tag` before the app answers, never by wrapping the ResponseWriter (`internals/proxies.md`, Yaegi).
- The `noindex` plugin is loaded at every start, whatever the setting: `mnt/dynamic/noindex.yaml` still names it after the setting is turned off, until `static_env` removes it.
