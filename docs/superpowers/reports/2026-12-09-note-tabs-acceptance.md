# Приёмка вкладок заметок — 2026-12-09

Change: `add-note-tabs`. Ветка: `codex/add-note-tabs`, реализация поверх `9643f85`. Пользовательские базы и профили браузеров не использовались: HTTP backend, SQLite, конфигурация, заметки и профили находятся в отдельных временных каталогах. Внешняя сеть отключена через network namespace.

## Реализованное поведение

- Одна вкладка на заметку; клик дерева заменяет активную обычную, контекстное открытие создаёт новую, повторное открытие активирует существующую.
- Закреплённые слева, не закрываются и не заменяются; редактирование/сохранение/undo доступны без открепления. Закрытие выбирает соседа справа, иначе слева; пустой набор допустим.
- Один editor view; отдельные сеансовые документ, undo, позиции и режимы. Неактивный preview не сохраняется в DOM. Закрытые/заменённые editor sessions освобождаются.
- Поиск во вкладке с биноклем и цветом; результаты используют существующую или последнюю обычную вкладку, иначе новую, и переходят к первому совпадению. Запрос, текущая страница и scroll сохраняются.
- SQLite snapshot на канонический корень базы: порядок/pinning/active/last ordinary/positions/modes/search. Markdown и undo не сериализуются. Уже открытые браузеры не получают живые изменения; последнее успешное изменение снимка определяет следующее восстановление.
- Глобальная настройка предупреждения: включено, порог 20; новое открытие сверх порога показывает исчезающее сообщение без запрета работы. Поиск не считается. Можно изменить порог или выключить предупреждение.

## Автоматические проверки

Node.js 24.20.0. Frontend: `npm --prefix web ci`, `npm --prefix web run verify` (тесты и production build). **655 тестов / 42 файла — PASS**, production build — PASS. Осталось прежнее предупреждение Vite о крупном bundle; новых ошибок компиляции нет.

Backend проверяется через `make test`, `make test-git`, `make test-race`, `make vet`, `make verify`. Frontend prerequisites `ui`/`ui-test` при Go-прогонах помечены make `-o`, так как они выполнены отдельным полным frontend verify; это не отключает Go/Git/race/vet/build проверки. Один длинный объединённый запуск прерван сигналом 143 в повторном race этапе verify; он не выдаётся за успешный. Финальный standalone verify выполнен отдельно и завершился exit 0.

Регрессии включают безопасные save/upload переходы и ошибки, late responses после switch, восстановление/повтор после storage failure, независимые histories, external revision reset, deleted pinned recovery, dirty active note при удалении другой вкладки, забывание/reconnect без старых tabs/undo, поиск после 32-й страницы, keyboard/context menus, порог 20/21 и native Unix filenames. Существующие Git/Clipper/search/docs проверки сохранены.

Статический независимый review выполнен; найденные значимые замечания исправлены с регрессионными проверками.

## Настоящие браузеры на Linux

Chromium и Chrome: Chromium engine **158.0.8127.107**, headless, не эмуляция jsdom. Прогоны используют встроенный frontend и настоящий Go backend. Широкое окно 1280×720, узкое 640×800; скриншот узкого окна просмотрен при разработке. Это автоматическая Linux-приёмка; пользовательскую ручную приёмку и GUI других ОС она не заменяет.

Проверены открытие/замена/reuse, закрепление и недоступное закрытие, редактирование закреплённой, context menus дерева, закрытие обычной, Home навигация, раскрытие дерева, поиск/locate, reload, backend restart, независимые базы, одновременные браузерные процессы без live sync, настройки и уведомление, ленивое восстановление и preview cleanup. В итоговых успешных прогонах page errors отсутствовали.

Vivaldi **8.3.4191.52 stable**: автоматический запуск выполнен, создание страницы через Playwright зависло до открытия приложения. Завершены только подтверждённые временные процессы теста. Это ограничение автоматизации, **не PASS** и не установленная ошибка вкладок. Ручная приёмка подтверждена пользователем 2026-12-09. Это отдельное пользовательское подтверждение; результат автоматизации остаётся неподтверждённым. Версия 8.3.4191.52 зафиксирована при автоматической попытке, отдельно версия ручного прогона не сообщалась.

