# Приёмка поиска заметок — 2026-12-05

Change: `add-note-search`; branch: `codex/add-note-search`. Проверки выполнялись на рабочем дереве, без релиза, merge или архивации change.

## Что подтверждено

- Реальная SQLite/FTS5: parser/matcher, Unicode differential candidates, атомарность двух external-content индексов, миграция v6, rollback, root scope, pruning, независимость дерева и файлов.
- Service/HTTP: hash reconciliation (включая прежние size/mtime), адресные save/create/delete/rename, недоступность частичного индекса, cancellation, смена физической базы, перенос той же базы, aliases/forget, повтор после ошибки, interrupted-pass restart и UTF-16 locate.
- Реальные локальные Git repositories/bare remotes: входящие create/edit/delete/rename опубликованы поиску до завершения push; rejected push не отменяет локальный результат. Проверены conflict complete/abort и local recovery. В name-only diff отключено rename detection, чтобы сохранять оба пути переименований.
- Реальные Clipper service/journal: подтверждённая и восстановленная публикация, inactive base, replay, lost receipt, explicit abandon; незавершённый импорт скрыт и от Search, и от Locate. Search SQL failure после receipt не меняет успешный receipt.
- Независимый review нашёл четыре ошибки (потерянные пути отменённого job, unfinished Locate, stale prefix delete против save, перенос корня). Для каждой сначала воспроизведён сбой, затем постоянная регрессия прошла с `-race`; повторный review не нашёл P1/P2 в исправлениях. Дополнительно исправлены deadline при ожидании SQLite и права Unix `0600` для DB/sidecars.

## Автоматические браузерные сценарии

Linux Mint 22.3. Фактические версии на дату этого прогона, не версии из прежней приёмки Clipper:

| Браузер | Версия | Результат |
| --- | --- | --- |
| Chromium | 158.0.8127.88 for Linux Mint | PASS, headless реального установленного бинарника |
| Google Chrome | 158.0.8127.107 | PASS, headless реального установленного бинарника |
| Vivaldi | 8.3.4191.52 stable; CDP engine 156.0.8078.143 | NOT VERIFIED: тестовый драйвер зависает при создании/инициализации вкладки |

Стенд запускает собранный Go-бинарник со встроенным frontend и временной базой. HOME изолирован bind mount через bubblewrap, профили браузеров временные. Итоговый прогон Chromium/Chrome использовал отдельный network namespace только с loopback; обращения к сети извне невозможны. Настройки и заметки пользователя не использовались. Vivaldi пробовали через pipe и CDP, headless и Xvfb; это ограничение текущего прогона автоматизации, не доказанная ошибка продукта. Оставшиеся процессы временного стенда остановлены.

Для Chromium/Chrome проверены:

1. Окно 1366×900: открыть заметку с CRLF/emoji, выделить символ в конце длинного документа, открыть поиск. Поле получает фокус.
2. Найти `"/API/NOTES"`: два ожидаемых результата; raw Markdown выводится обычным текстом, script в snippet не исполняется.
3. Вернуться без выбора: кнопка поиска получает фокус; после фокуса редактора совпадают полный документ, выделение и ненулевая прокрутка. Это проверяет реальный виртуализированный CodeMirror, а не только тестовый double.
4. Снова открыть поиск: запрос и ненулевая прокрутка списка сохранены, в том числе после промежуточного захода в настройки той же базы. Выбрать другую заметку: первое совпадение `/api/notes` выделено в edit mode. Переход завершается до передачи фокуса редактору.
5. Окно 390×844: горизонтального overflow нет; короткий литерал без попаданий и незакрытая кавычка показывают разные состояния. Снимок узкого окна дополнительно визуально проверен агентом.
6. Дописать `browserSavedMarker` в редакторе и открыть поиск: безопасный flush сохраняет текст, поиск возвращает эту заметку. Выбор уже открытой заметки выделяет маркер.

