# Установка и обновление RouterForge

## Требования

- Keenetic / Netcraze с Entware, установленным в `/opt`.
- Доступ к терминалу с правами root и соединение с интернетом.
- `opkg`, `sha256sum` и `curl` или `wget`.

Актуальные версии Stable, Beta и Dev отображаются в [главном README](../README.md) и на [странице выпусков](https://github.com/Fifth-Ace/routerforge/releases). Компоненты могут иметь независимые версии.

## Установка Stable

```sh
/opt/bin/opkg update && /opt/bin/opkg install curl && /opt/bin/curl -fsSL https://github.com/Fifth-Ace/routerforge/releases/download/routerforge-stable/routerforge-stable-bootstrap.sh | sh
```

## Установка Beta

```sh
/opt/bin/opkg update && /opt/bin/opkg install curl && /opt/bin/curl -fsSL https://github.com/Fifth-Ace/routerforge/releases/download/routerforge-beta/routerforge-beta-bootstrap.sh | sh
```

Bootstrap устанавливает Core. Необязательные модули выбираются в Центре приложений RouterForge. Адрес интерфейса: `http://<ip-роутера>:2233`.

## Проверка установки

```sh
wget -qO- http://127.0.0.1:2233/api/health
echo
/opt/bin/opkg list-installed | grep '^routerforge-' | sort
```

## Обновление

1. Убедитесь, что выбран нужный канал — Stable, Beta или Dev (только ARM64).
2. В Центре приложений проверьте обновления установленных модулей.
3. Примените обновления одной кнопкой; Core обновляется последним. Не закрывайте питание устройства до окончания операции.
4. При ошибке сохраните журнал и проверьте состояние пакета; не удаляйте блокировки или файлы вручную.

Bootstrap предназначен для первоначальной установки и отдельных сценариев восстановления, а не для каждого штатного обновления. Dev предназначен для тестирования; его [rolling release](https://github.com/Fifth-Ace/routerforge/releases/tag/routerforge-dev) содержит совместимый индекс для 11 пакетов и полный индекс для 12. Каналы используют разные индексы выпусков. При переходе к каналу с более старой версией пакета обычное обновление не выполняет автоматический downgrade. Перед изменением канала сохраните конфигурацию и проверьте совместимость.

### Переход с Beta 1 на Beta 2 / Beta 3

Если Beta 1 сообщает `official update uses App Center background update; reload the page`, обновление блокируется несовместимостью старого интерфейса и нового механизма обновления. Удалять пакеты не нужно.

**Через веб-интерфейс (рекомендуемый способ):** откройте Центр приложений → Интеграции, обновите каталог и найдите «RouterForge Beta 1 — восстановление обновлений / Update repair». Если управление пакетами отключено, разрешите его штатным способом в настройках App Center. Нажмите «Установить» и подтвердите действие. Исправление обновляет Core и worker до текущего опубликованного выпуска Beta, автоматически выбирая архитектуру. На уже установленной Beta 1 допускается degraded-режим MIPS/MIPSel; несовместимые устройства по-прежнему блокируются штатным bootstrap.

Core перезапустится. После восстановления веб-интерфейса обновите страницу (`Ctrl+F5`) и нажмите «Обновить всё RouterForge». Настройки и установленные модули сохраняются. Если операция прервалась, журнал доступен в `/opt/var/lib/routerforge/beta-upgrade/upgrade.log`. В новых версиях карточка восстановления скрывается; в Beta 2 она может оставаться видимой, но повторный запуск отклоняется.

**Аварийный вариант через SSH:** переходный скрипт доступен в [исходниках](../scripts/routerforge-beta-upgrade.sh), а начиная с Beta 3 — в [файлах Beta-релиза](https://github.com/Fifth-Ace/routerforge/releases/download/routerforge-beta/routerforge-beta-upgrade.sh). При необходимости перенесите файл на роутер и выполните от root:

```sh
sh /tmp/routerforge-beta-upgrade.sh 2
```

Аргумент `3` выбирает неизменяемый выпуск Beta 3 после его публикации; без аргумента используется актуальный rolling Beta. На Beta 2 и новее переходное исправление не нужно. Ничего удалять или устанавливать принудительно не требуется.

## Поддерживаемые архитектуры

| Архитектура | Статус |
| --- | --- |
| `aarch64-3.10` | Основная, проверенная на оборудовании |
| `mipsel-3.4` | Experimental |
| `mips-3.4` | Experimental |

Bootstrap выполняет проверки совместимости; несовместимые условия блокируют установку. Подробности — в [матрице архитектур](ARCHITECTURES.md).

## Безопасность

Для функций, изменяющих правила firewall или удалённый доступ, обеспечьте независимый резервный доступ к роутеру. Состояние установленной службы само по себе не доказывает работоспособность защиты. Подробные проверки и ограничения описаны в интерфейсах соответствующих модулей.

## Управление Core

```sh
/opt/etc/init.d/S90routerforge restart
tail -f /opt/var/log/routerforge.log
```

## Удаление

```sh
/opt/bin/opkg update && /opt/bin/opkg install curl && /opt/bin/curl -fsSL https://raw.githubusercontent.com/Fifth-Ace/routerforge/main/scripts/remove-repo.sh | sh
```

Подробнее: [доставка](MARKETPLACE.md), [диагностика](TROUBLESHOOTING.md).
