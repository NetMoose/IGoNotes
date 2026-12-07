# Tasks

Реализация разрешена пользователем. Основание: `proposal.md`, `design.md`, `specs/note-search/spec.md`. Проверенные пункты отмечены ниже; доказательства и ограничения — в `implementation-log.md` и отчётах приёмки/производительности. Ручная и native приёмка не подменяется автоматическими тестами или кросс-компиляцией.

## 1. Грамматика и сопоставление

- [x] 1.1 Добавить backend parser ограниченной грамматики word/literal/AND с лимитами и escapes из design; проверить table tests для смешанных clauses, `%`, `_`, `OR`, кавычек, backslash, пустого ввода и ошибок синтаксиса.
- [x] 1.2 Реализовать единый matcher полного слова и буквальной подстроки без регистра; проверить русский/английский текст, `ё/е`, отсутствие морфологии, word boundaries, подстроку внутри слова, пробелы, пунктуацию, Unicode и CRLF.
- [x] 1.3 Реализовать поиск первого диапазона и bounded plain-text фрагмент с безопасными диапазонами подсветки; проверить earliest-clause/tie rules, несколько совпадений, emoji, HTML/Markdown и отсутствие изменения исходного текста.
- [x] 1.4 Подтвердить совместимость candidate case/token folding с matcher на фактической modernc FTS5; проверить differential tests против полного просмотра на Unicode, коротких и punctuation-only запросах и conservative fallback без false negatives.
- [x] 1.5 Описать грамматику, whole-word/literal различие, limits и примеры ошибок в соответствующих разделах `docs/user.md`/`docs/api.md` с site mirrors; проверить `go test ./internal/docs -count=1`.

## 2. Схема и поисковый repository

- [x] 2.1 Добавить следующую миграцию после текущей v5 для roots/documents/pass state и двух FTS5 external-content индексов с одной content-копией; проверить миграцию новой и существующей БД, доступность FTS5 и сохранность Git/Clipper rows и receipts.
- [x] 2.2 Реализовать root identity scope и persistent document ids, атомарные upsert/delete content+word+trigram и индексную ревизию; проверить commit/rollback, одинаковые пути в разных базах, замену корня и отсутствие двойного хранения body в FTS content-таблицах.
- [x] 2.3 Развязать search-кеш и полную замену таблицы дерева `notes`; проверить, что прежние BeginReplaceAll/SyncFS не очищают неизменённые FTS-записи и что переименование/забывание базы безопасно для aliases и пользовательских файлов.
- [x] 2.4 Реализовать bounded/keyset отбор кандидатов, короткий fallback и paging после финальной проверки; проверить запрос с тысячами кандидатов, ложные кандидаты до настоящих результатов, `%_` как текст, отмену и курсор другой ревизии.
- [x] 2.5 Документировать приватную content-копию, schema compatibility, размеры индексов и восстановление только кеша в `docs/developer.md`/`docs/user.md` с site mirrors; проверить docs test и отсутствие search-данных внутри баз.

## 3. Фоновая сверка и готовность

- [x] 3.1 Реализовать worker активной базы со state preparing/updating/ready/error, activation epoch и отменой; проверить controlled tests переключения/отмены и недоступность частичной выдачи без блокировки готовности редактора.
- [x] 3.2 Реализовать обход pinned root по прежним правилам видимости с чтением всех Markdown и сравнением SHA-256; проверить `.hidden.md`, hidden folders, assets, symlink/escape, изменение с прежними size/mtime и отсутствие повторной FTS-индексации неизменённых body.
- [x] 3.3 Добавить pass watermark/seen marks и удаление исчезнувших путей, обработку add/delete/rename; проверить события после watermark, rename каталога с потомками и удаление файла во время чтения.
- [x] 3.4 Добавить path versions/coalescing/catch-up событий, накопившихся во время чтения; проверить управляемые interleavings старого scan с новым save/delete/import и отсутствие неограниченной очереди копий текстов.
- [x] 3.5 Реализовать error/retry и restart после незавершённого pass без удаления основной БД; проверить unreadable/изменяющийся файл, SQL failure, shutdown и сохранность конфигурации, пользовательских файлов и Git/Clipper journal.
- [x] 3.6 Описать точки обнаружения внешних изменений, ограничения внешнего concurrent writer и состояния подготовки/обновления/ошибки в user/developer docs с mirrors; проверить docs test и соответствие описаний state tests.