Во всех этих сценариях `pageerror` отсутствует. Машинные результаты: [browser-linux.json](note-search/browser-linux.json). Исправление прокрутки опирается на `EditorView.scrollSnapshot`; snapshot восстанавливается только для того же документа, чтобы не применять прежнюю позицию к новым данным.

## Матрица требований OpenSpec

Указаны существующие исполняемые тесты; названия без пути относятся к `internal/service/search*_test.go`. Табличные tests охватывают перечисленные варианты сценариев, а не только один пример.

| Requirement (все его scenarios) | Доказательства |
| --- | --- |
| Active-base saved-content scope | `TestSearchVisibilityAndMissingFileDuringRead`, `TestSearchClipperInactiveBaseAppearsOnlyAfterSwitch`, `TestSearchServiceHashRefreshTargetedSaveAndScope`, HTTP scope guards; frontend сохранение перед входом |
| Exact case-insensitive words | `internal/search/TestFind`, `TestCandidatesDifferentialSQLite` |
| Conjunctive query clauses | `TestParse`, `TestFind`, `TestCandidates`, фактическая SQLite differential suite |
| Literal quoted substrings | `TestFind`, `TestSearchServiceLocateLatestLiteralAndPaging`, source range/frontend tests и браузерный phrase/CRLF сценарий |
| Short and punctuation-only literals | matcher/candidate tests, реальные 1k/5k/10MiB oracle-профили с `"§§"`, `"λ"`, frontend short/no-hit |
| Query validation and empty state | `TestParse`, `TestParserLimitsInclusive`, `TestSearchHTTPContract`, `SearchWorkspace.test.js`, браузерная ошибка кавычек |
| Bounded results with source context | `TestSnippetBoundedAndPlain`, `TestRepeatedMatchesAndLongLiteralStayBounded`, repository paging, `TestSearchServiceFiltersCandidatesBeforePageLimit`, stale cursor tests, frontend paging/XSS |
| Hash-based reconciliation | `TestSearchServiceHashRefreshTargetedSaveAndScope`, `TestSearchServiceDirectoryRenameDelete`, нагрузочный unchanged revision |
| Targeted application mutations | save/create/delete/rename service tests, `TestSearchServiceCacheFailurePreservesSavedFile`, browser editor-save; save revision delta +1 в benchmark |
| Clipper publication and recovery integration | `TestSearchServiceClipperReceiptUpdatesActiveSearch`, `TestSearchClipperRecoveryReplayAndCacheFailure`, `TestSearchClipperInactiveBaseAppearsOnlyAfterSwitch`, unfinished/abandon/Locate regressions; frontend прежняя заметка остаётся mounted |
| Local Git change integration | `TestSearchGitIncomingChangesPublishedBeforeRejectedPush`, `TestSearchGitConflictCompleteAndAbort`, existing native Git startup recovery tests |
| Background availability states | `TestSearchSwitchCancelsBlockedPassWithoutBlockingEditor`, `TestSearchServiceSaveWinsOverStaleBackgroundRead`, workspace state tests и реальный startup/refresh benchmark |
| Concurrent indexing correctness | blocked read/save/delete/switch tests, `TestSearchServiceOverlappingDirectoryJobsRetainBothChanges`, `TestSearchPrefixDeletePreservesConcurrentSave`, `TestSearchRestartReconcilesCanceledPass` |
| Fullscreen search workspace | App/SearchWorkspace DOM tests и реальные Chromium/Chrome return/reopen scenarios |
| Safe search navigation | App save/stale guards, реальный `Editor.test.js` CodeMirror UTF-16/CRLF, latest/missing locate HTTP/service tests и браузерные first-match/same-note transitions |
| Bounded resource usage and cancellation | `TestSearchAdmissionWaitIsCancelable`, `TestSearchCancellationWhileWaitingForSQLiteDoesNotPoisonIndex`, query cancellation, frontend abort/generation tests, пагинация и RSS benchmark |
| Recoverable private search cache | cache-fault/retry/restart, `TestSearchUnreadableFileFailsClosedAndRetries`, migration/rollback/permissions tests, user/developer backup instructions |
| Representative performance verification | [Нагрузочный отчёт](2026-12-05-note-search-performance.md), компактные JSON 1000/5000/large, generator/oracle и CLI tests |

