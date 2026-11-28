# Исправления по аудиту безопасности 2026-11-28

## Overview
- Закрыть находки из `docs/security-audit-2026-11-28.md`:
  - обновить Go-тулчейн и зависимости (71 CVE на путях вызова);
  - исправить уязвимости в коде: D1, C1, X1/X2, S2/S3, D2–D7, C4, W1, W2, X3, X4;
  - усилить деплой: сети, nonroot, auth NATS/Redis.
- Почему это важно: инстанс feed.homenkow.ru публичный. Сейчас через него можно положить webserver (zip-бомба), получить XSS в читалке, утечку кук и SSRF во внутреннюю docker-сеть.
- Ограничения:
  - **URL уже выданных фидов не должны ломаться.** Формат specs (`/api/v1/render/<v>:<base64(deflate(proto))>`) не меняется.
  - Куки не используются, поэтому пересылку `Cookie` убираем целиком.
  - SSRF (S1) закрываем только изоляцией сетей: FlareSolverr отдельно от redis/nats. Egress-фильтр не делаем. Остаточный риск (доступ к LAN и хосту через шлюз) фиксируем в документации.
  - Существующие переменные окружения остаются рабочими. Новые только добавляются и получают безопасные дефолты.

## Context (from discovery)
- **Ветка работы.** `audit-fixes` = `hsw` + локальные коммиты с отчётом и этим планом. **Не пушить, пока исправления не задеплоены:** отчёт и план описывают рабочие уязвимости публичного инстанса, а репозиторий публичный.
- **Затрагиваемые файлы:**
  - `internal/api/http/handler.go`: `decodeSpecs`, `extractHeaders`, `checkRateLimit`, `makeFeed`, `handlePageScreenshot`, `taskTimeout`;
  - `cmd/webserver/webserver.go`: `setIPExtractor`, middleware;
  - `cmd/worker/worker.go`: switch по `TaskType`, `redis.Options{Addr: cfg.RedisUrl}`, cookie manager;
  - `internal/extractors/pwextractor/`:
    - `utils.go`: `allowHost`, `parseBaseDomain`, `dnsCache`;
    - `content.go`, `parser.go`, `client.go`, `extractor.go`;
    - `adblock.go` + `blocklists/` — мёртвый код, `allowAdblock` нигде не вызывается;
  - `internal/dateparser/dateparser.go`;
  - `internal/adapters/natsadapter/natsadapter.go`;
  - `internal/models/models.go` (`Task.CacheKey`);
  - `internal/config/config.go` (печать `Config: %+v`);
  - `deploy/*`, `Makefile`, `AGENTS.md`;
  - `frontend/wizard-vue/package*.json`, `src/components/ForkMe.vue` (внешняя картинка github.blog).
- **Паттерны:**
  - тесты table-driven на `testing` + `testify` (см. `internal/extractors/pwextractor/utils_test.go`);
  - коммиты короткие, в нижнем регистре (`AGENTS.md`).
- **Зависимости, которые уже есть:**
  - `jellydator/ttlcache/v3` — для rate-limit;
  - `internal/cookiemgr/dummy`.
- **`go:embed dist`.** `go build ./...`, `go test ./cmd/webserver` и `govulncheck ./...` падают без `frontend/wizard-vue/dist` (`//go:embed dist` в `frontend/wizard-vue/embed.go`). В Task 1 добавляется заглушка, после этого все проверки идут по `./...`.
- **Апгрейд зависимостей проверен ревьюером на копии.** `go get -u ./... && go mod tidy`, затем `go vet` проходит без правок кода. Итоговые версии: echo v4.16.6, nats.go v1.56.0, x/net v0.63.0, go-redis v9.24.1. Изменения echo 4.16 (IP extractor, static prefix) проект не затрагивают: `IPExtractor` задаётся явно, а static подключён без префикса.
- **Инструменты:**
  - Go 1.27.4 — `~/.local/go`;
  - `govulncheck` — `~/go/bin`;
  - `gh` 2.106 — `~/.local/bin`.

