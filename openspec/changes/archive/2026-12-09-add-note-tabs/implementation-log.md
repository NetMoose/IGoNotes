# Implementation log — add-note-tabs

## 2026-12-09

- Реализация ведётся в `codex/add-note-tabs` поверх planning commit `9643f85`, без автоматического commit/push/PR.
- Добавлены migration 7, приватные snapshots/preference API с привязкой к открытию базы, модель вкладок и интерфейс, независимые состояния документов при одном editor view, поиск в служебной вкладке и предупреждение с порогом 20.
- Сохранены revision-based save, uploads, stale recovery, ограничения Git, Clipper и отображение положения заметки в дереве.
- RED→GREEN проверки покрыли отсутствующий snapshot writer, API/migration, независимые editor states, восстановление поиска, закрытие при ошибке save, потерю dirty text при удалении неактивной вкладки, resize активной вкладки, повторное использование откреплённой вкладки, страницу поиска за пределами 32 cursors и неизменённый pagehide snapshot.
- Независимый review исправлен: restore/navigation races, unsafe retry, base-generation guards, missing-note ghost, forgotten-base session caches, native Unix filenames. Регрессии добавлены; стиль и общеархитектурный refactor вне scope не выполнялись.
- Решение: полные неизменившиеся снимки не отправляются повторно, особенно на pagehide, чтобы reload второго браузера не перезаписывал более свежий набор первого. Очередь остаётся последовательной и объединяет ожидающие изменения; pagehide — best effort, без гарантии последних миллисекунд после аварии.
- Решение: поиск сохраняет абсолютный номер страницы отдельно от ограниченной истории 32 continuation cursors. В текущем workspace поиск держит одну ограниченную страницу скрытой при активации заметки, без активных запросов; после remount/restart выполняется актуальный запрос с восстановлением страницы.
- Решение: проверка workspace-путей использует тот же native relative path контракт, что заметки. Windows drive/UNC и traversal отклоняются на соответствующей ОС; допустимые Unix имена с двоеточием/обратной косой чертой не отключают persistence всего набора.

## Evidence

Итоговые проверки, измерения, воспроизведение и оставшаяся ручная приёмка перечислены в `docs/superpowers/reports/2026-12-09-note-tabs-acceptance.md`. Checkbox отмечается только по фактическим результатам; Vivaldi не считается проверенным по результатам Chromium/Chrome.

## Итог проверки

655 frontend tests / 42 files, production build, Go tests, mandatory native Git integration, race, vet и standalone make verify — PASS. Local builds/igonotes обновлён. Chromium/Chrome 158.0.8127.107 прошли настоящую изолированную приёмку и измерения 20/21/50 вкладок. 32/33 задач завершены; 7.2 остаётся открытой до Vivaldi manual acceptance. Реализация не закоммичена и change не архивирован.

## Архивация — 2026-12-09

По явному запросу пользователя change перенесён в `openspec/changes/archive/2026-12-09-add-note-tabs/`, основные specs `note-tabs` и `note-search` синхронизированы. Открытая задача 7.2 по Vivaldi сохранена без фиктивной отметки выполнения; 32/33 задач завершены. Пользователь запросил commit и push реализации вместе с архивацией.