## Общие проверки

Node.js 24.20.0 / Go 1.26.0. Завершились с exit code **0**:

- `npm --prefix web ci`
- `npm --prefix web run verify` — 603 tests, 37 files, production frontend build
- `make test`
- `make test-git` — native Git, временные локальные remotes
- `make test-race`
- `make vet`
- `make verify`
- Финальные focused search/HTTP/repository checks с `-race`, docs mirrors, migration/permission tests; после full-suite отдельно повторён весь `^TestSearch` service/HTTP subset с регрессиями отмены Locate Put/Delete
- Кросс-компиляция service test binary: Windows/amd64, macOS/arm64
- `make all` — готовый `builds/igonotes`, без запуска на пользовательской базе
- `git diff --check`, `openspec validate add-note-search --strict`

Существующие предупреждения Vite о размере JS chunks и Modal test lifecycle не являются упавшими проверками. Новых поисковых dependencies не добавлено. Тестовые servers/browsers используют временные каталоги; внешние remotes для Git не требуются.

## Что не подтверждено этим прогоном

- Native Windows/macOS runtime и браузерная приёмка на этих ОС. Кросс-компиляция service test binaries под Windows/amd64 и macOS/arm64 подтверждает сборку, но не выполнение SQLite/файловых операций на этих ОС. Их должны подтвердить штатные native CI jobs после публикации ветки.
- Vivaldi: требуется успешный повтор автоматизации либо ручная проверка ниже. Отсутствие результата не помечено PASS.
- Ручная приёмка пользователем фокуса, курсора, прокрутки и удобства широкого/узкого окна. Автоматические проверки и визуальный просмотр агентом не подменяют пользовательское наблюдение.
- Benchmark измеряет Linux backend; он не измеряет суммарный RSS браузера, native GUI или настоящий Clipper HTTP/Git network latency. Профиль с одним файлом 10 MiB имеет RSS delta 136.54 MiB; основной 5k профиль — 26.52 MiB. Ограничения описаны в performance report.

## Короткая ручная проверка для каждого браузера

Используйте тестовую базу без личных данных. Повторите в Chromium, Chrome и Vivaldi; Windows/macOS — в доступных браузерах этих ОС. Установка расширения для проверки поиска не требуется.

1. Создать заметку и сохранить текст `Настройка /api/notes`, а на другой строке — `API notes` и `всё`. Переместить курсор в середину и прокрутить длинную заметку вниз.
   Должно быть: индикатор сохранения подтверждает сохранение.
2. Нажать лупу над деревом. Ввести `НАСТРОЙКА`.
   Должно быть: полноэкранный поиск показывает текущую базу и подходящую заметку с фрагментом.
3. Ввести `"/API/NOTES"`, затем `"api notes"`, затем `все`.
   Должно быть: первые два запроса находят разные буквальные фрагменты; последний не находит `всё` (если `все` отдельно нигде не написано).
4. Нажать «Назад к заметкам», ничего не выбирая.
   Должно быть: прежний текст и прокрутка сохранены; кнопка поиска в фокусе. Вернуть фокус редактору клавишей Tab или программным фокусом без клика в новое место: прежнее выделение/курсор сохраняется.
5. Снова открыть поиск, выбрать результат.
   Должно быть: заметка открывается в edit mode; первое совпадение выделено, редактор в фокусе. Повторить для уже открытой заметки.
