# archive-stt

Разметка урока: главы (чтение, объяснение, вопрос-ответ, прочее) и абзацы транскрипта на временной оси урока.
Go, один статический бинарник; данные — SQLite и JSON-файлы.
По `uid` урока из kmedia сервис получает от ai-trns слова со временем и спикеров, собирает разметку,
хранит её и отдаёт публично — для kmedia и других клиентов.
План и модель: `work-strategy/pitches/lesson-markup.md`.

## Как устроено

```
скрипт на сервере / по SSH-туннелю                         kmedia, браузер, поиск
        │ POST /cus/{uid}/markup                                        │ GET (https)
        ▼                                                          ▼
archive-stt  (ai-tools :8770)  ◀──── только GET ──── Angie: https://ai-tools.kab.info/archive-stt/
   │  1. MDB: юнит и файлы урока, выверенные субтитры (VTT до 2027); kmedia: транскрипт (doc2html)
   │  2. ai-trns POST /jobs            → слова (SRT)          — пропускается, если есть VTT: SRT из него
   │  3. ai-trns POST /diarize/words   → слова со временем (?format=json) + абзацы: спикер, reading (?format=paragraphs)
   │  4. сборка разметки (markup/), запись в ARCHIVE_STT_DATA_DIR
   ▼
ai-trns (ai-tools :8766, GPU)          MDB (Postgres, только чтение)
```

- **ai-trns** (GPU, только по HTTP): слова с таймкодами и спикеры. Больше ничего оттуда не берётся.
  Две задачи на урок: `POST /jobs` (слова → SRT) и `POST /diarize/words` (SRT + `uid`). Результат второй берём
  в двух форматах: `?format=json` — слова, время каждого выровнено по аудио (CTC); `?format=paragraphs` — абзацы
  со спикером (`Rav` / `Reader` / `SPEAKER_NN`, подпись `הרב / קריין / תלמיד`) и флагом `reading`; источники
  урока ai-trns находит сам по `uid`.
- **Слова из VTT.** Если у урока в MDB есть субтитры (`insert_type = subtitles`) на языке аудио, созданные до
  2027 года (выверены людьми, на них дообучают модель), — слова берутся из них: VTT → SRT → сразу
  `/diarize/words`, без `/jobs`; запуск `words_source = vtt`, `vtt_file_uid`. Время каждого слова всё равно
  выравнивается по аудио. В части VTT иврит сохранён в визуальном порядке (`.שלום`): ведущая `.,!?:;` переносится
  в конец строки. Ошибка MDB или CDN → `502`, пустой VTT → STT.
- **archive-stt** (здесь): юнит и файлы урока из MDB (как их отдаёт API kmedia: юнит и файлы публичные —
  `secure = 0`, `published`, файлы не удалены), цепочка задач, сборка разметки, хранение и отдача.
  Ответ ai-trns сохраняется сразу — слова (`words/`) и диаризация (таблица `diarization`: абзацы
  `?format=paragraphs` без текста и слов): там задачи удаляются через несколько дней, а разметку можно
  пересобрать без GPU. Слова абзаца — слова его отрезка времени; текст абзацев не хранится, документ без
  транскрипта получает его из слов при отдаче.
- Аудио — оригинальная запись урока (файл с `_o_` в имени); её язык — язык урока, если `language` не задан.
  Транскрипт — текстовый файл kmedia на том же языке (`tamlil` или без типа, не PDF), через archive-unzip `doc2html`.
  Берётся при сборке (конец запуска, rebuild), а не при старте — самый новый; его файл записывается в ревизию
  (`segmentation.data.transcript`), документ называет его. Не получен в конце запуска — ревизия по аудио, запуск
  не падает (потом — rebuild); не получен при rebuild — `502`.
- Запуск движется опросом: при каждом чтении и фоновым циклом раз в `server.tick` (10 с).
  Недоступность ai-trns не валит запуск — следующая попытка на следующем тике. Один запуск на урок одновременно.

