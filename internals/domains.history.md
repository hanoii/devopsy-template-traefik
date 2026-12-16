History, not rules: `internals/domains.md` wins where they differ.

- TLS to the server's own public IP was checked on DigitalOcean.
- Hand-built JSON broke for the whole server on one stray quote in a project's rule, hence only names matching a host name reach the check script.
- A 1033 for both "no connector" and "a record in another account than the tunnel's" was verified: Cloudflare sends no 1014 for a tunnel.
- The wildcard URLs were kept out of search engines because they are a server's own addresses for every environment, staging included, while a site's custom domains are its own choice. A router for `/robots.txt` alone was the first design; adding `X-Robots-Tag` too, for crawlers that ignore robots.txt, needed every response, so it became one entrypoint middleware for both, under one setting.