## Development Approach
- **testing approach**: TDD. Сначала тест, который воспроизводит уязвимость и падает, потом фикс.
- complete each task fully before moving to the next
- make small, focused changes; один коммит на задачу
- **CRITICAL: every task MUST include new/updated tests** for code changes in that task
  - tests are not optional - they are a required part of the checklist
  - write unit tests for new functions/methods
  - write unit tests for modified functions/methods
  - add new test cases for new code paths
  - update existing test cases if behavior changes
  - tests cover both success and error scenarios
- **CRITICAL: all tests must pass before starting next task** - no exceptions
- **CRITICAL: update this plan file when scope changes during implementation**
- run tests after each change
- maintain backward compatibility: формат URL фидов, переменные окружения

## Testing Strategy
- **unit tests**: required for every task. Команда, после Task 1:
  ```
  make dist-stub && go test ./...
  ```
- **security regression**: на каждую находку пишется тест с вредоносным входом:
  - zip-бомба;
  - `&lt;script&gt;` в тексте;
  - `javascript:` в ссылке и иконке;
  - однословный хост;
  - адреса из 100.64/10, 64:ff9b::/96, 2002::/16;
  - коллизия `CacheKey`.
- **Тесты без сети и без недетерминизма:**
  - нет зависимости от времени выполнения;
  - нет относительных дат от реального `now`;
  - нет новых тестов, которые ходят в DNS.
- **сканеры**: в конце `govulncheck ./...` (включая `cmd/webserver`) без находок на путях вызова; `npm audit` без high/critical.
- **e2e**: в проекте их нет. Вместо них smoke-проверка `docker compose up` и запрос фида (Task 15).

## Progress Tracking
- mark completed items with `[x]` immediately when done
- add newly discovered tasks with ➕ prefix
- document issues/blockers with ⚠️ prefix
- update plan if implementation deviates from original scope
- keep plan in sync with actual work done

## Solution Overview
- **Порядок работ:**
  1. Тулчейн и зависимости, плюс удаление мёртвого adblock и заглушка `dist` для тестов (Task 1–2).
  2. Точечные фиксы в коде, от самых опасных к мелким (Task 3–12).
  3. Деплой с кредами NATS/Redis и маскированием секретов в логах (Task 13).
  4. Проверка (Task 14–15).
- **C1, куки.** Убираем `Cookie` из `extractHeaders`. Без этого заголовка `extractCookies` ничего не делает. Worker переводим на `cookiemgr/dummy`, чтобы не держать KV bucket с куками. Код NATS cookie manager остаётся и не подключается.
- **S1, SSRF.** В compose три сети:
  - `front` — webserver, публикация порта;
  - `back` (`internal: true`) — webserver, worker, nats, redis;
  - `browser` — worker, flaresolverr; у этой сети есть выход в интернет.

  У FlareSolverr нет маршрута до redis и nats. Публикацию 8191 убираем.
- **D4, очередь.**
  - Явные лимиты стрима и consumer.
  - Возраст задачи берётся из `msg.Metadata().Timestamp`, формат задачи не меняется.
  - Задачи старше `TaskTimeout` worker отбрасывает (`Term`): ответа на них уже никто не ждёт.
- **Совместимость.** `CacheKey` меняется (W2, удаление Cookie, разделители полей). Это разовый промах кэша после деплоя, URL фидов не меняются.

## Technical Details
- **D1** (`decodeSpecs`):
  - `len(specsParam) > 16 КБ` — отказ;
  - распаковка через `io.LimitReader(rc, maxSpecsSize+1)`, больше 64 КБ — ошибка.
- **X1** (`content.go`):
  - текстовые узлы проходят через `html.EscapeString`;
  - `img src` после `absURL` пропускается, только если схема `http`/`https`, значение атрибута экранируется.
- **X2** (`makeFeed`):
  - `Link`, `Author.Uri`, enclosure и `atomFeed.Icon` идут через `safeHTTPURL()`; если схема не http(s), поле остаётся пустым;
  - Description (plain text из селектора) экранируется **до** того, как к нему приклеивается `<img>` enclosure.
- **S2** (denylist):
  - явный `[]netip.Prefix` по IANA special-purpose: 0.0.0.0/8, 10/8, 100.64.0.0/10, 127/8, 169.254/16, 172.16/12, 192.0.0.0/24, 192.168/16, 198.18.0.0/15, 224/4, 240.0.0.0/4, ::/128, ::1/128, 64:ff9b::/96, 2001::/32 (Teredo), 2002::/16 (6to4), fc00::/7, fe80::/10, ff00::/8;
  - проверка через `netip.Addr.Unmap()`.
