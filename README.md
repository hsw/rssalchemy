
<p align="center">
<img src="frontend/wizard-vue/src/assets/logo.png" alt="logo" width="300"/>
</p>

---

**RSSAlchemy** is a website-to-rss converter, like RSSHub, RSS-bridge or Rss.app.

## Fork Notice

This repository is a fork of `https://github.com/egor3f/rssalchemy`.

Notable changes in this fork:
- Replaced the embedded Playwright browser with FlareSolverr (https://github.com/FlareSolverr/FlareSolverr) for page rendering and screenshots.
- Updated deployment to include a `flaresolverr` service and related configuration (`FLARESOLVERR_URL`, timeouts, wait).
- Security fixes after the 2026-11-28 audit ([report](docs/security-audit-2026-11-28.md)):
  - cookies are disabled: incoming `Cookie` header is not forwarded, cookie storage is removed (presets that require cookies do not work); the NATS KV bucket `cookie_manager_store` with cookies stored by earlier versions is deleted when the webserver or worker starts;
  - adblock is removed (it was dead code);
  - deploy networks are isolated: `flaresolverr` shares a network only with `worker` and cannot reach `redis`/`nats`; `redis`/`nats` sit in an internal network; `webserver` and `worker` run as nonroot with `cap_drop: ALL` and read-only rootfs (`nats`, `redis` and `flaresolverr` use their images' defaults);
  - NATS and Redis require passwords; new env variables: `MAX_PAGE_SIZE`, `MAX_POSTS`, `NATS_USER`/`NATS_PASSWORD` (must match `NATS_URL`), `REDIS_PASSWORD`; see [deploy/.env.example](deploy/.env.example);
  - API limits: the specs part of a feed URL is at most 16 KB (64 KB after decompression); task and screenshot URLs must be absolute `http(s)` URLs with a host, otherwise 400; a feed has at most `MAX_POSTS` posts (default 200), long titles, descriptions and content are truncated;
  - CSS selectors with `:has()` or `:scope` (except a bare `:scope`, meaning the post element itself) are rejected with 400: the server-side CSS engine cannot match them. The vombat.su preset is affected;
  - worker errors (blocked host, FlareSolverr error, no posts on page, ...) are returned immediately as 502 instead of a 60 s timeout;
  - `REAL_IP_HEADER` / `X-Forwarded-For` are trusted only from loopback, link-local and private addresses, Cloudflare ranges and `TRUSTED_IP_RANGES`. A reverse proxy with a public IP must be added to `TRUSTED_IP_RANGES`, otherwise the header is silently ignored. IPv6 clients are rate-limited per /64.
- Residual risk (SSRF): Chrome inside FlareSolverr still has egress to the host (via docker gateway) and the LAN. Pages, iframes and redirects can hit internal addresses; the Go-side host check covers only the task URL and the final URL, and resolves DNS separately from Chrome (DNS rebinding). Filter egress of the `browser` network (iptables `DOCKER-USER` or an egress proxy) if this matters for you.

### Upgrading an existing deployment

`deploy/.env` is no longer tracked by git, so `git pull` deletes an unmodified copy (or refuses to pull when it has local edits).

```bash
cd rssalchemy
cp deploy/.env /tmp/rssalchemy.env       # back up before pulling
git checkout -- deploy/.env 2>/dev/null  # drop local edits so the pull can proceed
git pull
cp /tmp/rssalchemy.env deploy/.env       # restore
```

Then edit `deploy/.env` (compare with [deploy/.env.example](deploy/.env.example)):
- add `NATS_USER`, `NATS_PASSWORD` and `REDIS_PASSWORD` (alphanumeric, e.g. `openssl rand -hex 24`);
- put the NATS credentials into `NATS_URL`: `nats://<NATS_USER>:<NATS_PASSWORD>@nats:4222`;
- port 8191 (FlareSolverr) is no longer published.

Recreate the containers: `cd deploy && docker compose up -d --build --force-recreate`. On first start the webserver/worker delete the old `cookie_manager_store` KV bucket (log line `deleted legacy cookie store kv bucket cookie_manager_store`).

---

Here are main features:

- Convert arbitrary website to RSS feed using CSS selectors
- Dynamic websites are supported using headless chrome (FlareSolverr in this fork, playwright upstream)
- ~~Cookies[^1] (supports scraping private feeds, eg youtube subscriptions)~~ disabled in this fork
- Proxy
- Results caching
- ~~Adblock (primarily for loading speedup)~~ removed in this fork
- Screenshots (primarily for debugging)
- [Presets](presets) for sharing configurations
- Stateless (all task parameters are encoded into url, no database needed)
- Distruibuted by design (deploy as many workers as you need)
- Self-hosted; easy to deploy; docker-compose provided
- Relatively small codebase, written in go + typescript
- Security and reliability:
  - Rate-limit by source client IP
  - Rate-limit by target domain (to prevent 429 if many tasks target the same site)
  - Block service workers
  - Prevent WebRTC leak if using proxy
  - Block localhost and private IPs (including proxy server's internal services)
  - Chrome runs inside the FlareSolverr container (its own image defaults); webserver and worker containers are unprivileged

[^1]: Upstream only: cookies require support from your RSS reader/aggregator, NATS KV stores them permanently.

| feature/program      | RSS Alchemy               | RSS Hub                      | RSS-Bridge              | RSS.app       |
|----------------------|---------------------------|------------------------------|-------------------------|---------------|
| Custom websites      | ✅ (using CSS selectors)   | ❌ (only hardcoded site list) | ✅ (using CSS selectors) | ✅             |
| Render dynamic sites | ✅ (using headless chrome) | ❌                            | ❌                       | ✅             |
| Hosting              | Self-hosting              | Self-hosting                 | Self-hosting            | Only cloud    |
| Price                | Free and open-source      | Free and open-source         | Free and open-source    | Paid ($8/mon) |


## Demo instance

[rssalchemy.efprojects.com](https://rssalchemy.efprojects.com)


## Deployment

```bash
git clone https://github.com/hsw/rssalchemy  # this fork; upstream has no .env.example and none of the fixes
cd rssalchemy/deploy
cp .env.example .env  # set NATS and Redis passwords (alphanumeric), put NATS creds into NATS_URL
docker compose up -d
```

Then open your browser targeting to port 8080.

For SSL, authentication, domains, etc. - use Caddy or Nginx (no specific configuration required). Personally I recommend Caddy, if you haven't used it before - give it a try :)


### Configuration

Configuration is done using environment variables

You can see all available options in [config.go file](internal/config/config.go) (struct Config)

Docker-compose deployment uses `deploy/.env` (not committed), copy it from [deploy/.env.example](deploy/.env.example)


### Scaling

Each worker can process 1 page at a time, so to scale you should run multiple worker instances. This is done using replicas parameter in worker section in [docker-compose.yml file](deploy/docker-compose.yml)


### Troubleshooting FAQ

**Q: My RSS software shows timeout error, but rssalchemy logs are ok** <br/>
A: Increase timeout. For miniflux it's HTTP_CLIENT_TIMEOUT, for other clients - read their documentation <br/>


## Development

You need 
- Go 1.26+ (most of application)
- Node.js 24 (frontend)
- Nats (with jetstream)
- Redis

Instaling dependencies example for MacOS:

```bash
brew install go
brew install node@24
brew install redis
brew install nats-server  # Don't use brew services to manage nats because it lacks config support
go mod download
cd frontend/wizard-vue && npm install
nats -js
```

Also this repository contains some useful git hooks. To enable them, use:
```bash
git config --local core.hooksPath .githooks/
```
