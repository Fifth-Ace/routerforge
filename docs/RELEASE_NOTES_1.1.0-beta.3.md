# RouterForge 1.1.0 Beta 3

Русская версия


## RouterForge Core


### Dashboard 2.0

- Возможность размещения нескольких карточек одного типа.
- Независимая настройка каждого экземпляра карточки.
- Индивидуальный выбор источника данных, заголовка, размера и положения карточки.
- Добавление, удаление и дублирование карточек.
- Свободное изменение порядка размещения карточек.
- Возможность восстановления стандартной компоновки.
- Добавлены карточки локального SWAP.
- Добавлены карточки накопителей, подключённых серверов и доступных интеграций.
- Настройки главной страницы теперь сохраняются непосредственно на роутере.
- Компоновка главной страницы включена в резервную копию настроек RouterForge.
- Предусмотрен автоматический перенос существующей компоновки из браузера при первом открытии обновлённой главной страницы, если на роутере ещё нет сохранённой компоновки.

### Накопители

- Возможность выбора конкретного накопителя, подключённого к роутеру.
- Возможность отображения нескольких или всех доступных накопителей в одной карточке.
- Создание нескольких независимых карточек с различными наборами накопителей.
- Отображение общего объёма, занятого и свободного пространства.
- Поддержка накопителя Entware и внешних USB-накопителей.
- Поддержка смонтированных сетевых хранилищ при наличии доступных показателей.
- Сохранение выбранных накопителей в настройках карточки при их временном отключении.

### Серверы и интеграции

- Возможность добавления подключённых серверов на главную страницу.
- Одновременное отображение нескольких серверов.
- Создание независимых карточек ресурсов серверов.
- Отображение доступных показателей CPU, RAM, SWAP и файловой системы.
- Отображение состояния подключения серверов.
- Поддержка карточек доступных модулей и интеграций.
- Использование общих источников данных мониторинга.
- Сохранение настроек карточек при временной недоступности источника данных.

### Live Service

- Получение подписанных объявлений.
- Поддержка применения совместимых исправлений веб-интерфейса.
- Отображение истории применённых исправлений.
- Возможность отмены применённых исправлений.
- Ручное применение исправлений по умолчанию.

### Native Gateway

- Доступ к информации о сетевых интерфейсах.
- Доступ к информации о политиках подключения.
- Получение счётчиков DNS.
- Индивидуальное управление разрешениями интеграций.
- Управление токенами доступа.
- Повторная регистрация интеграций после восстановления из резервной копии.
- Поддержка локальных операций чтения без изменения конфигурации KeeneticOS.

### Центр приложений

- Доработано отображение карточек компонентов.
- Улучшена сортировка компонентов.
- Уточнено отображение состояний операций.
- Добавлен отдельный сценарий восстановления после незавершённого обновления с RouterForge 1.1.0 Beta 1.

### Live Migrator — Подготовка миграции

- Инвентаризация исходного и целевого серверов.
- Формирование плана переноса.
- Анализ программных зависимостей.
- Отображение обнаруженных препятствий для миграции.
- Предварительная проверка возможности переноса.

### Перенос данных

- Прямая передача данных между серверами через SSH и rsync.
- Перенос поддерживаемого системного окружения, приложений и пользовательских данных.
- Поддержка Ubuntu 24.04 и Ubuntu 26.04 на архитектуре x86_64.
- Отображение текущего этапа миграции.
- Отображение прогресса передачи данных.
- Отображение скорости передачи.
- Оценка оставшегося времени.
- Возможность приостановки, продолжения и повторного запуска операций.

### Активация и переключение

- Раздельное управление переносом данных и активацией приложений.
- Явное управление переключением с исходного сервера на целевой.
- Возможность возврата к исходному серверу.
- Отображение итогового отчёта о миграции.
- Отображение предупреждений и результатов проверок.
- Отображение подтверждённого состояния SWAP целевого сервера при наличии соответствующих данных.