6. Уменьшить окно примерно до 390 px, ввести незакрытую кавычку и затем исправить запрос.
   Должно быть: элементы не накладываются, доступна прокрутка, синтаксическая ошибка отличается от «Ничего не найдено».
7. Пока поиск открыт, изменить файл внешним редактором; вернуться и нажать обновление дерева. Открыть поиск повторно.
   Должно быть: во время сверки «Обновление поиска», затем выдача учитывает сохранённый файл. При выборе изменившегося результата нет перехода по старым координатам.

Полный пошаговый ручной прогон пока **PENDING**. Пользовательская проверка улучшенной навигации подтверждена отдельно ниже. На том этапе change ещё не был архивирован; неподтверждённые пункты ручной/native приёмки оставались открытыми. Итоговый статус приведён в разделе архивации ниже.


## Уточнение навигации по результатам — 2026-12-07

По замечанию пользователя дерево теперь раскрывает все родительские папки открытой заметки и прокручивает её строку в видимую область. Открытая заметка имеет постоянную подсветку и `aria-current=page`, независимо от выбранной для файловых операций папки. В заголовке редактора показан относительный путь с полным значением в tooltip. При повторном выборе уже открытой заметки из поиска вручную свёрнутые родители раскрываются снова. Если поисковая заметка отсутствует в прежнем снимке дерева, обновляется только дерево; повторное открытие или сохранение заметки этим не вызывается.

Проверки: frontend verify — **606 tests / 37 files PASS**, production build PASS, docs mirrors PASS. В настоящих Chromium и Chrome на временной базе проверены два уровня закрытых папок, видимость строки после прокрутки среди 100 файлов, повторный переход к той же заметке и сохранение фокуса/выделения первого совпадения в CodeMirror. Page errors отсутствуют; внешняя сеть отключена через network namespace. Машинные результаты: [tree-navigation-linux.json](note-search/tree-navigation-linux.json). Go-бинарник `builds/igonotes` пересобран. Нативные ограничения и неподтверждённая ручная приёмка из основного отчёта остаются открытыми.


## Пользовательская проверка — 2026-12-07

Пользователь подтвердил после проверки: «Проверил, теперь всё нормально» и запросил коммит изменений поиска. Это подтверждает приёмку исправленного перехода из поиска, раскрытия/подсветки дерева и отображения пути открытой заметки. Конкретный браузер, размеры окна и результаты Windows/macOS в этом сообщении не указаны; эти данные не выводятся из общего подтверждения и прежние native-пробелы остаются открытыми.


## Слияние и архивация — 2026-12-07

[PR #13](https://github.com/NetMoose/IGoNotes/pull/13) влит в `develop`: merge commit `9bbe161e57a0bf287a2ac639ba43b437e99951d6`, проверенный head `bb11d693655eafc388629ac73eb0ae2135be987e`. Все **14 проверок SUCCESS** в [push CI](https://github.com/NetMoose/IGoNotes/actions/runs/47761160084) и [PR CI](https://github.com/NetMoose/IGoNotes/actions/runs/47761165665): frontend, native Git Ubuntu/macOS/Windows, Windows application, race/vet/build и Web Clipper.

Это дополняет прежний локальный прогон: теперь native backend execution на Linux, Windows и macOS подтверждён CI, а не только кросс-компиляцией. Это не подтверждает GUI на Windows/macOS, Vivaldi или throughput/RSS на других машинах. Пользовательская приёмка поиска, навигации и исправленного предпросмотра сохранена в соответствующих разделах отчётов; подробный ручной wide/narrow план не объявляется выполненным по этим общим подтверждениям.

По запросу пользователя `add-note-search` переносится в `openspec/changes/archive/2026-12-07-add-note-search/`, а 18 требований и 44 сценария — в основную спецификацию `openspec/specs/note-search/spec.md`. Пункты 7.6 и 9.2 остаются незакрытыми в архивном tasks.md с точным описанием непроверенной части. Архивация не означает выполнения отсутствующих наблюдений.