- **S3.** Собственный DNS-кэш (`dnsCache`, 60 с) удаляется.
- **D6.** `parseBaseDomain` при `len(domainParts) < 2` возвращает ошибку.
- **D2:**
  - ответ FlareSolverr читается через `io.LimitReader`, по умолчанию 32 МБ (env `MAX_PAGE_SIZE`);
  - не больше 200 постов (env `MAX_POSTS`);
  - поля обрезаются: title 1 КБ, description 16 КБ, content 64 КБ;
  - после сериализации результата проверяется общий размер: если он больше 3.5 МБ (под `max_payload` NATS 4 МБ), с конца срезаются посты, пока результат не влезет.
- **D3.** `truncateDateInput` оставляет не больше 256 символов и 32 слов. `ParseDate` передаёт в оба вызова `godateparser.Parse` конфигурацию с `CurrentTime`: сейчас второй цикл передаёт `nil` и игнорирует `CurrentTimeFunc`.
- **D4:**
  - стрим: `MaxAge=2m`, `MaxMsgs=1000`, `Discard=DiscardOld`;
  - consumer: `AckWait=2m`, `MaxDeliver=2`, `MaxAckPending=1` (задачи обрабатываются последовательно);
  - `taskTimeout` переносится в `models.TaskTimeout`, его используют и webserver, и worker.
- **D5:**
  - вместо map — `ttlcache`, TTL 10 мин, capacity 10000;
  - ключ — IPv4-адрес целиком или IPv6 /64;
  - если IP не парсится, ключом становится сырая строка.
- **X4.**
  - `REAL_IP_HEADER` принимается, только если `RemoteAddr` доверенный. Дефолтный набор доверенных тот же, что у echo: loopback, link-local, private, а также `IpRanges` и `TRUSTED_IP_RANGES`. Так шлюз docker-bridge остаётся доверенным.
  - Значение заголовка парсится как IP.
  - Для `X-Real-IP` используется `echo.ExtractIPFromRealIPHeader(trustOptions...)`.
- **D7.** Общая функция валидации URL (схема `http`/`https`, непустой хост) применяется и в render, и в screenshot.
- **C4.** `Config.String()` с **value receiver** маскирует userinfo во всех URL-полях (`Proxy`, `NatsUrl`) и поле `RedisPassword`. Печать при старте идёт через него.
- **W1.** `switch` по `TaskType` в worker получает `default`, который возвращает ошибку.
- **W2.** `CacheKey` включает `CreatedExtractFrom` и `CreatedAttributeName`. Перед каждым полем пишется его длина, чтобы исключить коллизии вида `"…/pag"+"e.p"` и `"…/page"+".p"`.
- **X3.** `middleware.SecureWithConfig`:
  - `nosniff`;
  - `X-Frame-Options: DENY`;
  - `Referrer-Policy: no-referrer`;
  - CSP `default-src 'self'; img-src 'self' https: data:` — разрешает картинку ForkMe.
- **Redis auth.**
  - Новый env `REDIS_PASSWORD` (по умолчанию пустой) передаётся в `redis.Options.Password`.
  - `REDIS_URL` остаётся в формате `host:port`.
- **NATS auth.**
  - userinfo передаётся в `NATS_URL` (`nats://user:pass@nats:4222`), `nats.Connect` его понимает;
  - в `nats_config.conf` блок `authorization` с `$NATS_USER`/`$NATS_PASSWORD`;
  - сервису nats нужен `env_file: .env`.
- **Deploy:**
  - multi-stage сборка, runtime-образ `gcr.io/distroless/static-debian12:nonroot`, сборка с `CGO_ENABLED=0`;
  - для webserver и worker: `cap_drop: [ALL]`, `security_opt: [no-new-privileges:true]`, `read_only: true`, `tmpfs: /tmp`;
  - `deploy/seccomp_profile.json` удаляется;
  - `deploy/.env` добавляется в `.gitignore`, рядом кладётся `deploy/.env.example`.