### Admin — Backup Center

- Добавлено отдельное отображение частично завершённого восстановления.
- Улучшено разделение результатов восстановления данных и проверки работоспособности служб.
- Добавлено отображение ситуаций, когда данные восстановлены, но состояние служб требует дополнительной проверки.
- Улучшено отображение результатов возврата к предыдущему состоянию.
- Связанные страховочные копии доступны в подробностях операции до их ручного удаления.
- Уточнено отображение результатов восстановления в истории операций.
- Улучшено представление предупреждений.
- Расширена информация о связанных страховочных копиях.

### Server Manager

- Переработана организация вкладок подключённых серверов.
- Улучшено отображение состояния серверов.
- Добавлены пояснения к недоступным операциям.
- Улучшено отображение устаревших данных мониторинга.
- Доработана интеграция с главной страницей RouterForge.
- Поддержка единого токена мониторинга и управления при использовании совместимой версии RouterForge Server.
- Поддержка защищённого взаимодействия с серверным API через HTTPS.
- Расширены возможности управления серверами через API RouterForge Server.
- Работа с удалённым терминалом.
- Управление файлами.
- Управление обратным прокси.
- Получение информации об установленном программном обеспечении.
- Предварительный просмотр поддерживаемых операций APT.
- Подтверждение операций управления пакетами.
- Отслеживание состояния фоновых заданий.

### Резервное копирование серверов

- Добавлено отдельное рабочее пространство для управления резервными копиями удалённых серверов.
- Управление заданиями резервного копирования.
- Управление репозиториями резервных копий.
- Настройка расписания.
- Просмотр доступных снимков.
- Проверка снимков резервного копирования.
- Поддержка переносимых архивов RFF V2.
- Поддержка Restic при наличии соответствующих возможностей на сервере.
- Выборочное восстановление поддерживаемых приложений и данных.
- Предварительная проверка целевой системы.
- Отслеживание состояния операций.
- Продолжение выполнения фоновых заданий после закрытия веб-интерфейса.

### DNS Router — DNS Lite

- Исправлено автоматическое определение LAN-адреса роутера.
- При первоначальной настройке используется фактический LAN-адрес устройства.
- Добавлено автоматическое заполнение списка разрешённых клиентов.
- В список разрешённых клиентов включаются loopback и обнаруженная локальная подсеть.
- Автоматическое заполнение применяется только к пустой неизменённой конфигурации.
- Существующие пользовательские настройки и несохранённые изменения сохраняются.
- При невозможности автоматического определения адреса доступна ручная настройка.

### Monitoring

- Добавлен обновлённый обзор ресурсов роутера с интерактивными графиками.
- Мониторинг загрузки CPU.
- Мониторинг использования оперативной памяти.
- Отображение температуры.
- Мониторинг WAN-трафика.
- Отображение состояния накопителей.
- Отображение времени работы системы.
- Отображение активных проблем.
- Добавлены интервалы отображения за 1, 5 и 15 минут.
- Улучшено представление текущих показателей.
- Пропуски измерений отображаются разрывами графиков.
- История живых графиков сохраняется в пределах текущего сеанса.
- Температура накопителей отображается при наличии доступных датчиков.

### Network Tools

- Улучшено обновление мини-графиков сетевых показателей.
- Повышена плавность отображения при поступлении новых измерений.

### Остальные компоненты

- В данном выпуске сохранены версии и функциональность DNS Manager, NFQWS Manager, Profiling, Antiscan Manager, CrowdSec Manager и Port Access Manager.
- Изменения отображения этих компонентов в Центре приложений поставляются в составе RouterForge Core.

### Общие улучшения

- Расширены возможности интеграции RouterForge и RouterForge Server.
- Улучшено представление результатов длительных операций.
- Улучшено отображение предупреждений и недоступных источников данных.
- Сохранено независимое версионирование компонентов RouterForge.