| Код | |
|---|---|
| `main.go`, `cmd/` | команды (cobra) и настройки (viper): `server`, `config`, `health`, `backup`, `version` |
| `mdb/`, `subtitles/` | MDB (только чтение): выверенные VTT урока; VTT → SRT |
| `api/` | HTTP API (`net/http`), права на запуск, CORS |
| `pipeline/` | запуск: kmedia → задача слов → задача спикеров → сборка → запись |
| `markup/` | разметка из абзацев ai-trns и (если есть) размеченного транскрипта; выравнивание (`textdiff.go`); документ |
| `aitrns/`, `kmedia/` | клиенты ai-trns и kmedia: юниты и файлы — из MDB (`kmedia/mdb.go`), doc2html, CDN |
| `store/`, `migrations/` | SQLite и файлы слов; схема БД — миграции goose (`migrations/sqlite/`) |
| `models/`, `common/` | типы данных и константы (роли, статусы) |

## Документ разметки

`GET /cus/{uid}/markup`:
```json
{
  "version": 2, "uid": "5JBUHZoo", "original_language": "he", "language": "he",
  "media":        {"file_uid": "1lb9IZdV", "duration_s": 4710},
  "transcript":   {"file_uid": "..."},
  "run":          {"id": "...", "created": "...", "words_source": "stt", "stt_model": "whisper_trainer@<sha>",
                   "batch": "peimot-all", "source": "transcript"},
  "segmentation": {"rev": 1, "source": "auto", "created": "..."},
  "paragraphs":   [{"i": 0, "start": 0.47, "end": 23.21, "speaker": "reader"}],
  "chapters":     [{"type": "reading", "title": "...", "start": 28.0, "end": 661.0, "p_start": 1, "p_end": 1}],
  "stats":        {}
}
```
- Время — секунды медиафайла `media.file_uid`.
- `original_language` — язык оригинальной записи урока (файл с `_o_` в имени); `language` — язык файла, по
  которому построена разметка (по умолчанию оригинал).
- `paragraphs[].i`, `chapters[].p_start / p_end` — индекс `<p>` в HTML транскрипта (`doc2html`, те абзацы, что
  показывает kmedia). Без транскрипта (`run.source = "audio"`, `transcript = null`) — индекс абзаца ai-trns,
  и тогда у абзаца есть `text`.
- `speaker` — код роли: `rav` / `rabash` (записи Рабаша) / `reader` / `student` / `host1` / `host2` (ведущие урока,
  в котором проигрывают запись прежнего урока, «(מוקלט מתאריך …)»; по порядку появления) или `null`; подпись рисует клиент.
- `segmentation` — ревизия абзацев и глав. Текущая — последняя `human` / `migrated`, если есть, иначе последняя
  `auto`; `?rev=N` — конкретная. Каждый запуск пишет новую ревизию `auto`.
- Типы глав: `reading` (чтение источника; `title` — объявление чтеца как есть), `commentary` (Рав после чтения),
  `qa` (вопрос ученика, уточнения и ответы Рава; `title` — вопрос), `other` (начало, объявления).
  Неизвестный тип клиент показывает как `other`.
- С транскриптом главы берутся из его пометок (`קריין:`, `שאלה:`, `תלמיד:`); транскрипт без пометок не
  используется — разметка строится по аудио.
- Не размечается (намеренно): номер пункта источника, место в документе-источнике, семинары.

## API

