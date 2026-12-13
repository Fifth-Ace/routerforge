# RouterForge 1.1.0 Beta 2

Второй предварительный выпуск RouterForge 1.1.0 посвящён расширению возможностей резервного копирования и восстановления, повышению надёжности работы модулей, развитию сетевой диагностики и подготовке к изменениям механизмов авторизации KeeneticOS.

## Admin — Backup Center 2.0

Полностью переработан центр резервного копирования и восстановления.

### Резервное копирование

- Полное резервное копирование окружения Entware.
- Поддержка резервного копирования стороннего программного обеспечения.
- Выборочное резервное копирование файлов, каталогов и конфигураций.
- Новый формат резервных копий RouterForge Full File (RFF V2).
- Потоковое сжатие Zstandard.
- Три профиля сжатия: быстрый, сбалансированный и максимальный.
- Опциональное шифрование AES-256-GCM.
- Проверка целостности резервных копий.
- Импорт и экспорт архивов через веб-интерфейс.
- Отображение текущего этапа и прогресса операций.

### Хранилища

- Поддержка сетевых хранилищ NAS по протоколам SMB 2/3.
- Встроенный SMB-клиент без необходимости предварительного монтирования сетевого ресурса.
- Поддержка внешних USB-накопителей.
- Управление профилями хранилищ.
- Отображение доступного пространства и количества резервных копий.
- Единый каталог локальных и внешних резервных копий.
- Проверка целостности архивов после передачи во внешнее хранилище.

### Восстановление

- Полное восстановление существующего окружения Entware из резервной копии.
- Выборочное восстановление файлов и конфигураций.
- Предварительная проверка содержимого архивов.
- Поддержка восстановления отсутствующих файлов и каталогов.
- Независимый механизм выполнения операций восстановления.
- Проверка восстановленных данных перед активацией.
- Поддержка отката и продолжения прерванных операций.
- Раздельное отображение результатов восстановления данных и запуска служб.
- Подготовка сменного накопителя с использованием отдельной утилиты восстановления.

### Автоматизация

- Автоматическое создание резервных копий по расписанию.
- Настраиваемые интервалы и время выполнения.
- Выбор хранилища для каждого задания.
- Настраиваемое количество сохраняемых резервных копий.
- Автоматическая ротация проверенных архивов.
- Возможность запуска заданий вручную.
- История операций резервного копирования.

### Интерфейс

- Полностью переработанный интерфейс центра резервного копирования.
- Упрощённые сценарии создания и восстановления копий.
- Объединение управления архивами и хранилищами.
- Улучшенное отображение результатов и ошибок.
- Переработанный раздел дополнительных инструментов.
- Снято прежнее ограничение на количество файлов в снимке конфигурации.

## RouterForge Core

### Интеграция с KeeneticOS

- Добавлен единый механизм взаимодействия модулей RouterForge с нативным API KeeneticOS.
- Поддержка авторизации с использованием токенов доступа.
- Автоматическое создание собственного токена RouterForge.
- Возможность использования токена, созданного пользователем.
- Централизованное управление авторизацией.
- Проверка доступности нативного API.
- Отображение состояния подключения и источника токена.
- Использование обновлённого токена без перезапуска поддерживаемых модулей.
- Защищённое локальное хранение токена.
- Сохранена совместимость с прошивками, не требующими токеновой авторизации.

Новый механизм предназначен для подготовки RouterForge к дальнейшим изменениям системы авторизации KeeneticOS.

### Центр приложений

- Упрощён интерфейс установки, обновления и удаления компонентов.
- Улучшено отображение прогресса операций.
- Доработан переход между каналами обновлений.
- Улучшена обработка ошибок пакетного менеджера.
- Повышена надёжность обновления модулей и RouterForge Core.
- Разделены состояния установки пакетов и работоспособности служб.
- Улучшено сохранение состояния компонентов при обновлении.

### Объекты политик

- Упрощено управление общими объектами политик.
- Улучшена работа с нативными списками.
- Доработан выбор связанных объектов.
- Упрощено сохранение изменений.

### Настройки

Полностью переработан интерфейс настроек RouterForge.

- Единое оформление всех разделов.
- Обновлены системные информационные карточки.
- Унифицированы элементы управления, кнопки и индикаторы состояния.
- Добавлены настройки интеграции с KeeneticOS.
- Улучшена адаптация интерфейса под различные размеры экрана.
- Сохранена поддержка пользовательских тем, цветовых акцентов и параметров оформления.

## DNS Manager

- Расширены инструменты диагностики DNS-соединений.
- Добавлено сравнительное тестирование DNS-серверов.
- Отображение минимальной, средней и максимальной задержки, а также p95.
- Расширена диагностика работы DNS через политики подключения.
- Улучшена диагностика доступности DNS-серверов.
- Переработано отображение результатов проверок.
- Улучшен интерфейс управления DNS.
- Добавлена поддержка централизованной токеновой авторизации KeeneticOS.
- Повышена надёжность обновления модуля.

## DNS Router