## What Goes Where
- **Implementation Steps**: изменения кода, тестов, Dockerfile, compose, документации в этом репозитории.
- **Post-Completion**:
  - basic-auth в Angie;
  - деплой на сервер;
  - закрытие PR от dependabot;
  - публикация ветки.

## Implementation Steps

### Task 1: Тулчейн, модули, удаление мёртвого adblock, заглушка dist

**Files:**
- Modify: `go.mod`, `go.sum`
- Modify: `deploy/Dockerfile_webserver`, `deploy/Dockerfile_worker`
- Delete: `internal/extractors/pwextractor/adblock.go`, `internal/extractors/pwextractor/blocklists/`
- Modify: `Makefile`, `AGENTS.md`, `.gitignore`

- [x] Makefile: цель `dist-stub` создаёт `frontend/wizard-vue/dist/index.html`, если каталога нет. Убедиться, что `frontend/wizard-vue/dist` есть в `.gitignore` (уже игнорируется через `frontend/wizard-vue/.gitignore`, корневой `.gitignore` не менялся)
- [x] Зафиксировать базовую линию: `make dist-stub && govulncheck ./... > /tmp/vuln-before.txt` (26 уязвимостей на путях вызова в 5 модулях при тулчейне 1.27.4)
- [x] Удалить `adblock.go`, `blocklists/`, цель `update_adblock` в Makefile, упоминание в AGENTS.md; `go mod tidy` убирает urlfilter
- [x] `go get -u ./... && go mod tidy`; в `go.mod` поставить `go 1.26`, убрать `toolchain go1.24.0`
  - ⚠️ tidy выставляет `go 1.26.10`: этого требует `github.com/hashicorp/consul/api@v1.35.1` (транзитивно через mennanov/limiters). Оставлено как есть, 1.27 не требуется
  - если какая-то зависимость всё равно требует 1.27, оставить версию, которую выставил tidy, и отметить ⚠️
  - pseudo-версии x/exp и x/tools допустимы
- [x] Dockerfile: builder `golang:1.27`
- [x] Существующие тесты проходят: `go test ./...`. `TestGetIPs` ходит в сеть, это допустимо, пока его не трогает Task 6
- [x] `govulncheck ./...`: на путях вызова находок нет
- [x] run tests - must pass before next task

### Task 2: Обновить фронтенд-зависимости

**Files:**
- Modify: `frontend/wizard-vue/package.json`, `frontend/wizard-vue/package-lock.json`
- Modify: `deploy/Dockerfile_webserver`

- [x] `npm audit fix`, затем обновить runtime-пакеты в пределах текущих мажорных версий: `vue`, `vue-router@4`, `pinia@2`, `es-toolkit`. Мажорные апдейты вынесены в Post-Completion (vue 3.5.46, vue-router 4.6.5, pinia 2.3.1 — уже последняя 2.x, es-toolkit 1.53.2; `npm audit fix` пришлось запустить дважды, чтобы дотянуть picomatch)
- [x] Стадия frontend в Dockerfile: `node:24`
- [x] `npm run build` (с type-check) и `npm run lint` проходят
  - ⚠️ build проходит. `npm run lint` падает на 16 ошибках в коде (multi-word component names, v-for key, `@ts-ignore`, сгенерированный `proto/specs.ts` и др.). Они были и до обновления: на HEAD 25 ошибок, 9 из них `prefer-const` чинит `--fix`. С зависимостями не связаны, правки автофикса откатил, чтобы коммит касался только зависимостей. Починку lint стоит вынести в отдельную задачу
- [x] `npm audit` не показывает high/critical (осталось 4 moderate: minimatch через vue-tsc 2 и npm-run-all2 7, фикс только мажорным апдейтом)
- [x] Вручную: `npm run dev`, мастер генерирует URL. Сравнить с URL существующего фида: формат совпадает (skipped - not automatable; dev-сервер стартует и отдаёт `/`, `src/main.ts`, `src/urlmaker/index.ts` с кодом 200. Код urlmaker и google-protobuf не менялись, неизменность формата закрепит эталонный тест в Task 3)
- [x] run tests - must pass before next task

### Task 3: D1 — лимит на размер specs

**Files:**
- Modify: `internal/api/http/handler.go`
- Create: `internal/api/http/handler_test.go`