## Ресурсные измерения

Синтетическая база: 50 Markdown-файлов, **2 160 074 байта** суммарно, два длинных текста, включая inline data URL около 1.4 MiB (однопиксельный PNG с padding). Это проверяет обработку длинного Markdown/URL, а не нагрузку декодирования большой фотографии. Реальные пользовательские заметки не требуются.

Для 20/21/50 восстановленных вкладок каждый раз выполнен **один GET содержимого активной заметки**. После последовательного посещения всех вкладок — **один `.cm-editor`**, без скрытого предпросмотра предыдущей заметки. Все числа ниже — локальные наблюдения, не SLA.

| Браузер | Вкладки | JS heap после restore, MiB | После посещения, MiB | Median переключения, ms | Max, ms |
|---|---:|---:|---:|---:|---:|
| Chromium | 20 | 16.1 | 20.7 | 66.7 | 67.6 |
| Chromium | 21 | 23.0 | 24.3 | 66.7 | 67.7 |
| Chromium | 50 | 20.5 | 20.2 | 66.6 | 68.0 |
| Chrome | 20 | 23.3 | 23.9 | 66.5 | 69.0 |
| Chrome | 21 | 16.1 | 21.3 | 66.7 | 76.2 |
| Chrome | 50 | 23.5 | 20.3 | 66.7 | 68.4 |

Точные машинные значения: `note-tabs/chrome.json` и `note-tabs/chromium.json`.

JS heap берётся из доступного `performance.memory`, без принудительного GC; это не общий RSS браузера и не точный размер editor cache. Колебания GC объясняют меньшую память после посещения в отдельных случаях. Время измерено вокруг Playwright click и ожидания готовой вкладки, включает HTTP и overhead автоматизации. Во время измеряемых переключений Chromium не зарегистрировал long tasks; Chrome зарегистрировал одну задачу длительностью 50 ms в профиле 21 вкладки, в остальных профилях — ни одной. Первое открытие тяжёлого документа и построение preview не входят в эти switch timings. Общего потолка памяти и гарантии отсутствия фризов для любых файлов нет.

## Воспроизведение

Скрипт: `scripts/acceptance-note-tabs.cjs`, Playwright из уже имеющегося `extensions/webclipper/node_modules/playwright-core`. Он намеренно требует marker из изолированного HOME и не должен запускаться с обычным пользовательским HOME.

Из корня репозитория после frontend build:

```bash
GOCACHE=/tmp/igonotes-tabs-gocache go build -o /tmp/igonotes-tabs-api ./cmd/api
RUN_DIR=$(mktemp -d /tmp/igonotes-tabs-run.XXXXXX)
mkdir -p "$RUN_DIR/home"
touch "$RUN_DIR/home/.igonotes-tabs-isolated"
cp "$(command -v node)" "$RUN_DIR/node"
IGONOTES_TABS_RUN_ROOT="$RUN_DIR/data" bwrap \
  --bind / / --dev /dev --unshare-pid --die-with-parent --proc /proc \
  --bind "$RUN_DIR/home" /home/netmoose \
  --ro-bind "$PWD" "$PWD" --unshare-net \
  "$RUN_DIR/node" scripts/acceptance-note-tabs.cjs /usr/bin/chromium
```

Для Chrome последний аргумент — `/opt/google/chrome/chrome`. Скрипт также запускает отдельный Chrome-процесс для проверки отсутствия live sync; ожидает его по этому пути. Backend порт 19876 существует только внутри отдельной сети. Сервер завершается в finally; namespace завершает оставшиеся процессы, watchdog ограничивает зависший сценарий. Скрипт создаёт только синтетические файлы. Сохранить `$RUN_DIR/data/smoke.json` перед очисткой временного каталога.

## Ручная приёмка — подтверждена пользователем

Пользователь 2026-12-09 сообщил: «Ручную приемку подтверждаю». На основании этого подтверждения закрыта задача 7.2. Ниже сохранён согласованный перечень ручных проверок; автоматические результаты не подменяют пользовательское подтверждение.