| | | |
|---|---|---|
| `POST` | `/cus/{uid}/markup?language=&force=false` | запуск, `202` + запуск. `language` — по умолчанию язык оригинала. С `ARCHIVE_STT_API_KEYS` нужен `X-API-Key`, без них — только с самого сервера (`127.0.0.1`), иначе `403` |
| `POST` | `/cus/{uid}/rebuild?run=` | новая ревизия `auto` из сохранённых слов и диаризации запуска (`run`; по умолчанию последний готовый, у которого они есть) и транскрипта kmedia **сейчас**, без ai-trns. `201`; `200` и `unchanged: true` — то же, что последняя `auto` этого запуска, ревизия не пишется. Ответ: `rev`, `current` (ручная ревизия остаётся текущей), `source`, `transcript`, `stats`. `404` нет готового запуска, `409` у запуска нет слов / диаризации или он не готов, `502` kmedia или транскрипт не получен (из аудио молча не пересобирается). Доступ — как у запуска |
| `POST` | `/cus/{uid}/speakers?run=&batch=` | только спикеры заново (в ai-trns новые образцы голосов) на сохранённых словах запуска (`run`; по умолчанию последний готовый), без STT: слова со временем уходят в ai-trns (`/diarize/words`, поле `words`), их время не пересчитывается (нужен ai-trns с веткой `diarize-timed-words`). Новый запуск `kind: speakers`, `202`; у него файл, источник слов и `stt_model` того запуска, `data.words_run` — его id. Идущий запуск возвращается как есть. `404` нет готового запуска, `409` у него нет слов. Доступ — как у запуска |
| `GET` | `/cus/{uid}/markup?rev=` | документ разметки, публично (CORS `*`, кэш 5 мин); `404`, пока нет готового запуска |
| `GET` | `/cus/{uid}/timecode?lang=` | время каждого слова транскрипта текущей ревизии: `paragraphs[p][w]` — начало `w`-го слова (через пробелы) `p`-го `<p>` `doc2html`; плюс `transcript`, `media`, `run_id`, `rev`. Публично, как `/markup`. `404` — нет разметки, транскрипта или другой язык (переводы — этап 5). Заменяет `archive-unzip /time_code` |
| `GET` | `/cus/{uid}/locate?q=&lang=` | где и когда фрагменты текста урока (подсветка поиска kmedia): транскрипта, без него — распознанных слов (их индексирует поиск, см. `/content`): `q=<первые слова>\|<последние слова>\|<число слов>` (конец и число — необязательно; по 5 слов, как `srchstart`/`srchend` kmedia), до 20 `q`. Ответ: `results` в том же порядке — `found` (`exact` / `fuzzy` / пусто — не найден), `start`, `end`, `p`, `w` (первое слово, как в `/timecode`; без транскрипта — `null`), `chapter` (глава в момент `start`). Точный поиск слов (нормализация: огласовки, пунктуация, регистр, `ё`), иначе нечёткий; из нескольких мест — пара начала и конца с расстоянием ближе к числу слов. Публично, кэш 5 мин; `404` — нет разметки (на этом языке) |
| `GET` | `/cus/{uid}/text?at=` \| `?from=&to=`, `&lang=` | текст урока в момент или на участке (до 15 мин): `words` `[{t, s, e, p?, w?}]` — слова транскрипта (`p`, `w` — как в `/timecode`), без транскрипта — распознанные (`source`: `transcript` / `audio`); `paragraphs` и `chapters` текущей ревизии там. Для `at` — одно слово, абзац и глава. Публично; `404` — нет разметки |
| `GET` | `/cus/{uid}/find?q=&lang=&limit=10` | где в уроке звучит фраза: `results` `[{start, end, score, source, context, p?, w?, paragraph, chapter}]`, лучшие первыми (`score` — доля слов фразы, 1 — точно). Ищет в транскрипте, не нашлось или его нет — в распознанных словах (нечётко: ошибки STT). Публично; `404` — нет разметки |
| `GET` | `/cus/{uid}/segments?lang=&rev=&target_words=300&max_words=450&status=` | урок, нарезанный по смыслу для векторного индекса (archive-backend, `semantic_search`): `segments` `[{n, type, title, titles?, context, start, end, p_start, p_end, speakers, words, part, parts, text, annotations, replay?}]`. Единица — глава; подряд идущие вопросы одного студента (голос диаризации) и объяснения к одному чтению собираются целыми главами до `target_words`, длинные режутся окнами абзацев с перекрытием в абзац; `context` — заголовок чтения, за которым идёт сегмент. Текст — слова транскрипта (выравнивание), без него — распознанные (`source`). `annotations` — аннотации урока любого вида (клипы, рисунки, …), пересекающие сегмент, без `data`, с долей времени сегмента (`share`); `status` — как у `/annotations` (по умолчанию `accepted`, другие — с ключом / с этого хоста). `replay` — участки прежних уроков, которые здесь проигрываются (`recorded`: урок из записи; `rav_clip`: клип Рава, `source` и `source_start`): их текст — того урока. Считается при запросе, ничего не хранится. Публично, кэш 5 мин; `404` — нет разметки (на этом языке, этой ревизии). Подробно — `TASK-segments.md` |
| `GET` | `/cus?lang=` | content units (уроки, клипы и др.), у текущей ревизии которых нет транскрипта (текст — распознанные слова): `[{uid, language}]`; без `lang` — все языки. Для индексатора поиска (archive-backend). Публично |
| `GET` | `/cus/{uid}/content?lang=` | распознанные слова урока простым текстом (`text/plain`): абзацы текущей ревизии через пустую строку, как текст абзацев в `/markup` без транскрипта. archive-backend кладёт его в `content` документа урока, если у урока нет транскрипта на этом языке. Публично; `404` — нет разметки |
| `GET` | `/cus/{uid}/annotations?kind=&status=&from=&to=` | аннотации урока (клипы и др.) с текстами по языкам, по времени: `[{id, kind, file_uid, start, end, source, status, needs_review, origin, rev, data, texts: {lang: {title, description}}}]`. Публично — только `accepted`; `status` (через запятую или `all`) иначе — с ключом / с этого хоста (`403`). `from`/`to` — пересекающие промежуток |
| `PUT` | `/cus/{uid}/annotations/auto` | записать автоаннотацию (`{kind, file_uid, start, end, origin, needs_review, data, texts}`): та же (вид + `origin`) заменяется, пока её не трогал человек → `201`/`200` `{result: created/updated/unchanged/kept, annotation}`. С ключом / с этого хоста |
| `GET` | `/annotations?origin=&kind=&status=&from=&to=` | аннотации, сделанные из `origin`, во всех уроках: клип `mdb:<uid юнита>` → где он; остальное — как выше |
| `GET` | `/annotations/{id}`, `/annotations/{id}/revisions` | одна аннотация; история её состояний. Не `accepted` — `404`, кроме как с ключом / с этого хоста |
| `GET` | `/cus/{uid}/runs` | запуски урока, новые первыми |
| `GET` | `/cus/{uid}/runs/latest`, `/cus/{uid}/runs/{id}` | запуск: `kind`, `file_uid`, `words_source`, `data.stt_model` (кто распознал: `whisper_trainer[@<sha>]` или локальная модель ai-trns `whisper-large-v3-turbo-hebrew-kabbalah-ct2`), `data.batch`, `status` `pending` (`stage`: `words` → `speakers`) → `ready` / `failed` (`error`), задачи ai-trns |
| `GET` | `/health` | |