- [x] Тест (падает): `decodeSpecs` на deflate-бомбе (1 МБ нулей сжимается примерно в 1 КБ) возвращает ошибку
- [x] Тест: specsParam длиннее 16 КБ даёт ошибку
- [x] Тест: эталонный валидный specs (proto + deflate + base64, захардкоженная строка реального фида) декодируется в ожидаемые поля. Это гарантия неизменности формата URL
- [x] Реализовать лимиты `maxSpecsParamLen` и `maxSpecsSize` в `decodeSpecs`
- [x] run tests - must pass before next task

### Task 4: C1 — убрать пересылку Cookie, отключить cookie manager

**Files:**
- Modify: `internal/api/http/handler.go`
- Modify: `internal/api/http/handler_test.go`
- Modify: `cmd/worker/worker.go`

- [x] Тест (падает): `extractHeaders` при входящих `Cookie` и `Accept-Language` возвращает только `Accept-Language`
- [x] Убрать `Cookie` из `extractHeaders`
- [x] Worker: `cookiemgr/dummy` вместо `cookiemgr/nats`
- [x] run tests - must pass before next task

### Task 5: X1/X2 — экранирование content и фильтр схем

**Files:**
- Modify: `internal/extractors/pwextractor/content.go`
- Create: `internal/extractors/pwextractor/content_test.go`
- Modify: `internal/api/http/handler.go`
- Modify: `internal/api/http/handler_test.go`

- [x] Тест (падает): `extractContent` на `<p>&lt;script&gt;alert(1)&lt;/script&gt;</p>` даёт экранированный текст без тега `<script>`
- [x] Тест (падает):
  - `<img src='x:"onerror="alert(1)'>` и `javascript:` в src — img отброшен;
  - `http(s)` src — img остаётся, атрибут экранирован
- [x] Тест (падает): `makeFeed` с `Link=javascript:alert(1)` и `Icon=javascript:…`, в фиде нет `javascript:`
- [x] Тест (падает): `makeFeed` с Description `<b>x</b>` и enclosure. Description экранирован, а `<img src=…>` от enclosure остаётся рабочим тегом
- [x] Реализовать экранирование в `content.go`
- [x] Реализовать `safeHTTPURL()` и применить к Link, Author.Uri, enclosure, Icon; экранировать Description до склейки с enclosure
- [x] run tests - must pass before next task

### Task 6: S2/S3/D6 — denylist по CIDR, без своего DNS-кэша, без паники

**Files:**
- Modify: `internal/extractors/pwextractor/utils.go`
- Modify: `internal/extractors/pwextractor/utils_test.go`

- [x] Тесты (падают), функция проверки адреса `isDeniedAddr(netip.Addr)` без сети:
  - запрещает 100.64.0.1, 198.18.0.1, 192.0.0.1, 0.1.2.3, 240.0.0.1, 64:ff9b::7f00:1, ::ffff:10.0.0.1, fc00::1, 2002:7f00:1::, 2001::1;
  - разрешает 1.1.1.1 и 2606:4700::1111
- [x] Тест (падает): `parseBaseDomain("http://redis/")` и `"http://localhost/"` возвращают ошибку, а не панику
- [x] Реализовать denylist на `netip.Prefix` с `Unmap()`; вернуть ошибку при `len(domainParts) < 2`
- [x] Удалить `dnsCache` и подтест `cache set` в `TestGetIPs`
- [x] run tests - must pass before next task

### Task 7: D2/D3 — лимиты страницы, постов, размера результата и разбора дат

**Files:**
- Modify: `internal/extractors/pwextractor/client.go`
- Modify: `internal/extractors/pwextractor/parser.go`
- Modify: `internal/extractors/pwextractor/extractor.go`
- Modify: `internal/dateparser/dateparser.go`
- Create: `internal/extractors/pwextractor/client_test.go`
- Create: `internal/extractors/pwextractor/parser_test.go`
- Create: `internal/dateparser/dateparser_test.go`
- Modify: `internal/config/config.go`

