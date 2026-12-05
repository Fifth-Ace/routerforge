# RouterForge 1.1.0 Beta 1

Первое крупное обновление RouterForge после выхода стабильной версии 1.0.0.

В этом выпуске расширены возможности управления роутером, мониторинга, диагностики, восстановления конфигураций и автоматизации. Главным нововведением стал Server Manager — модуль для управления удалёнными серверами непосредственно из веб-интерфейса RouterForge.

## Новый модуль — Server Manager

Теперь RouterForge позволяет не только управлять роутером, но и работать с удалёнными серверами из единого интерфейса.

### Мониторинг серверов

- Единый каталог серверов и сетевых устройств.
- Поддержка нескольких способов подключения к одному устройству.
- Проверка доступности по ICMP, TCP, HTTP и HTTPS.
- Настраиваемый период автоматических проверок.
- Мониторинг загрузки процессора, оперативной памяти, накопителей, Swap и сетевого трафика при подключении RouterForge Server.
- Интерактивные графики с выбором периода, текущими, средними и пиковыми значениями.
- Отображение времени последнего успешного обновления данных.
- Раздельное отображение недоступных устройств, ошибок авторизации и устаревших показателей.

### Удалённый терминал

- Подключение к Linux-серверам по SSH непосредственно из браузера.
- Авторизация по паролю и SSH-ключу.
- Поддержка защищённых ключей.
- Проверка и сохранение доверенных ключей серверов.
- Интерактивный терминал с поддержкой консольных приложений.
- Работа с несколькими подключениями в единой рабочей области.

### Файловый менеджер

- Работа с удалённой файловой системой по SFTP.
- Однопанельный и двухпанельный режимы.
- Загрузка и скачивание файлов.
- Множественное выделение и поддерживаемые операции перетаскивания.
- Создание, переименование и удаление файлов.
- Просмотр и изменение прав доступа в пределах полномочий пользователя.
- Встроенный текстовый редактор.
- Проверка изменений файла перед сохранением.
- Создание резервной копии исходного файла перед сохранением изменений.

### Управление Reverse Proxy

- Обнаружение установленного программного обеспечения для обратного проксирования.
- Управление поддерживаемыми конфигурациями Nginx.
- Настройка HTTP и HTTPS, доменов, маршрутов и WebSocket.
- Использование существующих TLS-сертификатов.
- Предварительный просмотр изменений конфигурации.
- Проверка конфигурации перед применением.
- Механизм восстановления при ошибках.

### Управление программным обеспечением

- Просмотр установленного на сервере программного обеспечения.
- Определение версий и способов установки поддерживаемых приложений.
- Проверка доступных обновлений RouterForge Server.
- Управление совместимыми обновлениями RouterForge Server.
- Просмотр состояния поддерживаемых системных служб.
- История операций, их результаты и продолжительность.
- Просмотр доступных обновлений из локального каталога пакетов.
- Общий обзор обновлений ранее проверенных серверов.

## RouterForge Core

### Рабочее пространство

- Расширены возможности настройки главной страницы.
- Свободное размещение информационных карточек.
- Настраиваемые размеры карточек и плотность интерфейса.
- Закрепление отдельных элементов.
- Автоматическое выравнивание и компактное размещение.
- Улучшено отображение системных ресурсов и сетевой активности.
- Обновлены графики и визуальные компоненты.

### Объекты политик

- Добавлен централизованный каталог устройств, групп и списков доменов.
- Возможность повторного использования объектов в поддерживаемых модулях.
- Просмотр связей и зависимостей.
- Предварительный просмотр изменений.
- История сохранённых редакций.
- Управляемая синхронизация списков с поддерживаемыми модулями.
- Проверка конфликтов при изменении связанных объектов.

### Центр приложений

- Улучшено массовое обновление модулей.
- Повышена надёжность установки и проверки пакетов.
- Улучшено отображение текущего этапа обновления.
- Доработано восстановление интерфейса после обновления Core.
- Улучшена обработка ошибок пакетного менеджера.
- Снижена вероятность конфликтов между одновременными операциями установки и обновления.
- Доработано сохранение состояния компонентов при обновлении.

## Admin

### Восстановление конфигураций

- Расширен Центр восстановления.
- Просмотр доступных резервных копий и их содержимого.
- Восстановление поддерживаемых конфигураций и списков.
- Предварительный просмотр изменений перед восстановлением.
- Создание дополнительной резервной копии перед изменением данных.
- Поддержка зашифрованных резервных копий и внешних хранилищ.

### Диагностика

- Расширена информация о службах, процессах и установленных пакетах.
- Улучшено отображение зависимостей и состояния служб.
- Добавлена дополнительная информация о потреблении ресурсов.
- Доработано формирование диагностических архивов.
- Улучшена защита конфиденциальных данных при экспорте диагностики.

### Автоматизация

- Расширены возможности автоматизированного обслуживания.
- Добавлено управление поддерживаемыми действиями и правилами.
- Улучшено отображение результатов выполнения и ошибок.