### Совместимость и ограничения

- RouterForge 1.1.0 Beta 3 является предварительным выпуском.
- Для использования новых возможностей удалённого управления, резервного копирования и миграции рекомендуется RouterForge Server 1.2.0.
- Live Migrator поддерживает перенос между совместимыми серверами Ubuntu 24.04 и Ubuntu 26.04 на архитектуре x86_64.
- Полная эквивалентность системного восстановления из резервной копии RFF V2 и прямой миграции между серверами пока не подтверждена.
- Серверные резервные копии файлового уровня поддерживают изолированное извлечение и выборочное восстановление. Полностью автоматическое восстановление сервера на чистую систему пока не поддерживается.
- Для восстановления роутера на чистый накопитель требуется предварительная подготовка Entware.
- Карточки серверных накопителей в текущей версии RouterForge Server отображают показатели корневой файловой системы.
- Live Service поддерживает исправления веб-интерфейса. Native Gateway предназначен для локальных интеграций и поддерживает операции чтения.
- Перед обновлением рекомендуется создать резервные копии важных конфигураций и сохранить их вне накопителя Entware.

---

# RouterForge 1.1.0 Beta 3

English version


## RouterForge Core


### Dashboard 2.0

- Multiple instances of the same widget type.
- Independent configuration of each widget instance.
- Individual data source, title, size, and position settings.
- Adding, removing, and duplicating widgets.
- Flexible widget arrangement.
- Ability to restore the default layout.
- Added local SWAP widgets.
- Added widgets for storage devices, connected servers, and available integrations.
- Dashboard settings are now stored directly on the router.
- Dashboard layouts are included in RouterForge configuration backups.
- Existing browser-based layouts are automatically imported when the updated dashboard is opened for the first time, provided no router-side layout exists.

### Storage Devices

- Selection of individual storage devices connected to the router.
- Display of multiple or all available storage devices within a single widget.
- Multiple independent storage widgets with different device selections.
- Total, used, and available storage capacity indicators.
- Support for Entware storage and external USB storage devices.
- Support for mounted network storage when metrics are available.
- Storage selections are preserved when devices become temporarily unavailable.

### Servers and Integrations

- Ability to add connected servers directly to the dashboard.
- Simultaneous display of multiple servers.
- Independent server resource widgets.
- Available CPU, RAM, SWAP, and filesystem metrics.
- Server connection status indicators.
- Support for widgets provided by available modules and integrations.
- Shared monitoring data sources.
- Widget settings are preserved when data sources become temporarily unavailable.

### Live Service

- Signed announcements.
- Support for applying compatible web interface fixes.
- Applied fix history.
- Ability to roll back applied fixes.
- Manual application of fixes by default.

### Native Gateway

- Access to network interface information.
- Access to connection policy information.
- Access to DNS counters.
- Individual integration permission management.
- Access token management.
- Integration re-registration after backup recovery.
- Local read-only operations without modifying KeeneticOS configuration.

### App Center

- Improved component card presentation.
- Improved component sorting.
- More accurate operation status indicators.
- Added a dedicated recovery procedure for interrupted updates from RouterForge 1.1.0 Beta 1.

### Live Migrator — Migration Preparation

- Source and target server inventory.
- Migration plan generation.
- Software dependency analysis.
- Identification of migration blockers.
- Preliminary migration compatibility checks.

### Data Transfer

- Direct server-to-server data transfer over SSH and rsync.
- Migration of supported system environments, applications, and user data.
- Support for Ubuntu 24.04 and Ubuntu 26.04 on x86_64.
- Current migration stage indicators.
- Data transfer progress indicators.
- Transfer speed indicators.
- Estimated remaining time.
- Ability to pause, resume, and retry operations.

### Activation and Cutover