- Расширена диагностика политик подключения.
- Добавлен аудит DNS-политик.
- Добавлена диагностика NAT64.
- Улучшено отображение состояния DNS-серверов и маршрутизации.
- Расширена информация о применяемых правилах.
- Переработан интерфейс диагностики.
- Улучшена совместимость визуальных компонентов с общим стилем RouterForge.
- Исправления стабильности и отображения интерфейса.

## Monitoring

### Мониторинг накопителей

- Расширена история активности накопителей.
- Улучшено отображение операций чтения и записи.
- Расширена диагностика состояния хранилищ.
- Добавлены дополнительные сведения о сетевых хранилищах.
- Улучшен анализ изменений показателей накопителей.

### Сетевой мониторинг

- Расширена история сетевой активности.
- Улучшена детализация сетевых показателей.
- Доработано отображение истории наблюдений.

### События и уведомления

- Переработан интерфейс системных событий.
- Объединены связанные инструменты мониторинга в единую рабочую область.
- Улучшено отображение предупреждений и инцидентов.
- Расширена интеграция с инструментами сетевой диагностики.
- Улучшено отображение состояния TLS-сертификатов.
- Доработана система уведомлений.

## Network Tools

### Network Doctor

Новый комплексный инструмент сетевой диагностики.

- Диагностика сетевых подключений непосредственно с роутера.
- Поддержка распределённой диагностики через подключённые серверы.
- Сравнение результатов проверок из разных точек сети.
- Комплексная диагностика DNS, TCP, HTTP, HTTPS и TLS.
- Расширенное отображение причин ошибок подключения.
- Быстрая и расширенная диагностика.
- Интеграция с системой уведомлений RouterForge.

### Анализ сетевой активности

- Расширены возможности анализа сетевых соединений.
- Добавлена история наблюдений за соединениями.
- Расширена диагностика таблицы Conntrack.
- Улучшено отображение сетевых потоков.
- Добавлены дополнительные аналитические представления.
- Переработан интерфейс сетевых инструментов.

## NFQWS Manager

- Добавлена поддержка централизованной токеновой авторизации KeeneticOS.
- Обновлён механизм получения информации о политиках подключения.
- Сохранена совместимость с существующими конфигурациями.

## Server Manager

- Добавлена поддержка распределённой сетевой диагностики.
- Интеграция с Network Doctor.
- Расширены возможности выполнения удалённых диагностических проверок.
- Улучшена надёжность обновления модуля.
- Доработано взаимодействие с механизмом управления пакетами.

## Profiling

- Улучшена совместимость с обновлённым механизмом управления пакетами.

## Общие улучшения

- Повышена надёжность установки и обновления компонентов.
- Расширены механизмы проверки целостности данных.
- Улучшена обработка ошибок и восстановление после нештатных ситуаций.
- Обновлены используемые программные зависимости.
- Улучшена защита конфиденциальных данных.
- Унифицировано оформление интерфейса.
- Улучшены русский и английский интерфейсы.
- Сохранено независимое версионирование компонентов RouterForge.

## Совместимость и ограничения

RouterForge 1.1.0 Beta 2 является предварительным выпуском.

Для расширенного мониторинга и поддерживаемых операций управления удалёнными серверами используется RouterForge Server.

Перед обновлением рекомендуется создать резервные копии важных конфигураций и сохранить их вне накопителя Entware.

Полностью автоматическое восстановление на чистый накопитель непосредственно средствами роутера без предварительной подготовки Entware пока не поддерживается.

Существующие настройки и функциональность Antiscan Manager, CrowdSec Manager и Port Access Manager сохранены.

---

# RouterForge 1.1.0 Beta 2 — English

The second pre-release of RouterForge 1.1.0 focuses on expanding backup and recovery capabilities, improving module reliability, advancing network diagnostics, and preparing for changes to KeeneticOS authentication mechanisms.

## Admin — Backup Center 2.0

The Backup and Recovery Center has been completely redesigned.

### Backup

- Full backup of the Entware environment.
- Support for third-party software backups.
- Selective backup of files, directories, and configurations.
- New RouterForge Full File backup format (RFF V2).
- Streaming Zstandard compression.
- Three compression profiles: Fast, Balanced, and Maximum.
- Optional AES-256-GCM encryption.
- Backup integrity verification.
- Archive import and export through the web interface.
- Real-time operation stage and progress indicators.

### Storage

- Support for NAS devices over SMB 2/3.
- Built-in SMB client without requiring network shares to be mounted beforehand.
- Support for external USB storage devices.
- Storage profile management.
- Available storage space and backup count indicators.
- Unified catalogue of local and external backups.
- Archive integrity verification after transfer to external storage.

### Recovery

- Full restoration of an existing Entware environment from a backup.
- Selective restoration of files and configurations.
- Archive content verification before recovery.
- Support for restoring missing files and directories.
- Independent recovery execution mechanism.
- Verification of restored data before activation.
- Support for rollback and resuming interrupted operations.
- Separate reporting of data restoration and service startup results.
- Replacement drive preparation using a standalone recovery utility.