## 4. Интеграция редактора и lifecycle базы

- [x] 4.1 Подключить startup worker после существующего local recovery и фоновую hash-сверку при открытии/переключении базы; проверить доступность дерева/редактора до конца FTS pass и запрет поиска по кешу до проверки.
- [x] 4.2 Добавить адресные события SaveNote/CreateNode/DeleteNode/RenameNode, включая каталоги, без полного FTS rebuild; проверить новое содержимое после save, удаления/переименования и отсутствие bulk-state для одной заметки.
- [x] 4.3 Сохранить семантику успешной файловой записи при отказе производного кеша; проверить success сохранения + явный search error вместо старой выдачи или повторной записи файла.
- [x] 4.4 Проверить root replacement, base rename/forget, повторное открытие и остановку приложения; контролируемые тесты должны доказать отсутствие публикации старого epoch и утечек goroutines/handles без ожиданий через фиксированное число Gosched.
- [x] 4.5 Обновить developer docs описанием hooks и lock order с mirrors; проверить docs test, отсутствие полного scan под DB transaction/lifecycle lock и сохранение single-connection pool.

## 5. Clipper и Git

- [x] 5.1 Подключить search hook после окончательной Clipper publication/receipt и успешного recovery, не меняя индекс дерева/receipt; проверить active/inactive base, replay, lost acknowledgement, ошибку FTS после receipt и сохранность текста/курсора открытой заметки.
- [x] 5.2 Исключить ещё неоднозначные journal-owned публикации из общего поискового обхода и снять ограничение после successful recovery/explicit abandon; проверить сценарии файла, уже появившегося на диске до receipt, без дубликатов и автоматического удаления файлов.
- [x] 5.3 Подключить bulk-state и адресные пути к локальной worktree publication до push; проверить add/edit/delete/rename, отсутствие rebuild при pure push и обновление поиска при успешном локальном применении с последующим failed push.
- [x] 5.4 Обработать Git conflict complete/abort/local recovery и uncertain path fallback на hash pass; проверить недоступность промежуточного индекса, восстановление ready по итоговому дереву и отсутствие переиндексации неизменённых текстов.
- [x] 5.5 Документировать local-vs-remote границу и независимость search failures от сохранений/receipts в developer/API docs с mirrors; проверить docs test и Git/Clipper integration tests этой группы.

## 6. Search API

- [x] 6.1 Добавить `/api/search/status` и `/api/search` с active-only scope, state/revision, validation, bounded pages и безопасными DTO/error codes; проверить HTTP contract tests, игнорирование/отклонение чужой базы и отсутствие абсолютных приватных путей/body в выдаче.
- [x] 6.2 Добавить `/api/search/locate` с безопасным чтением одной заметки, повторным matcher и revision-bound UTF-16 диапазоном; проверить changed/missing/no-match, ту же открытую заметку, symlink/escape и отсутствие устаревших координат.
- [x] 6.3 Добавить cancellation/deadlines/admission limits и ревизионную перепроверку перед ответом; проверить disconnect, superseded request, две независимые сессии, bulk-state во время query и отсутствие долгого удержания SQLite connection между порциями.
- [x] 6.4 Зафиксировать API, сортировку, пагинацию, escapes, лимиты и unavailable/error поведение в `docs/api.md` и mirrors; проверить DTO tests, отрицательные запросы и `go test ./internal/docs -count=1`.

## 7. Полноэкранный поиск и переходы