Ошибки запуска: `400` неверный `uid`/`language`, `404` нет такого урока в kmedia, `422` нет оригинальной записи,
язык не распознаётся или нет аудио на этом языке, `502` kmedia или ai-trns не ответили. `force=true` — запустить
заново, даже если идёт.

## Хранилище

`data.dir` (`ARCHIVE_STT_DATA_DIR`) — база; файлы `words/` и `align/` — в `files.dir` (`ARCHIVE_STT_FILES_DIR`), если он задан, иначе там же. Ничего не удаляется:

| | |
|---|---|
| `archive-stt.db` | SQLite: `run` (запуски: файл, стадия, статус, задачи ai-trns), `diarization` (абзацы ai-trns запуска без текста: `speaker`, `label`, `reading`, `start`, `end`) и `segmentation` (ревизии абзацев и глав, без текста). Схема — миграции goose в `migrations/sqlite/`, применяются при старте, версия в `goose_db_version`; новое изменение — следующий номер с `-- +goose Up` и `-- +goose Down`, применённые не правятся |
| `words/<file_uid>/<run>.json` | слова медиафайла: `{"words": [{word, start, end}]}` — неизменяемый слой; со `diarization` — вход для пересборки |
| `align/<transcript_file_uid>/<run>.json` | слова транскрипта на словах запуска: для каждого `<p>` `doc2html` — его слова (через пробелы) с временем (`{t, s, e, m}`, `m`: `eq` / `sub` / нет — время из промежутка); для поиска. Пишется при сборке и пересборке |

Бэкап базы на ходу: `archive-stt backup <файл>` — `VACUUM INTO` с соединения только для чтения (сервер не
останавливается), проверка копии (`quick_check`), затем атомарная замена файла. `words/` и `align/` в него не
входят: файлы только добавляются.