### Automation

- Scheduled automatic backups.
- Configurable execution intervals and times.
- Storage selection for individual backup jobs.
- Configurable backup retention.
- Automatic rotation of verified archives.
- Manual execution of scheduled jobs.
- Backup operation history.

### Interface

- Completely redesigned Backup Center interface.
- Simplified backup and recovery workflows.
- Unified archive and storage management.
- Improved presentation of operation results and errors.
- Redesigned additional tools section.
- Removed the previous file count limit for configuration snapshots.

## RouterForge Core

### KeeneticOS Integration

- Introduced a unified mechanism for RouterForge modules to communicate with the native KeeneticOS API.
- Support for access token authentication.
- Automatic generation of a dedicated RouterForge token.
- Support for user-generated access tokens.
- Centralised authentication management.
- Native API availability checks.
- Connection status and token source indicators.
- Updated tokens can be used without restarting supported modules.
- Protected local token storage.
- Backward compatibility with firmware versions that do not require token authentication.

The new mechanism prepares RouterForge for future changes to KeeneticOS authentication.

### App Center

- Simplified component installation, update, and removal workflows.
- Improved operation progress indicators.
- Improved transitions between update channels.
- Better package manager error handling.
- Improved reliability of module and RouterForge Core updates.
- Separate indicators for package installation and service health.
- Improved preservation of component state during updates.

### Policy Objects

- Simplified management of shared policy objects.
- Improved support for native lists.
- Improved selection of related objects.
- Simplified saving of changes.

### Settings

The RouterForge settings interface has been completely redesigned.

- Consistent styling across all settings sections.
- Updated system information cards.
- Unified controls, buttons, and status indicators.
- Added KeeneticOS integration settings.
- Improved responsive layouts for different screen sizes.
- Preserved support for custom themes, accent colours, and appearance settings.

## DNS Manager

- Expanded DNS connection diagnostic capabilities.
- Added comparative DNS server benchmarking.
- Minimum, average, maximum, and p95 latency measurements.
- Expanded diagnostics for DNS connections through connection policies.
- Improved DNS server availability diagnostics.
- Redesigned diagnostic result presentation.
- Improved DNS management interface.
- Support for centralised KeeneticOS token authentication.
- Improved module update reliability.

## DNS Router

- Expanded connection policy diagnostics.
- Added DNS policy auditing.
- Added NAT64 diagnostics.
- Improved DNS server and routing status indicators.
- Expanded information about applied rules.
- Redesigned diagnostics interface.
- Improved consistency with the shared RouterForge visual style.
- Stability and interface rendering fixes.

## Monitoring

### Storage Monitoring

- Expanded storage activity history.
- Improved presentation of read and write operations.
- Expanded storage health diagnostics.
- Additional information about network storage.
- Improved analysis of changes in storage metrics.

### Network Monitoring

- Expanded network activity history.
- More detailed network metrics.
- Improved presentation of historical observations.

### Events and Notifications

- Redesigned system events interface.
- Consolidated related monitoring tools into a unified workspace.
- Improved presentation of alerts and incidents.
- Expanded integration with network diagnostic tools.
- Improved TLS certificate status indicators.
- Improved notification system.

## Network Tools

### Network Doctor

A new comprehensive network diagnostic tool.

- Network connection diagnostics directly from the router.
- Distributed diagnostics through connected servers.
- Comparison of diagnostic results from different network locations.
- Comprehensive DNS, TCP, HTTP, HTTPS, and TLS diagnostics.
- More detailed connection failure information.
- Quick and advanced diagnostic modes.
- Integration with the RouterForge notification system.

### Network Activity Analysis

- Expanded network connection analysis capabilities.
- Added connection observation history.
- Expanded Conntrack table diagnostics.
- Improved network flow visualisation.
- Additional analytical views.
- Redesigned network tools interface.

## NFQWS Manager

- Support for centralised KeeneticOS token authentication.
- Updated connection policy discovery mechanism.
- Preserved compatibility with existing configurations.

## Server Manager

- Support for distributed network diagnostics.
- Integration with Network Doctor.
- Expanded remote diagnostic capabilities.
- Improved module update reliability.
- Improved integration with the package management mechanism.

## Profiling

- Improved compatibility with the updated package management mechanism.

## General Improvements

- Improved component installation and update reliability.
- Expanded data integrity verification mechanisms.
- Improved error handling and recovery after unexpected failures.
- Updated software dependencies.
- Improved protection of confidential data.
- Unified interface styling.
- Russian and English interface improvements.
- Independent RouterForge component versioning has been preserved.

## Compatibility and Limitations

RouterForge 1.1.0 Beta 2 is a pre-release.

RouterForge Server is used for extended monitoring and supported remote server management operations.

Before updating, users are advised to create backups of important configurations and store them outside the Entware drive.

Fully automated recovery to a blank drive directly through the router, without prior Entware preparation, is not yet supported.

Existing settings and functionality of Antiscan Manager, CrowdSec Manager, and Port Access Manager have been preserved.