1. В Vivaldi открыть тестовую базу: проверить открытие здесь/в новой вкладке, reuse, pin/unpin, edit/save закреплённой и закрытие обычной.
2. Открыть поиск, выбрать результат, вернуться в поиск: запрос и список остаются; дерево раскрывается на выбранной заметке.
3. Перезагрузить страницу и перезапустить тестовый backend: восстановятся набор, активная вкладка, позиции и режим. Undo после перезапуска не восстанавливается.
4. В настройках «Вкладки» поставить порог 2, открыть третью новую заметку: она откроется, появится временное уведомление. Отключить предупреждение и повторить с ещё одной заметкой.
5. Проверить субъективное удобство и системные сочетания клавиш в обычных окнах Chromium/Chrome/Vivaldi, включая узкую ширину и переполнение полосы. Автоматические результаты не записаны как пользовательское подтверждение.

## Сопоставление контрактов с проверками

| Контракт | Доказательства |
|---|---|
| Unique note tabs and opening rules | note-tabs.test.js, App.test.js, браузерный скрипт open/replace/reuse |
| Pinning and stable groups | note-tabs.test.js, TabBar.test.js, pinned edit/save и disabled close в браузере |
| Closing and empty workspace | модель + App.test.js, закрытие через context menu/крестик |
| Safe tab transitions | App.test.js: save/upload failures, scoped late responses, stale recovery |
| Per-note editing state | Editor.test.js, App.test.js с настоящим CodeMirror, browser reload selection/preview mode |
| Active note tree visibility | NotesWorkspace.test.js, App.test.js, actual tree highlighting |
| Persistent per-base workspace | repository/service/handler tests, reload/restart/two-base browser scenarios |
| Snapshot persistence without live browser synchronization | workspace-writer.test.js, App pagehide/retry tests, два независимых Chrome-процесса |
| Filesystem and base lifecycle reconciliation | service lifecycle tests, App rename/delete/refresh/Git/reconnect regressions |
| Soft configurable tab warning | preferences component, model и App fake-timer tests, actual threshold 2/settings scenario |
| Single active editor and lazy rendering | Editor/cleanup tests, 20/21/50 counts и actual preview removal |
| Accessible tab controls | TabBar keyboard/context/focus/resize tests, Home и узкий viewport в браузере; обычные GUI-сочетания остаются ручной проверкой |
| Search workspace tab | SearchWorkspace.test.js, App search/settings tests, browser query/page reload |
| Safe search navigation | App locate/save/stale tests и actual first match; сохранённая страница >32 проверена отдельно |

Задача 7.2 закрыта по прямому пользовательскому подтверждению ручной приёмки от 2026-12-09; автоматизация Vivaldi не объявляется успешной.

## Итоговые результаты

- `npm --prefix web ci` — PASS; Node.js 24.20.0.
- `npm --prefix web run verify` — PASS, 655 тестов / 42 файла и production build.
- `make test` — PASS; `make test-git` — PASS с обязательным native Git.
- `make test-race`, `make vet` — PASS.
- Финальный standalone `make -o ui -o ui-test verify` — **exit 0**: все Go tests, полный race (service 264.385 s) и vet. Frontend prerequisites выполнены отдельно; первый прерванный combined verify не учитывается как успех.
- `make -o ui all` — PASS; обновлён локальный `builds/igonotes`. Запущенное пользовательское приложение/сервис не перезапускались.
- `go test ./internal/docs -count=1`, `openspec validate add-note-tabs --strict`, `git diff --check`, `node --check scripts/acceptance-note-tabs.cjs` — PASS.
- Chromium/Chrome: воспроизводимый скрипт завершился успешно, включая две базы, два независимых браузера, reload/restart/selection/mode и измерения 20/21/50 вкладок. Тестовые серверы завершены.
- Задачи: **33/33**. Задача 7.2 закрыта после подтверждения пользователем ручной приёмки 2026-12-09. Функциональная реализация готова. По явному запросу пользователя от 2026-12-09 change архивирован в `openspec/changes/archive/2026-12-09-add-note-tabs/` с первоначально открытой задачей 7.2; после пользовательского подтверждения она отмечена выполненной. Основные спецификации синхронизированы.