## Доступ

- **Чтение** — публично через Angie: `https://ai-tools.kab.info/archive-stt/cus/<uid>/markup`. Прокси пропускает
  только `GET` (`limit_except GET`), `POST` снаружи → `403`.
- **Запуск** — без ключей только с самого сервера: скриптом на ai-tools или по SSH-туннелю
  (`ssh -N -L 8771:127.0.0.1:8770 <сервер>`, затем `POST http://127.0.0.1:8771/cus/<uid>/markup`).
  Если когда-нибудь задать `ARCHIVE_STT_API_KEYS` (`имя:ключ,…`), запуск будет по `X-API-Key` откуда угодно —
  и с самого сервера тоже только с ключом.

## Настройки

`config.toml` в рабочем каталоге (`-c` — другой файл; шаблон — `archive-stt config`) и/или переменные окружения:
ключ `ai-trns.url` = `ARCHIVE_STT_AI_TRNS_URL`. На сервере — только переменные (`.env.example`).

| Ключ | по умолчанию | |
|---|---|---|
| `server.bind-address` | `:8770` | |
| `server.api-keys` | пусто | кто может запускать, `имя:ключ,…`; пусто — только с сервера |
| `server.tick` | `10s` | как часто двигать идущие запуски |
| `server.log-level` | `info` | `debug` / `info` / `warn` / `error` |
| `ai-trns.url` | `http://127.0.0.1:8766` | |
| `ai-trns.key` | | сервисный ключ ai-trns (его `AI_TRNS_API_KEYS`, имя `archive-stt`) |
| `ai-trns.timeout` | `60s` | |
| `kmedia.url` | `https://kabbalahmedia.info` | только транскрипт (`/assets/api/doc2html`) |
| `kmedia.cdn-url` | `https://cdn.kabbalahmedia.info` | аудио для ai-trns (хост должен быть в его `AI_TRNS_ALLOWED_URL_HOSTS`) |
| `kmedia.timeout` | `30s` | |
| `mdb.url` | пусто | MDB только для чтения (`postgres://…`): юниты и их файлы, выверенные субтитры урока. **Обязателен** для `server` (без него не стартует); команды без него падают, как только им нужен юнит |
| `data.dir` | `./data` | база (SQLite) |
| `files.dir` | пусто | файлы `words/` и `align/` отдельно от базы (в Docker — `/assets/stt`); пусто — `data.dir` |

## Локальный запуск

Go — версия из `go.mod` (`go 1.27.4`); более старый `go` сам скачает нужный toolchain.
```bash
make test                       # go vet + go test -race
go run . config > config.toml   # ключ ai-trns и т. п.
go run . server
curl -X POST 'http://127.0.0.1:8770/cus/5JBUHZoo/markup'
```
Нужен VPN (ai-trns во внутренней сети).

## Docker

