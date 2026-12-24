# Corvoicer — согласованный роадмап

Статус: зафиксирован по итогам обсуждения (2026-12-24, ревизия `89968c6`).
Основание: технический обзор проекта (сервер, SPA, спеки/ADR, SECURITY.md) и последовавшее обсуждение решений.

Открытых вопросов нет: все спорные пункты решены и зафиксированы в разделе «Журнал решений».

---

## 1. Принципы роадмапа

- Порядок исполнения: волны **1 → 2 → 3 → 4 строго последовательно**, в том порядке, в каком они изложены ниже (решение D-01).
- Каждая задача, меняющая контракт/поведение, сопровождается синхронным обновлением спеков (`specs/`) и `web/src/types/index.ts` — это обеспечивается уже существующими guard-тестами (`internal/specdoc`, `TestWireTypesMatchTS`).
- Предложения не нарушают: ADR-001..005, список «Explicitly Excluded Features» из `specs/architecture/product-scope.md`, hard constraints `SECURITY.md`.
- Работа «по триггерам» (раздел 5) в роадмап не входит.

---

## 2. Журнал решений

| ID | Решение | Обоснование | Следствия |
| --- | --- | --- | --- |
| D-01 | Волны выполняются строго последовательно: 1 → 2 → 3 → 4 | Порядок из приоритизации обзора: сначала дешёвые фиксы и контур контроля, затем корректность ядра, затем публичный контур/наблюдаемость, затем продукт | Перестановка волн (например, «hardening первым») не выполняется |
| D-02 | Rate limiting реализуется **только в приложении** (middleware, per-IP token bucket); на reverse proxy не рассчитываем | Nginx не является обязательным компонентом проекта — на его месте может быть любой reverse proxy; защита не должна зависеть от конфигурации прод-деплоя | В `SECURITY.md`/`DEPLOY.md` формулировки без привязки к конкретному прокси; никаких `limit_req`-инструкций как обязательных |
| D-03 | CORS по умолчанию — **same-origin** (заголовок не выдаётся); явный список задаётся `ALLOWED_ORIGINS` | SPA встроена в тот же Go-сервер, CORS ей не нужен; wildcard не должен быть дефолтом прода | `Access-Control-Allow-Origin: *` уходит из кода; тесты middleware обновляются |
| D-04 | TTL LiveKit-токена: сначала **эксперимент**, затем **авто-rejoin в SPA**; пересмотр TTL — только если эксперимент покажет необходимость | Авто-rejoin закрывает первопричину (истёкший токен при реконнекте), не расширяя окно действия токена | Нужен локальный прогон с коротким TTL; итог фиксируется в `specs/contracts/livekit.md` |
| D-05 | Контур CI в волне 1 включает: gofmt/vet/test, `tsc --noEmit`, `govulncheck`, `npm audit`, **eslint**, **vitest + testing-library** | Главный актив проекта — guard-тесты; фронтенд — единственная часть без автоконтроля, поэтому его тулинг попадает в ту же волну | В волне 1 появляются новые dev-зависимости (eslint, vitest, @testing-library/react); объём волны — M, а не S |
| D-06 | Наблюдаемость — **полный набор**: request-ID, `/health/ready`, `/metrics` Prometheus, документированные правила алертов | Эксплуатация вслепую — главный операционный риск; `prometheus/client_golang` уже в дереве зависимостей (indirect) | Прямая зависимость в `go.mod`; новые разделы в `network-topology.md` и `DEPLOY.md` |
| D-07 | Состав продуктовой волны: закрытие комнаты владельцем, пагинация чата, ошибки входа в UI, кик участника, приглашение по ссылке. Диагностика соединения — **не включается** | Первые пять — в рамках продукта и закрывают реальные пробелы; диагностика рискует дрейфом в «аналитику платформы», вне чёткой пользы пользователю | Кик требует правки `moderation`-спеки; ссылка-приглашение требует изменения fixed decision в `product-scope.md` |
| D-08 | Д6 (Postgres, TURN, multi-node LiveKit, docker-compose) — **только триггеры**, в роадмап не включается; docker-compose не делаем | ADR-002/003 выбраны осознанно; каждое решение — по факту срабатывания триггера через новый ADR | Раздел 5 — справочный |
| D-09 | Итоговый документ — `docs/development/roadmap.md`; черновик `ROADMAP-PROPOSAL.md` удаляется | Один актуальный артефакт, без «двух правд» | Обоснование (находки A-1..A-14) перенесено в раздел 3 |

