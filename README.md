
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
  - cookies are disabled: incoming `Cookie` header is not forwarded, cookie storage is a no-op (presets that require cookies do not work);
  - adblock is removed (it was dead code);
  - deploy networks are isolated: `flaresolverr` shares a network only with `worker` and cannot reach `redis`/`nats`; `redis`/`nats` sit in an internal network; containers run as nonroot with `cap_drop: ALL` and read-only rootfs;
  - new env variables: `MAX_PAGE_SIZE`, `MAX_POSTS`, `NATS_USER`/`NATS_PASSWORD` (must match `NATS_URL`), `REDIS_PASSWORD`; see [deploy/.env.example](deploy/.env.example).
- Residual risk (SSRF): Chrome inside FlareSolverr still has egress to the host (via docker gateway) and the LAN. Pages, iframes and redirects can hit internal addresses; the Go-side host check covers only the task URL. Filter egress of the `browser` network (iptables `DOCKER-USER` or an egress proxy) if this matters for you.

---

Here are main features:

- Convert arbitrary website to RSS feed using CSS selectors
- Dynamic websites are supported using headless chrome (playwright)
- Cookies[^1] (supports scraping private feeds, eg youtube subscriptions)
- Proxy
- Results caching
- Adblock (primarily for loading speedup)
- Screenshots (primarily for debugging)
- [Presets](presets) for sharing configurations
- Stateless[^2] (all task parameters are encoded into url, no database needed)
- Distruibuted by design (deploy as many workers as you need)
- Self-hosted; easy to deploy; docker-compose provided
- Relatively small codebase, written in go + typescript
- Security and reliability:
  - Rate-limit by source client IP
  - Rate-limit by target domain (to prevent 429 if many tasks target the same site)
  - Block service workers
  - Prevent WebRTC leak if using proxy
  - Block localhost and private IPs (including proxy server's internal services)
  - Chrome is sandboxed; container is UNprivileged

[^1]: Cookies require support from your RSS reader/aggregator. Miniflux works, others are not checked yet.
[^2]: Nats KV is used to store cookies permanently, it's required for sites that update cookies on every request, like
youtube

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
git clone https://github.com/egor3f/rssalchemy
cd rssalchemy/deploy
cp .env.example .env  # set NATS and Redis passwords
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