Образ `ghcr.io/bnei-baruch/archive-stt:gh_<N>` (пока в GHCR: `bneibaruch/archive_stt` в Docker Hub ещё не заведён): статический бинарник на `distroless/static` (пользователь `nonroot`, 65532)
и статический ffmpeg; проверка здоровья — `archive-stt health` (при старте каждые 2 с, потом каждые 30 с).
Работает в [archive-docker](https://github.com/Bnei-Baruch/archive-docker) (`docker-compose-stt.yml`), рядом с
archive-backend:

| | volume | в контейнере |
|---|---|---|
| база (SQLite) | `stt_db` — свой | `/db` (`data.dir`) |
| `words/`, `align/` | `assets` — общий; nginx его раздаёт, `/assets/stt/` закрыт | `/assets/stt` (`files.dir`) |
| копии базы | `stt_backup` — свой (не общий `backup`: тот уходит на «чемоданы») | `/backup` |

Каталог `stt` в общем томе `assets` принадлежит 65532, его заводит деплой; свои тома получают этого владельца из образа. Рестарты, пересоздание контейнера и
`docker compose down` данные не трогают (`down -v` — трогает). Разовые команды — внутри контейнера, с localhost
(запуск без ключей разрешён):
```bash
cd /root/archive-docker
dc="docker compose -f docker-compose.yml -f docker-compose-stt.yml"
$dc logs -f archive_stt
$dc exec -T archive_stt /archive-stt backup /backup/manual.db
$dc exec -T archive_stt /archive-stt clips - < clips-pairs.txt
```

## Сервер

Хосты архива (staging, production), каталог `/root/archive-docker`; адреса — в секретах организации
`ARCHIVE_HOST_STAGING` / `ARCHIVE_HOST_PRODUCTION`. Настройки сервиса — в `.env` archive-docker (`ARCHIVE_STT_*`),
MDB — локальная `postgres_mdb`, транскрипты (`doc2html`) — локальный `assets_api` через nginx (`http://nginx`), ai-trns — по сети (ai-tools `:8766`); лимиты контейнера — 4 ГБ и 2 CPU.

До переезда сервис работает и на ai-tools, как раньше: бинарник `/home/archive-stt/bin/archive-stt`, настройки
`/home/archive-stt/archive-stt.env`, данные `/var/lib/archive-stt`, systemd `archive-stt`
(`scripts/archive-stt.service`), прокси — Angie на `ngx.kab.info` (`/archive-stt/`, только GET). Из CI туда больше
не деплоится.

## Деплой

**GitHub Actions** (`.github/workflows/ci-cd.yml`):
- push и pull request — тесты;
- push в master — ещё образ `ghcr.io/bnei-baruch/archive-stt:gh_<N>` и `:latest` (GHCR, приватный пакет); **ничего не
  деплоится**;
- Actions → CI/CD → Run workflow (любая ветка) → `staging` / `production` — тесты, образ `gh_<N>` и деплой на этот
  хост: каталог `stt` в общем `assets` → копия базы работающим контейнером в свой том (`pre-deploy-*.db`, последние 3; новый образ
  может её мигрировать) → свои строки в `.env` (ниже) → `pull`, `up -d --no-deps archive_stt` → ждём
  `healthy` до 2 минут (иначе — лог и ошибка) → `nginx -s reload` → `/archive-stt/health` через nginx.

Образ пушится встроенным токеном прогона (`packages: write`); хост скачивает приватный пакет, войдя в ghcr.io токеном
прогона только на время pull, во временном конфиге. Секреты организации — те же, что у archive-my и archive-backend:
`ARCHIVE_HOST_STAGING` / `_PRODUCTION`, `BBDEPLOYMENT_SSH_PRIVATE_KEY`, `SSH_PROXY_HOST`, `SSH_PROXY_USERNAME`.

Настройки сервиса: деплой пишет в `.env` archive-docker `ARCHIVE_STT_IMAGE` (реестр образа),
`ARCHIVE_STT_VERSION=gh_<N>` и секреты GitHub Environment того же имени (`staging` / `production`, Settings →
Environments): `ARCHIVE_STT_AI_TRNS_URL` (ai-trns, как его видит этот хост) и `ARCHIVE_STT_AI_TRNS_KEY`. Остальные строки `.env` не трогаются; эти, поправленные на хосте руками,
следующий деплой перепишет. Прочие настройки — в `docker-compose-stt.yml` (MDB — `postgres_mdb` с
`MDB_USER`/`MDB_PASSWORD` из `.env`) и умолчания кода.

**Откат** — на хосте: прежний `ARCHIVE_STT_VERSION` в `.env` и `$dc up -d --no-deps archive_stt`. Если новый образ
мигрировал базу, а старый с новой схемой не работает — сначала вернуть копию `pre-deploy-*.db` в `/db`
(контейнер остановлен).

## Массовый запуск

`archive-stt markup` — запуск разметки на сервере по списку uid, по `--parallel` штук одновременно (по умолчанию 1),
ожидание каждого до `ready` / `failed` и списки прошедших и упавших. Запускается с мака, нужен VPN.

```bash
go build -o archive-stt .
./archive-stt markup 5JBUHZoo                    # один урок
./archive-stt markup clips.txt                   # файл: uid в строке (после TAB — что угодно, # — комментарий)
... | ./archive-stt markup -                     # stdin
./archive-stt markup --dry-run clips.txt         # что будет запущено; ничего не запускает и не пишет
./archive-stt markup markup-failed.txt           # повторить упавшие
```

**Туннель.** Сервис принимает запуск только с самого сервера, поэтому команда сама открывает
`ssh -N -L 8771:127.0.0.1:8770 <сервер>` и закрывает его в конце. Сервер — `--ssh root@<ai-tools>`, или `markup.ssh`
в `config.toml`, или `ARCHIVE_STT_MARKUP_SSH`. `--no-ssh --url http://127.0.0.1:8770` — без туннеля (на самом сервере
или с локальным сервисом).

**Проверки перед запуском:**
1. uid есть в `markup-ok.txt` → пропуск, без запросов к серверу.
2. Сервер: разметка уже готова → в `markup-ok.txt`, не запускается; запуск уже идёт → ждём его.
3. Ответ на запуск: `404` (нет такого юнита в kmedia), `422` (нет аудио), прочее → в `markup-failed.txt`.

`--force` отключает 1 и 2 и запускает заново. `--redo-stt` — запустить заново готовые уроки, у которых слова из STT
(готовые по VTT пропускаются, список ok не пропускает): сервер возьмёт VTT, если он есть. Давать ему уроки с VTT:
```sql
SELECT DISTINCT cu.uid FROM files f JOIN content_units cu ON cu.id = f.content_unit_id
WHERE f.properties->>'insert_type' = 'subtitles' AND f.language = 'he'
  AND f.published AND f.secure = 0 AND f.removed_at IS NULL AND f.created_at < '2027-01-01';
```

**Пересборка** (`--rebuild`): без запусков и GPU, `POST /cus/{uid}/rebuild` по каждому уроку — после смены
алгоритма сборки или транскрипта в kmedia. Списки — `rebuild-ok.txt` / `rebuild-failed.txt`.
```bash
./archive-stt markup --rebuild markup-ok.txt      # все готовые
```

**Только спикеры** (`--redo-speakers`): в ai-trns новые образцы голосов (например, `Rabash/`) — по каждому
уроку `POST /cus/{uid}/speakers`: задача спикеров на словах последнего готового запуска, без STT (GPU — только
диаризация). Списки — `speakers-ok.txt` / `speakers-failed.txt`.
```bash
./archive-stt markup --redo-speakers rabash.txt
```

**Списки** (в текущей папке, не в git): `markup-ok.txt` — прошедшие, uid в строке, дописывается;
`markup-failed.txt` — упавшие, `uid<TAB>ошибка`, uid уходит оттуда, когда позже проходит. В конце — прошедшие и
упавшие этого запуска и сколько всего в каждом списке; код выхода `1`, если что-то упало.

**Остановка.** Ctrl+C — новые не запускаются, начатые дожидаются. Второй Ctrl+C — выход сразу; начатые
доработают на сервере, следующий запуск их подхватит (проверка 2). Сетевая ошибка (VPN, туннель) не прерывает:
повтор через `--poll`.

| | |
|---|---|
| `--language` | язык аудио (по умолчанию — язык оригинала урока) |
| `--parallel 1` | одновременно на сервере (GPU общий с ai-trns и live-трансляцией) |
| `--poll 20s` | между проверками статуса |
| `--dry-run`, `--force` | только показать / заново, даже если готово |
| `--redo-stt` | заново готовые по STT (сервер возьмёт VTT) |
| `--redo-speakers` | только спикеры заново на сохранённых словах, без STT |
| `--rebuild` | пересобрать из сохранённых слов, без запусков |
| `--ssh`, `--port 8771` | туннель |
| `--no-ssh`, `--url` | без туннеля |
| `--ok`, `--failed` | другие файлы списков (по умолчанию `markup-*.txt`, с `--rebuild` — `rebuild-*.txt`, с `--redo-speakers` — `speakers-*.txt`) |
| `--batch` | имя процесса в запусках (`run.data.batch`; по умолчанию — имя файла списка без `.txt`, для uid и stdin — нет) |

Список юнитов из MDB — пока скрипт `local/mdb_units.py` (не в git, описание — `local/README.md`).