- Separate control of data transfer and application activation.
- Explicit control of cutover from the source server to the target server.
- Ability to return to the source server.
- Migration result reports.
- Warning and verification result indicators.
- Verified target SWAP status when the corresponding data is available.

### Admin — Backup Center

- Added separate reporting of partially completed recovery operations.
- Improved distinction between data recovery and service verification results.
- Improved reporting when data has been restored but service status requires additional verification.
- Improved reporting of rollback results.
- Associated safety backups remain accessible in operation details until manually removed.
- More accurate recovery result indicators in operation history.
- Improved warning presentation.
- Expanded information about associated safety backups.

### Server Manager

- Redesigned organisation of connected server tabs.
- Improved server status presentation.
- Added explanations for unavailable operations.
- Improved presentation of stale monitoring data.
- Improved integration with the RouterForge dashboard.
- Support for a unified monitoring and management token when using a compatible RouterForge Server version.
- Secure communication with the server API over HTTPS.
- Expanded server management capabilities through the RouterForge Server API.
- Remote terminal access.
- File management.
- Reverse proxy management.
- Installed software inventory.
- Preview of supported APT operations.
- Package management operation confirmation.
- Background job status tracking.

### Server Backups

- Added a dedicated workspace for managing remote server backups.
- Backup job management.
- Backup repository management.
- Backup scheduling.
- Available snapshot browsing.
- Backup snapshot verification.
- Support for portable RFF V2 archives.
- Restic support when the corresponding server capabilities are available.
- Selective recovery of supported applications and data.
- Preliminary target system verification.
- Operation status tracking.
- Background jobs continue running after the web interface is closed.

### DNS Router — DNS Lite

- Fixed automatic router LAN address detection.
- Initial configuration now uses the actual LAN address of the device.
- Added automatic population of the allowed client list.
- Loopback and the detected LAN subnet are included in the allowed client list.
- Automatic configuration applies only to empty, unmodified configurations.
- Existing user settings and unsaved changes are preserved.
- Manual configuration remains available when automatic address detection is unavailable.

### Monitoring

- Introduced an updated router resource overview with interactive charts.
- CPU utilisation monitoring.
- RAM usage monitoring.
- Temperature indicators.
- WAN traffic monitoring.
- Storage status indicators.
- System uptime indicators.
- Active issue indicators.
- Added 1-minute, 5-minute, and 15-minute viewing intervals.
- Improved presentation of current metrics.
- Missing measurements are displayed as gaps in charts.
- Live chart history is maintained within the current session.
- Storage temperature is displayed when corresponding sensors are available.

### Network Tools

- Improved network metric mini-chart updates.
- Smoother visual updates when new measurements are received.

### Other Components

- DNS Manager, NFQWS Manager, Profiling, Antiscan Manager, CrowdSec Manager and Port Access Manager retain their existing versions and functionality.
- App Center presentation changes for these components are delivered as part of RouterForge Core.

### General Improvements

- Expanded integration between RouterForge and RouterForge Server.
- Improved presentation of long-running operation results.
- Improved presentation of warnings and unavailable data sources.
- Independent RouterForge component versioning has been preserved.

### Compatibility and Limitations

- RouterForge 1.1.0 Beta 3 is a pre-release.
- RouterForge Server 1.2.0 is recommended for the new remote management, backup, and migration capabilities.
- Live Migrator supports migration between compatible Ubuntu 24.04 and Ubuntu 26.04 servers on x86_64.
- Full system recovery equivalence between RFF V2 backup recovery and direct server migration has not yet been verified.
- File-level server backups support isolated extraction and selective recovery. Fully automated server recovery onto a clean system is not yet supported.
- Router recovery onto a blank storage device requires prior Entware preparation.
- Server storage widgets currently display root filesystem metrics provided by RouterForge Server.
- Live Service supports web interface fixes. Native Gateway is intended for local integrations and supports read-only operations.
- Before updating, users are advised to create backups of important configurations and store them outside the Entware drive.