## DNS

- Улучшено отображение состояния DNS-серверов.
- Более точное разделение актуальных и устаревших данных.
- Улучшено отображение задержек, ошибок и резервных подключений.
- Обновлены графики DNS-запросов.
- Повышена надёжность запуска модуля после установки и обновления.

## DNS Router

- Расширены возможности работы с общими объектами политик и списками доменов.
- Добавлена управляемая синхронизация связанных списков.
- Улучшена диагностика выбора правил и DNS-серверов.
- Возможность сравнения сохранённых конфигураций маршрутизации.
- Расширено отображение конфликтующих правил.
- Улучшена информация о состоянии списков и их обновлении.
- Доработана диагностика применённой конфигурации.
- Добавлены возможности восстановления поддерживаемых DNS-политик из резервных копий.
- Улучшена диагностика доверия к TLS-сертификатам.

## Monitoring

- Расширен журнал системных событий.
- Добавлено управление активными предупреждениями и инцидентами.
- Улучшено отслеживание возникновения и устранения проблем.
- Настраиваемые правила мониторинга.
- Расширена фильтрация событий.
- Добавлен мониторинг TLS-сертификатов поддерживаемых подключений.
- Улучшено отображение источников предупреждений и состояния наблюдений.

### Storage Doctor

- Расширенная статистика активности накопителей.
- Отображение скорости чтения и записи.
- Информация о нагрузке и задержках дисковых операций.
- История изменения свободного пространства.
- Оценка возможного исчерпания свободного пространства на основе наблюдений.

## Network Tools

- Расширена диагностика DNS, TCP, HTTP и ICMP.
- Добавлены отдельные проверки TLS-подключений.
- Улучшено отображение причин ошибок соединения.
- Расширена история результатов сетевой диагностики.
- Добавлены графики доступности, задержек и потерь пакетов.
- Улучшена работа с общими объектами политик.

## NFQWS Manager

- Интеграция с общим каталогом объектов политик.
- Управляемая синхронизация списков доменов.
- Расширены возможности резервного копирования и восстановления списков.
- Предварительный просмотр изменений.
- Дополнительная проверка конфликтов и состояния восстанавливаемых данных.
- Улучшения интерфейса редактора списков.

## Antiscan Manager, CrowdSec Manager и Port Access Manager

- Исправления совместимости с обновлённым механизмом управления пакетами.
- Повышена надёжность установки и обновления компонентов.

Основная функциональность и существующие настройки защитных модулей сохранены.

## Profiling

- Улучшено сохранение выбранного состояния профилирования при обновлении.
- Доработано взаимодействие с механизмом обновления Core.

## Общие улучшения

- Единый визуальный стиль информационных карточек и графиков.
- Улучшения русского и английского интерфейсов.
- Повышена согласованность отображения состояния компонентов.
- Доработаны обработка ошибок, диагностика и восстановление после нештатных ситуаций.
- Независимое версионирование компонентов RouterForge.

## Совместимость и ограничения