- [x] 7.1 Добавить `SearchWorkspace` и безопасный вход/выход в App по образцу settings; проверить название текущей базы, «Назад к заметкам», query/results/state views и порядок кнопок над деревом с настройками последними.
- [x] 7.2 Сохранить одно состояние текущего редактора при входе и восстановить текст/selection/scroll при возврате без выбора; проверить uploads/save failure, stale recovery, внешнее изменение, а также отсутствие сброса неизменённого документа и кеша всех заметок в браузере.
- [x] 7.3 Реализовать debounce/AbortController/generation guards, bounded страницы и сохранение query/list position в той же базе; проверить быстрый ввод, очистку/ошибку запроса, paging revision changes и base-switch responses.
- [x] 7.4 Добавить результат с именем, relative path и plain snippet с безопасной подсветкой; проверить HTML/YAML/code/URL, длинные пути, отсутствие raw HTML исполнения и доступность управления с клавиатуры.
- [x] 7.5 Подключить locate и переход к первому совпадению в edit mode, включая уже открытую заметку; проверить source UTF-16 -> CodeMirror CRLF mapping, emoji/кириллицу и changed/missing result без затирания прежней заметки.
- [ ] 7.6 Описать полноэкранный сценарий, возврат, сохранение запроса, первое совпадение и ограничения в user docs с mirrors; проверить frontend tests/docs test и ручную проверку фокуса, курсора/scroll и широкого/узкого окна.

## 8. Производительность и ограничение ресурсов

- [x] 8.1 Добавить воспроизводимый генератор изолированных профилей 1k/5k с seed, ожидаемыми попаданиями, короткими/длинными статьями, Unicode/CRLF/code/YAML/URL и отдельным 10 MiB документом; проверить manifest/hash и отсутствие обращений к пользовательским базам или глобальной конфигурации.
- [x] 8.2 Добавить измерительный сценарий cold/warm word/literal/short/broad/mixed searches, отмены и paging; проверить корректность результатов oracle, записать p50/p95, RSS delta и размеры content/индексов, не включая память генератора в процесс приложения.
- [x] 8.3 Измерить startup/hash refresh, unchanged pass, save, Clipper и Git-like batches при работающем редакторе; проверить число переиндексированных документов, latency сохранения и рост памяти относительно max document/page, а не суммы body.
- [x] 8.4 Создать performance report с OS/CPU/RAM/runtime/corpus и командами; сравнить с предложенными целями design (warm p95 200 ms, RSS delta 128 MiB на 5k), явно описать отклонения и отдельно short literals/first pass; проверить воспроизводимость и отделение измерений от целей и native UI evidence.

## 9. Сквозная приёмка и совместимость

- [x] 9.1 Пройти сценарии specs end-to-end: editor save, Clipper publication/recovery, Git pull + failed push, conflict complete/abort, external edits preserving metadata, restart и base switch; проверить совместно выдачу, состояние, оригинальные файлы и позицию редактора.
- [ ] 9.2 Выполнить native Linux/Windows/macOS и браузерную проверку нового поиска с безопасным переходом и ограниченной памятью; записать реальные версии и результаты, разделяя автоматические сценарии и ручные наблюдения, не объявлять отсутствующее выполнение успешным.
- [x] 9.3 На Node.js 24 выполнить `npm --prefix web ci`, `npm --prefix web run verify`, `make test`, `make test-git`, `make test-race`, `make vet`, `make verify`; проверить exit codes, docs mirrors, отсутствие регрессий и необходимости новых поисковых dependencies.
- [x] 9.4 Сопоставить delivered tests/report с каждым requirement/scenario, проверить миграцию/backup/recovery инструкции и `openspec validate add-note-search --strict`; завершение возможно только после объяснения всех непокрытых пунктов и review реализации.

## Состояние при архивировании — 2026-12-07

PR #13 влит в `develop` (merge `9bbe161`, проверенный head `bb11d69`); все 14 проверок CI завершились SUCCESS. Спецификация поиска синхронизирована в `openspec/specs/note-search/spec.md`. По прямому запросу пользователя change архивируется с сохранением двух незакрытых пунктов, без подмены отсутствующих наблюдений выполнением.

- 7.6: документация, frontend/docs tests и автоматический Chromium/Chrome прогон завершены; пользователь подтвердил исправленную навигацию и расположение заметки. Отдельный полный ручной прогон фокуса/курсора/scroll на широком/узком окне не детализирован.
- 9.2: native backend CI на Linux, Windows и macOS SUCCESS; браузерные сценарии Chromium/Chrome на Linux PASS. Vivaldi и native GUI-переходы на Windows/macOS не подтверждены. Нагрузочный отчёт относится только к измеренному Linux backend.

Итог учёта: 42/44 пункта выполнены, два пункта приёмки сохранены открытыми в архиве. Доказательства и подробные ограничения: `docs/superpowers/reports/2026-12-05-note-search-acceptance.md`.