---

## 3. Находки, обосновывающие роадмап

| ID | Серьёзность | Суть | Закрывается |
| --- | --- | --- | --- |
| A-1 | HIGH | Rate limiting отсутствует на всех эндпоинтах (`main.go` — только Recovery→Logger→CORS; SECURITY.md помечает как priority hardening item) | 3.1 |
| A-2 | MEDIUM | TOCTOU при захвате стрим-слота и проверке вместимости: `StreamService.StartStream` проверяет слот отдельным SELECT, `RoomRepo.SetActiveStream` — безусловный `UPDATE … WHERE room_id = ?`; capacity: `CountActiveParticipants` → `Create` | 2.1, 2.2 |
| A-3 | MEDIUM | CORS `*` захардкожен (`middleware/cors.go`), механизма ограничения для прода нет | 3.2 |
| A-4 | MEDIUM | Нет лимита размера тела запроса: `api.DecodeJSON` читает `r.Body` без `http.MaxBytesReader` | 3.3 |
| A-5 | MEDIUM | Ошибка валидации текста сообщения отдаётся как 500: `MessageService.SendMessage` возвращает обычную ошибку, хендлер мапит только `ErrParticipantNotFound` | 1.5 |
| A-6 | MEDIUM | CI отсутствует полностью (`.github/` нет); сборка требует непустого `server/cmd/server/dist/` | 1.1 |
| A-7 | MEDIUM | Наблюдаемость только логи: нет request-ID, метрик, `/health` статический | 3.4–3.7 |
| A-8 | MEDIUM | Алгоритм завершения стрима продублирован трижды (`StreamService.StopStream`, `RoomService.LeaveRoom`, webhook в `main.go`); webhook работает с репозиториями мимо service-слоя | 2.3 |
| A-9 | MEDIUM | LiveKit-токен живёт 1 час (`SetValidFor(time.Hour)`) при комнатах 24 ч и длинных сессиях co-watching | 4.5 |
| A-10 | LOW | `display_name` валидируется байтами (`len(...) > 50` в `handlers/rooms.go`), кириллица >25 символов отвергается | 1.6 |
| A-11 | LOW | Фронтенд без тестов/линтера/типизации ответов; `App.tsx` — 416 строк; `console.log` в проде; ошибки create/join не показываются | 1.2, 1.3, 1.4, 1.7, 1.9 |
| A-12 | LOW | Пакет `internal/livekit` без тестов | 1.8 |
| A-13 | LOW | Префикс `stream:` размножен по Go и TS (10+ мест) | 2.5 |
| A-14 | LOW | `RoomRepo.SetStatus` — мёртвый код: комнату нельзя закрыть вручную | 4.1 |

---

## 4. Волны

Формат задачи: **Что** · **Где** · **Acceptance**. Оценки: S — дни, M — 1–2 недели.

### Волна 1 — Инженерный контур и дешёвые фиксы (S–M)

Цель: автоматический прогон всех guard-тестов и минимальный контроль фронтенда, плюс дефекты, не затрагивающие контракты глубоко.

**1.1 CI: GitHub Actions**
- **Что:** job Go (создать placeholder `server/cmd/server/dist/index.html` перед сборкой, `gofmt -l`, `go vet ./...`, `go test ./...`, `govulncheck ./...`) и job Web (`npm ci`, `npx tsc --noEmit`, `eslint`, `vitest run`, `npm audit --audit-level=high`).
- **Где:** новый `.github/workflows/ci.yml`.
- **Acceptance:** pipeline зелёный на текущем `main`; намеренно испорченный guard-инвариант (например, правка `types/index.ts` без Go) валит CI.

**1.2 ESLint для фронтенда**
- **Что:** `eslint` + `typescript-eslint` + react-hooks правила, скрипт `npm run lint`, исправить замечания.
- **Где:** `web/package.json`, `web/eslint.config.*` (или `.eslintrc`), правки по выводу.
- **Acceptance:** `npm run lint` без ошибок; скрипт запускается в CI (1.1).