- [x] Тест (падает): клиент FlareSolverr на ответе больше лимита (httptest-сервер) возвращает ошибку
- [x] Тест (падает): `parse` на странице с 1000 постов возвращает не больше `MAX_POSTS`; длинные поля обрезаны до лимитов
- [x] Тест (падает): результат, который после сериализации больше 3.5 МБ, урезается по постам до лимита. Посты с начала списка сохраняются
- [x] Тест (падает): `truncateDateInput` на строке в 1 МБ возвращает не больше 256 символов и 32 слов
- [x] Тест: `ParseDate` с фиксированным `CurrentTimeFunc` детерминированно парсит «2 hours ago» и «2025-05-07», в том числе внутри длинной строки
- [x] Реализовать:
  - `LimitReader` в `client.go`;
  - лимиты полей и постов в `parser.go`;
  - проверку общего размера в `extractor.go`;
  - `truncateDateInput` и передачу `CurrentTime` в оба вызова `godateparser.Parse`
- [x] Добавить `MAX_PAGE_SIZE` и `MAX_POSTS` в `config.go` с дефолтами
- [x] run tests - must pass before next task

### Task 8: D4 — лимиты очереди NATS и отбрасывание протухших задач

**Files:**
- Modify: `internal/adapters/natsadapter/natsadapter.go`
- Create: `internal/adapters/natsadapter/natsadapter_test.go`
- Modify: `internal/models/models.go`
- Modify: `internal/api/http/handler.go`

- [x] Тест (падает): `streamConfig()` и `consumerConfig()` (чистые функции) содержат `MaxAge=2m`, `MaxMsgs=1000`, `Discard=DiscardOld`, `AckWait=2m`, `MaxDeliver=2`, `MaxAckPending=1`
- [x] Тест (падает): `isExpired(ts, now, timeout)`: true, если задача старше `TaskTimeout`, false для свежей
- [x] Перенести `taskTimeout` в `models.TaskTimeout`, использовать в handler и natsadapter
- [x] В обработчике consumer: `msg.Metadata()`, при `isExpired(meta.Timestamp, …)` вызывается `Term` и задача не обрабатывается
- [x] Применить конфиги через `CreateOrUpdateStream`/`CreateOrUpdateConsumer`, чтобы деплой не требовал ручной очистки
- [x] ➕ Отложено и записано в отчёт: периодический `InProgress` и `NakWithDelay` вместо `time.Sleep` лимитера. Сон до ~20 с плюс FlareSolverr до 65 с укладываются в `AckWait=2m`
- [x] run tests - must pass before next task

### Task 9: D5/X4 — rate-limit с вытеснением и доверенный real-IP

**Files:**
- Modify: `internal/api/http/handler.go`
- Modify: `internal/api/http/handler_test.go`
- Modify: `cmd/webserver/webserver.go`
- Create: `cmd/webserver/webserver_test.go`

- [x] Тест (падает): `rateLimitKey`:
  - `2001:db8::1` и `2001:db8::2` дают один ключ (/64);
  - для IPv4 ключом служит сам адрес;
  - непарсящаяся строка возвращается как есть
- [x] Тест (падает): после 20000 уникальных IP хранилище лимитеров не превышает capacity
- [x] Тест (падает) для IP-экстрактора с `REAL_IP_HEADER=X-Real-IP`:
  - от `RemoteAddr` 203.0.113.5 заголовок игнорируется;
  - от 172.18.0.1 (шлюз docker) заголовок принимается;
  - мусор в заголовке не принимается
- [x] Заменить map+mutex на `ttlcache`, реализовать `rateLimitKey`
- [x] `setIPExtractor`: `echo.ExtractIPFromRealIPHeader(trustOptions...)`, для произвольного имени заголовка — эквивалент с тем же набором доверенных диапазонов
- [x] run tests - must pass before next task

### Task 10: D7 — валидация URL скриншота

**Files:**
- Modify: `internal/api/http/handler.go`
- Modify: `internal/api/http/handler_test.go`

- [x] Тест (падает): `/api/v1/screenshot?url=file:///etc/passwd`, `gopher://…` и URL без хоста дают 400
- [x] Тест: `https://example.com` проходит валидацию и доходит до fake `WorkQueue`
- [x] Вынести общую валидацию URL для render и screenshot в одну функцию
- [x] run tests - must pass before next task

### Task 11: W1/W2 — тип задачи и ключ кэша

