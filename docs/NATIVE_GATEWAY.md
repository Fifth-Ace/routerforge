# Native Gateway v1

Native Gateway предоставляет типизированный API для интеграций RouterForge с KeeneticOS. Чтение доступно локальным приложениям и удалённым RouterForge Core по HTTPS с bearer-токеном и grant-разрешением. В настройках Core откройте Native Gateway, войдите под root Entware и зарегистрируйте интеграцию. Общий доступ остаётся явным режимом только для локальных процессов; удалённые запросы всегда требуют токен.

По умолчанию действует доступ по разрешениям. В управляемом режиме регистрация и выдача токена выполняются одной операцией, токен показывается один раз, а ротация и отзыв прекращают действие старого токена. API не предоставляет произвольных команд RCI: Mesh-команды ограничены отдельным grant `mesh.control` и штатными операциями add/remove. Восстановление штатной резервной копии на новый носитель требует повторной регистрации интеграций.

## Manifest

```json
{"id":"org.example.reader","name":"Example Reader","api_version":1,"capabilities":["interfaces.read","policies.read","dns.resolvers.read","mesh.read"]}
```

Data API is available locally and, for registered integrations, over HTTPS at the Core endpoint. In managed mode send `Authorization: Bearer ...`; explicitly enabled open mode applies only to local read requests. No cookies, query parameters, redirects or browser access. Management is performed through Core settings, not this data API. The native KeeneticOS credential remains private. Root processes are not sandboxed by this API. Do not expose the API through a reverse proxy that adds forwarded headers or changes the original identity.

| GET path | Capability | Data |
|---|---|---|
| `/api/native-gateway/v1/interfaces` | `interfaces.read` | `interfaces`: ID, name, state when available |
| `/api/native-gateway/v1/policies` | `policies.read` | `policies`: ID, description when available |
| `/api/native-gateway/v1/dns/resolvers` | `dns.resolvers.read` | `configured_counts` (DNS/DoT/DoH physical entries), `active_count`, `available` |
| `/api/native-gateway/v1/mesh` | `mesh.read` | `access_points` and bounded observation metadata |

| POST path | Capability | Body |
|---|---|---|
| `/api/native-gateway/v1/mesh/action` | `mesh.control` | `{"operation":"add|remove","access_point_id":"..."}` |

Responses contain `api_version`, `capability` and `data`; control responses also contain the applied operation and native result. Errors contain `error`; 401 invalid identity, 403 missing permission or boundary, 405 invalid method, 429 busy, 502/503 native failure or unsupported shape. HTTP-backed capabilities require the existing KeeneticOS token to be configured in Core settings. Mesh control is limited to the supported RCI add/remove operations; restart and arbitrary writes are rejected. A count is not a DNS health test. `active_count` is `null` when the firmware returns a native status instead of the active DNS inventory; configured counts remain available.

## Open access example

After an administrator explicitly enables open access, a local application may call the same read-only API without credentials:

```sh
curl --noproxy '*' http://127.0.0.1:2233/api/native-gateway/v1/interfaces
```

## SDK example (Python standard library)

Pass a private token file through stdin, not a command-line argument. Replace the port in the example if needed.

```python
import json
import sys
import urllib.request

token = sys.stdin.read().strip()
request = urllib.request.Request(
    "http://127.0.0.1:2233/api/native-gateway/v1/interfaces",
    headers={"Authorization": "Bearer " + token, "Accept": "application/json"},
)
class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())
with opener.open(request, timeout=8) as response:
    print(json.load(response)["data"])
```

Example invocation: `python3 reader.py < /opt/var/lib/example-reader/gateway.token`.