**1.3 vitest + @testing-library/react**
- **Что:** тесты на `streamStore` (стейт-машина `IDLE→PROVISIONING→AWAITING_STREAM→LIVE→STOPPING→FAILED`), session-restore, `useChat` (включая `not_persisted`).
- **Где:** `web/src/**/__tests__` или `*.test.ts(x)`, `web/vitest.config.ts`.
- **Acceptance:** `npm test` запускает и проходит тесты; хотя бы один тест ловит регрессию в переходе состояния.

**1.4 Типизация ответов `api.ts`**
- **Что:** убрать нетипизированный `response.json()`, вернуть типы из `web/src/types/index.ts`.
- **Где:** `web/src/services/api.ts`.
- **Acceptance:** `tsc --noEmit` без ошибок; `TestWireTypesMatchTS` зелёный; ни одного `any` в публичных сигнатурах.

**1.5 400 вместо 500 для текста сообщения (A-5)**
- **Что:** sentinel `domain.ErrMessageTooLong` (или эквивалент), мапинг в 400 `INVALID_MESSAGE` в хендлере, строка в каталог кодов.
- **Где:** `internal/domain/errors.go`, `internal/service/message.go`, `internal/api/handlers/messages.go`, `specs/contracts/http-api.md`.
- **Acceptance:** тест сервиса и хендлера на oversize-текст → 400; `internal/specdoc` тесты зелёные.

**1.6 `display_name` по рунам (A-10)**
- **Что:** `utf8.RuneCountInString` вместо `len()` для owner/member display name.
- **Где:** `internal/api/handlers/rooms.go`.
- **Acceptance:** тест на 50 кириллических символов проходит, 51 — отклоняется.

**1.7 `console.log` → `logger`; ошибки create/join в UI**
- **Что:** 9 вызовов `console.log('[LiveKit] …')` перевести на `logger` (debug), показать пользователю ошибки создания/входа.
- **Где:** `web/src/**` (в первую очередь `App.tsx`, hooks).
- **Acceptance:** `grep -rn "console.log" web/src` пуст; при `ROOM_FULL` / невалидном инвайте виден текст ошибки.

**1.8 Тесты `internal/livekit` (A-12)**
- **Что:** юнит-тесты на генерацию токена (identity/grants/TTL) и маппинг `IngressResult`, маппинг ошибок.
- **Где:** `internal/livekit/*_test.go`.
- **Acceptance:** пакет даёт покрытие >= основной логики (без сети); `go test ./internal/livekit` зелёный.

**1.9 Рефакторинг `App.tsx` (A-11)**
- **Что:** вынести лендинг-экран и stream-оркестрацию в компоненты/hooks; `App.tsx` — композиция.
- **Где:** `web/src/components/`, `web/src/hooks/`.
- **Acceptance:** `App.tsx` < ~150 строк; поведение не меняется; 1.3-тесты зелёные.

### Волна 2 — Корректность и конкурентная устойчивость ядра (S–M)

**2.1 Атомарный захват стрим-слота (A-2)**
- **Что:** условный `UPDATE rooms SET active_stream_session_id = ? WHERE room_id = ? AND active_stream_session_id IS NULL` с проверкой `RowsAffected`; при 0 → `ErrStreamSlotOccupied`.
- **Где:** `internal/repository/sqlite/rooms.go` (`SetActiveStream`), `internal/service/stream.go`, интерфейсы при необходимости.
- **Acceptance:** конкурентный тест (два параллельных `StartStream`) — ровно один успех, второй 409; при неудаче создания ingress — слот остаётся свободным.

**2.2 Атомарная проверка вместимости**
- **Что:** транзакция `BEGIN IMMEDIATE` вокруг `CountActiveParticipants` + `Create` либо уникальный частичный индекс/атомарный conditional insert.
- **Где:** `internal/repository/sqlite/rooms.go`/`participants.go`, `internal/service/room.go`.
- **Acceptance:** конкурентный тест на вход 17-го участника при лимите 16 — превышения нет.

**2.3 Единый `EndActiveStream` (A-8)**
- **Что:** один метод в сервисном слое: `DeleteIngress` → `streams.End` → `SetActiveStream(nil)`; вызывается из `StopStream`, `LeaveRoom` и webhook-хендлера; webhook перестаёт ходить в репозитории.
- **Где:** `internal/service/stream.go`, `internal/service/room.go`, `cmd/server/main.go` (webhook).
- **Acceptance:** алгоритм существует в одном месте; `go test ./internal/architecture` зелёный; `specs/architecture/data-flow.md` и `layers.md` обновлены.

