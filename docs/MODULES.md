# Модули RouterForge

Core обеспечивает единый Web UI, авторизацию, настройки, Центр приложений и доступ к установленным модулям через Unix sockets. Остальные компоненты устанавливаются независимо, по необходимости.

| Пакет | Назначение |
| --- | --- |
| `routerforge-core` | Основной интерфейс и управление платформой |
| `routerforge-dns` | DNS, DoT, DoH и диагностика резолверов |
| `routerforge-dns-router` | Самостоятельный DNS с доменными списками, правилами устройств и DNS Gate |
| `routerforge-admin` | Процессы, службы, файлы, терминал, [резервное копирование](BACKUP_CENTER.md) и обслуживание |
| `routerforge-monitoring` | CPU, память, температура, накопители и сеть |
| `routerforge-network-tools` | Маршруты, потоки, сетевые проверки |
| `routerforge-nfqws-manager` | Управление установленным nfqws2 |
| `routerforge-antiscan-manager` | Управление установленным Antiscan |
| `routerforge-port-access-manager` | Port Knocking, SPA, защита проброшенных портов |
| `routerforge-crowdsec-manager` | Управление CrowdSec Firewall Bouncer |
| `routerforge-profiling` | Локальная диагностика производительности Core |

| `routerforge-server-manager` | Каталог серверов, проверки доступности и авторизованный мониторинг RFS (Dev ARM64) |

Stable 1.0.0 и текущий Beta сохраняют 11 официальных пакетов; Dev ARM64 включает 12. DNS и DNS Router — самостоятельные модули. Server Module не устанавливает Linux Server на роутер. См. [серверный мониторинг](SERVER_MANAGER.md) и [графики](CHARTS.md).

Для управления сторонними программами используются их собственные установленные службы и файлы. Возможности установки, защиты и восстановления зависят от конкретного модуля и устройства.

См. [архитектуру](ARCHITECTURE.md), [установку](INSTALLATION.md) и [политику версий](VERSIONING.md).