**Files:**
- Modify: `internal/models/models.go`
- Create: `internal/models/models_test.go`
- Modify: `cmd/worker/worker.go`

- [x] Тест (падает): задачи, отличающиеся только `CreatedExtractFrom` или `CreatedAttributeName`, дают разные `CacheKey`
- [x] Тест (падает): `URL="…/pag", SelectorPost="e.p"` и `URL="…/page", SelectorPost=".p"` дают разные ключи
- [x] Реализовать `CacheKey` с length-prefix для каждого поля
- [x] В worker добавить в switch `default` с ошибкой. Если обработчик выносится в функцию, покрыть его тестом
- [x] run tests - must pass before next task

### Task 12: X3 — security-заголовки

**Files:**
- Modify: `cmd/webserver/webserver.go`
- Modify: `cmd/webserver/webserver_test.go`

- [x] Тест (падает): ответ на `/` и `/api/v1/...` содержит `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer` и CSP с `img-src 'self' https: data:`
- [x] Подключить `middleware.SecureWithConfig`. Чтобы тест был возможен, настройку echo вынести в функцию
- [x] Вручную, после `npm run build` с запущенным webserver: SPA работает, картинка ForkMe отображается, в консоли нет нарушений CSP (skipped - not automatable: нужен браузер и NATS; статически проверено, что dist/index.html и src не содержат inline-скриптов, inline style-атрибутов и eval)
- [x] run tests - must pass before next task

### Task 13: Деплой — сети, nonroot, auth NATS/Redis, маскирование секретов (C4)

**Files:**
- Modify: `deploy/Dockerfile_webserver`, `deploy/Dockerfile_worker`
- Modify: `deploy/docker-compose.yml`
- Modify: `deploy/nats_config.conf`
- Delete: `deploy/seccomp_profile.json`
- Create: `deploy/.env.example`
- Modify: `.gitignore`
- Modify: `internal/config/config.go`
- Create: `internal/config/config_test.go`
- Modify: `cmd/worker/worker.go`

- [x] Тест (падает): `Config.String()` (value receiver) при `PROXY=http://u:secret1@h:3128`, `NATS_URL=nats://u:secret2@nats:4222`, `REDIS_PASSWORD=secret3` не содержит ни `secret1`, ни `secret2`, ни `secret3`. `fmt.Sprintf("%+v", cfg)` тоже их не содержит
- [x] Реализовать `String()`, добавить `REDIS_PASSWORD` в config, в worker передать его в `redis.Options.Password`
- [x] Multi-stage сборка:
  - builder `golang:1.27`, runtime `gcr.io/distroless/static-debian12:nonroot`, `CGO_ENABLED=0`;
  - убрать `useradd pwuser` и apt
- [x] Compose:
  - сети `front`, `back` (`internal: true`) и `browser`; flaresolverr только в `browser`, worker в `back` и `browser`, webserver в `front` и `back`;
  - убрать публикацию 8191;
  - для webserver и worker: `cap_drop: [ALL]`, `no-new-privileges`, `read_only`, `tmpfs: /tmp`;
  - удалить `seccomp_profile.json`
- [x] NATS: `authorization` из `$NATS_USER`/`$NATS_PASSWORD`, `env_file: .env` у сервиса nats. Redis: `--requirepass ${REDIS_PASSWORD}`
- [x] Образы `nats`, `redis`, `flaresolverr` обновить до актуальных patch- или minor-версий и закрепить тегами
- [x] `deploy/.env` в `.gitignore` (`git rm --cached`), создать `deploy/.env.example` со всеми переменными, включая `MAX_PAGE_SIZE`, `MAX_POSTS`, `NATS_USER`, `NATS_PASSWORD`, `REDIS_PASSWORD`
- [x] Проверка:
  - `docker compose config` валиден;
  - `docker compose build` проходит;
  - из контейнера flaresolverr `redis` и `nats` не резолвятся и недоступны;
  - worker подключается к nats/redis с кредами
- [x] run tests - must pass before next task