**2.4 Таймауты на внешние LiveKit-вызовы**
- **Что:** `context.WithTimeout` (~10 c) на все вызовы LiveKit, как уже сделано в webhook.
- **Где:** `internal/service/*`, `internal/livekit/*`.
- **Acceptance:** тест с «зависшим» фейковым клиентом возвращается по таймауту, а не виснет.

**2.5 Константа префикса identity `stream:` (A-13)**
- **Что:** `livekit.StreamIdentityPrefix` в Go и `STREAM_IDENTITY_PREFIX` в TS; все проверки через них; зафиксировать в `contracts/livekit.md`.
- **Где:** `internal/livekit/ingress.go`, `cmd/server/main.go`, `web/src/**`, `specs/contracts/livekit.md`.
- **Acceptance:** литерал `"stream:"` встречается только в константах; тесты зелёные.

### Волна 3 — Public hardening и наблюдаемость (M)

**3.1 Rate limiting в приложении (A-1)**
- **Что:** middleware с per-IP token bucket (отдельный, более строгий лимит — `POST /messages`); ответ 429 + код в каталог кодов. Источник IP — адрес соединения (`RemoteAddr`): заголовкам `X-Forwarded-For` не доверяем и ключи по ним не строим (D-02, без привязки к reverse proxy); следствие «за reverse proxy все клиенты видны как один адрес» отдельно фиксируется примечанием в `DEPLOY.md`.
- **Где:** `internal/api/middleware/`, `cmd/server/main.go`, `specs/contracts/http-api.md`, `specs/architecture/security-model.md`.
- **Acceptance:** тесты: превышение → 429; лимит восстанавливается; reverse proxy не требуется.

**3.2 Конфигурируемый CORS (A-3)**
- **Что:** по умолчанию заголовок не выдаётся (same-origin); `ALLOWED_ORIGINS` (csv) включает явный список; обновить конфиг-тесты.
- **Где:** `internal/api/middleware/cors.go`, `internal/config/config.go`, `specs/**`.
- **Acceptance:** тесты: пустой список → нет `Access-Control-Allow-Origin`; заданный origin → эхо совпадающего; чужой → нет заголовка.

**3.3 `http.MaxBytesReader` в `DecodeJSON` (A-4)**
- **Что:** лимит 64 KiB (максимальные легитимные тела < 10 КБ), корректный 4xx при превышении.
- **Где:** `internal/api/request.go`, `specs/contracts/http-api.md`.
- **Acceptance:** тест: тело 1 MiB → 413/400 по каталогу, память не растёт.

**3.4 Request-ID middleware**
- **Что:** идентификатор запроса в контексте и во всех slog-записях; возвращать в заголовке ответа.
- **Где:** `internal/api/middleware/`, логирование.
- **Acceptance:** одна строка лога на запрос содержит `request_id`; значение совпадает с заголовком.

**3.5 `/health/ready`**
- **Что:** проверка ping БД и доступности LiveKit; `/health` остаётся статическим liveness.
- **Где:** `cmd/server/main.go`, `specs/architecture/network-topology.md`, `DEPLOY.md`.
- **Acceptance:** при недоступной БД/LiveKit отвечает 503; при доступных — 200.

**3.6 `/metrics` Prometheus (D-06)**
- **Что:** счётчики запросов/ошибок по кодам, гистограмма latency, активные комнаты/участники/стримы, webhook-события и ошибки, cleanup-статистика.
- **Где:** новый `internal/api/middleware`/`internal/metrics`, `cmd/server/main.go`, `go.mod`.
- **Acceptance:** `/metrics` отдаёт метрики; тест на инкремент счётчиков; прямой `prometheus/client_golang` в `go.mod`.

**3.7 Документация эксплуатации**
- **Что:** что алертить (5xx-рейт, webhook-фолы, недоступность ready), обновить `network-topology.md`, `DEPLOY.md`; в `SECURITY.md` снять принятые риски (rate limiting, body limits, CORS), сохранив актуальные.
- **Где:** `DEPLOY.md`, `specs/architecture/security-model.md`, `SECURITY.md`.
- **Acceptance:** `internal/specdoc` тесты зелёные; «Known Risks» не содержат уже закрытых пунктов.