Для расширенного мониторинга и поддерживаемых операций управления программным обеспечением и Reverse Proxy требуется [RouterForge Server 1.1.0](https://github.com/Fifth-Ace/routerforge-server/releases/tag/v1.1.0).

SSH, SFTP и базовая диагностика доступны без установки RouterForge Server.

Управление конфигурациями Reverse Proxy поддерживается для Nginx. Caddy и HAProxy доступны для обнаружения и просмотра информации.

Установка и обновление системных пакетов на удалённых серверах через новый интерфейс временно ограничены режимом просмотра и предварительной проверки.

Автоматические обновления сторонних приложений и Docker-контейнеров не входят в этот выпуск.

Это предварительный выпуск RouterForge. Перед переходом рекомендуется создать резервные копии важных конфигураций.

---

# RouterForge 1.1.0 Beta 1 — English

The first major RouterForge update following the stable 1.0.0 release.

This release expands router management, monitoring, diagnostics, configuration recovery and automation. Its main addition is Server Manager, a module for managing remote servers directly from the RouterForge web interface.

## New module — Server Manager

RouterForge now brings router and remote server management together in one interface.

### Server monitoring

- A unified catalogue of servers and network devices.
- Multiple connection methods for the same device.
- ICMP, TCP, HTTP and HTTPS availability checks.
- Configurable automatic check intervals.
- CPU, memory, storage, swap and network traffic monitoring when RouterForge Server is connected.
- Interactive charts with selectable time ranges and current, average and peak values.
- Last successful data update timestamps.
- Separate indicators for unreachable devices, authentication errors and stale metrics.

### Remote terminal

- SSH access to Linux servers directly from the browser.
- Password and SSH key authentication.
- Support for passphrase-protected keys.
- Verification and storage of trusted server host keys.
- Interactive terminal with support for console applications.
- Multiple connections in a unified workspace.

### File manager

- Remote filesystem access over SFTP.
- Single-pane and dual-pane modes.
- File uploads and downloads.
- Multiple selection and supported drag-and-drop operations.
- File creation, renaming and deletion.
- Viewing and changing permissions within the user's authority.
- Built-in text editor.
- File change detection before saving.
- A backup of the original file before saving edits.

### Reverse proxy management

- Discovery of installed reverse proxy software.
- Management of supported Nginx configurations.
- HTTP and HTTPS, domains, routes and WebSocket configuration.
- Use of existing TLS certificates.
- Preview of configuration changes.
- Configuration validation before applying changes.
- Recovery mechanisms for failures.

### Software management

- Inventory of software installed on the server.
- Identification of versions and installation methods for supported applications.
- Available RouterForge Server update checks.
- Management of compatible RouterForge Server updates.
- Status of supported system services.
- Operation history, outcomes and duration.
- Available updates from the local package catalogue.
- An update overview for previously checked servers.

## RouterForge Core

### Workspace

- Expanded home page customisation.
- Freely positioned information cards.
- Adjustable card sizes and interface density.
- Pinning individual elements.
- Automatic alignment and compact layout.
- Improved system resource and network activity displays.
- Updated charts and visual components.

### Policy objects

- A central catalogue of devices, groups and domain lists.
- Reusable objects in supported modules.
- Relationships and dependency views.
- Change previews.
- Saved revision history.
- Controlled synchronisation of lists with supported modules.
- Conflict checks when editing linked objects.

### App Center

- Improved bulk module updates.
- More reliable package installation and verification.
- Improved update stage visibility.
- Improved interface recovery after Core updates.
- Better handling of package manager errors.
- Reduced risk of conflicts between simultaneous installation and update operations.
- Improved preservation of component state during updates.

## Admin

### Configuration recovery

- Expanded Recovery Center.
- Available backups and their contents can be inspected.
- Recovery of supported configurations and lists.
- Change previews before recovery.
- Additional backups before modifying data.
- Support for encrypted backups and external storage.

### Diagnostics

- Expanded information about services, processes and installed packages.
- Improved dependency and service status displays.
- Additional resource consumption details.
- Improved diagnostic bundle generation.
- Better protection of confidential information in diagnostic exports.

### Automation

- Expanded automated maintenance capabilities.
- Management of supported actions and rules.
- Improved presentation of execution results and errors.

## DNS

- Improved DNS server status presentation.
- Clearer distinction between current and stale data.
- Improved latency, error and fallback connection information.
- Updated DNS query charts.
- More reliable module startup after installation and updates.

## DNS Router

- Expanded support for shared policy objects and domain lists.
- Controlled synchronisation of linked lists.
- Improved diagnostics for rule and DNS server selection.
- Comparison of saved routing configurations.
- Expanded visibility of conflicting rules.
- Improved list status and update information.
- Improved diagnostics for the applied configuration.
- Recovery of supported DNS policies from backups.
- Improved TLS certificate trust diagnostics.

## Monitoring

- Expanded system event log.
- Active alert and incident management.
- Improved tracking of problem onset and resolution.
- Configurable monitoring rules.
- Expanded event filtering.
- TLS certificate monitoring for supported connections.
- Improved presentation of alert sources and observation state.

### Storage Doctor

- Expanded storage activity statistics.
- Read and write throughput.
- Disk operation load and latency information.
- Free space history.
- An estimate of potential free space exhaustion based on observations.

## Network Tools

- Expanded DNS, TCP, HTTP and ICMP diagnostics.
- Separate TLS connection checks.
- Improved connection failure details.
- Expanded network diagnostic history.
- Availability, latency and packet loss charts.
- Improved support for shared policy objects.

## NFQWS Manager

- Integration with the shared policy object catalogue.
- Controlled domain list synchronisation.
- Expanded list backup and recovery capabilities.
- Change previews.
- Additional conflict and recovery data checks.
- List editor interface improvements.

## Antiscan Manager, CrowdSec Manager and Port Access Manager

- Compatibility fixes for the updated package management mechanism.
- More reliable component installation and updates.

The main functionality and existing security module settings are preserved.

## Profiling

- Improved preservation of the selected profiling state during updates.
- Improved integration with Core updates.

## General improvements

- Consistent visual styling of information cards and charts.
- Russian and English interface improvements.
- More consistent component status presentation.
- Improved error handling, diagnostics and recovery after unexpected failures.
- Independent RouterForge component versioning.

## Compatibility and limitations

Extended monitoring and supported software and reverse proxy management operations require [RouterForge Server 1.1.0](https://github.com/Fifth-Ace/routerforge-server/releases/tag/v1.1.0).

SSH, SFTP and basic diagnostics are available without installing RouterForge Server.

Reverse proxy configuration management supports Nginx. Caddy and HAProxy are available for discovery and inspection.

System package installation and upgrades on remote servers through the new interface are temporarily limited to inspection and preview.

Automatic updates of third-party applications and Docker containers are outside this release.

This is a RouterForge prerelease. Back up important configurations before switching to it.