### Task 14: Verify acceptance criteria
- [x] Verify all requirements from Overview are implemented: каждая находка из аудита закрыта или явно отложена (см. Post-Completion → Отложено). C3 отдельно не правился: куки отключены (C1 + `cookiemgr/dummy`), сохранять нечего
- [x] Verify edge cases are handled: старый URL фида (реальный, с feed.homenkow.ru или из читалки) декодируется и рендерится. Проверено офлайн на всех пресетах из `presets/README.md` (v0 и v1, с `/` и `+`) через реальный роутер: `cmd/webserver/render_compat_test.go`. URL с feed.homenkow.ru не проверялся (нет реального URL офлайн), это покроет smoke в Task 15
- [x] Run full test suite: `make dist-stub && go test ./...` (рецепт dist-stub выполнен вручную, `make` не установлен)
- [x] `govulncheck ./...` (включая `cmd/webserver`): на путях вызова находок нет. `npm audit` без high/critical (осталось 4 moderate в dev-инструментах: minimatch через vue-tsc и npm-run-all2)
- [x] Run e2e tests if project has them: e2e нет, вместо них smoke в Task 15 (skipped - not applicable)
- [x] Verify test coverage meets project standard: `go test -cover ./...`, новые функции покрыты. Не покрыт только `default` по `TaskType` в `main()` worker (W1): логика внутри `main`

### Task 15: [Final] Update documentation
- [x] Smoke: `cd deploy && cp .env.example .env` (с паролями), `docker compose up -d --build`. Запрос существующего фида через `127.0.0.1:8080` отдаёт Atom. Выполнено на отдельном проекте `rssalchemy-audit-test` (env и override во временном каталоге, порт 127.0.0.1:18080), чтобы не трогать прод и `deploy/.env`. Пресеты не прошли по причинам вне этой ветки: vombat.su и apnews.com — паника форка `egor3f/css` на `:has(`/`:scope`, reddit — `no posts on page`. Свой v0-spec для lobste.rs вернул Atom с 25 записями
- [x] README, секция Fork Notice:
  - куки отключены;
  - adblock удалён;
  - сети изолированы;
  - новые env: `MAX_PAGE_SIZE`, `MAX_POSTS`, `NATS_USER`/`NATS_PASSWORD`, `REDIS_PASSWORD`;
  - остаточный риск SSRF до LAN и хоста
- [x] AGENTS.md: команда тестов `make dist-stub && go test ./...`, Go 1.26+, Node 24
- [x] В отчёте аудита отметить статус каждой находки: исправлено или отложено
- [x] Move this plan to `docs/plans/completed/` (skipped - plan is moved by the harness after all phases)

## Post-Completion
*Items requiring manual intervention or external systems - no checkboxes, informational only*

**Сразу, до начала реализации:**
- Закрыть feed.homenkow.ru в Angie через basic-auth или allowlist по IP. В читалке прописать авторизацию для фидов: `https://user:pass@feed.homenkow.ru/...` или поле credentials. Это снимает основной риск, пока идут правки.
- На сервере убрать публикацию порта 8191 из compose и пересоздать контейнер flaresolverr.

**Деплой:**
- Создать на сервере `deploy/.env` по образцу `.env.example`, с паролями NATS и Redis.
- `docker compose down && docker compose up -d --build`. Volume `natsdata` с KV-кукам больше не нужен, его можно очистить.
- `ss -ltnp`: 8080 слушает только на 127.0.0.1, 8191 не слушает вовсе.
- Проверить в Angie: при `REAL_IP_HEADER` он перезаписывает этот заголовок, а не дописывает.

**Репозиторий:**
- После деплоя влить `audit-fixes` в `hsw` и запушить, включая отчёт и план.
- Закрыть PR #1–3 от dependabot: их перекрывают Task 1–2.
- Опционально: `.github/dependabot.yml` с `target-branch: hsw` и группировкой.

**Отложено (вне скоупа):**
- S1 полностью: egress-прокси или iptables `DOCKER-USER` для подсети flaresolverr, чтобы закрыть доступ к LAN и хосту.
- D4 частично: периодический `InProgress`, `NakWithDelay` вместо `time.Sleep` лимитера.
- Мажорные апдейты фронтенда: pinia 4, vue-router 5, google-protobuf 4.
- W3: дедупликация задач между репликами webserver. Сейчас реплика одна.
- C2: TTL и шифрование кук в NATS KV. Неактуально, пока куки отключены.