### Волна 4 — Продуктовые улучшения (по одной S–M каждая)

**4.1 Закрытие комнаты владельцем (A-14)**
- **Что:** `POST /rooms/{id}/close` (только владелец): `SetStatus('closed')`, завершение активного стрима через `EndActiveStream`, отключение участников через LiveKit `RemoveParticipant`.
- **Где:** `handlers/rooms.go`, `service/room.go`, `types/index.ts`, `api.ts`, `specs/contracts/http-api.md`, `specs/domains/rooms/**`.
- **Acceptance:** закрытая комната недоступна для join; `SetStatus` перестаёт быть мёртвым кодом; тесты на owner-check и идемпотентность.

**4.2 Пагинация истории чата на клиенте**
- **Что:** прокрутка вверх догружает страницы через существующие `limit/before`.
- **Где:** `web/src/hooks/useChat.ts`, UI чата.
- **Acceptance:** старые сообщения догружаются без дублей; скролл не «прыгает»; серверный контракт не меняется.

**4.3 Кик участника владельцем (D-07)**
- **Что:** эндпоинт/операция кика (владелец; не себя и не владельца): `RemoveParticipant` + запись в участники; расширить `moderation`-спеку.
- **Где:** `handlers/rooms.go`, `service/room.go`, `specs/domains/**/moderation*`, `types/index.ts`, `api.ts`.
- **Acceptance:** кикнутый участник удалён из LiveKit и из списка; повторный вход по тому же инвайту — по правилам домена (зафиксировать в спеке).

**4.4 Приглашение по ссылке (D-07)**
- **Что:** SPA разбирает `?token=`/`#token=` и подставляет инвайт; ручной ввод сохраняется. Требует изменения fixed decision в `product-scope.md` («raw token, not a URL»).
- **Где:** `web/src/**`, `specs/architecture/product-scope.md`, `specs/domains/rooms/**`.
- **Acceptance:** открытие ссылки ведёт на join с токеном; `product-scope.md` обновлён и `specdoc`-тесты зелёные.

**4.5 TTL LiveKit-токена → авто-rejoin (A-9, D-04)**
- **Что:** локальный эксперимент с коротким TTL (поведение livekit-client при реконнекте с истёкшим JWT); по результату — авто-rejoin в SPA при неустранимой ошибке соединения (endpoint rejoin уже есть); пересмотр TTL — только при необходимости; вывод зафиксировать в `contracts/livekit.md`.
- **Где:** `web/src/hooks/useLiveKitRoom.ts`, `specs/contracts/livekit.md`.
- **Acceptance:** описан результат эксперимента; при обрыве > TTL сессия восстанавливается без полной перезагрузки; спека содержит решение.

**4.6 Ошибки входа в UI — закрыто в 1.7** (см. волну 1)

---

## 5. Триггерные решения (вне роадмапа, D-08)

| Решение | Триггер срабатывания |
| --- | --- |
| SQLite → PostgreSQL | HA / вторая нода, throughput упирается в `SetMaxOpenConns(1)`, многокомнатная нагрузка |
| TURN-сервер | регулярные жалобы пользователей за симметричным NAT |
| Multi-node LiveKit | CPU/сеть одного узла (ориентир 50–200 пользователей по DEPLOY.md) или гео-разброс аудитории |
| Docker-compose локально | не делаем (решение D-08); `run.sh` — основной путь |

---

## 6. Ограничения обзора (что не проверено)

1. Поведение livekit-client при реконнекте с истёкшим токеном — не проверялось (задача 4.5, эксперимент).
2. `govulncheck` / `npm audit` не запускались — проверка уязвимостей входит в CI (1.1).
3. Нагрузочное поведение SQLite/LiveKit не тестировалось.
4. `DEPLOY.md` (40 КБ) вычитан по структуре, не построчно; `run.sh` и `deploy/config/*.yaml` приняты по спекам.
5. Частично прочитаны: `ChatPanel`/`VideoPanel`/`BroadcastControls` и миграции 001–003 (структура и инварианты подтверждены тестами).
