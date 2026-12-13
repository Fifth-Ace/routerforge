# Native Gateway v1

Native Gateway предоставляет локальным приложениям RouterForge типизированный API чтения KeeneticOS. В настройках Core откройте Native Gateway, войдите под root Entware, зарегистрируйте интеграцию и явно выдайте необходимые разрешения. Токен показывается один раз; храните его в приватном файле приложения. Ротация и отзыв прекращают действие старого токена. Восстановление штатной резервной копии на новый носитель требует повторной регистрации интеграций.

## Manifest

```json
{"id":"org.example.reader","name":"Example Reader","api_version":1,"capabilities":["interfaces.read","policies.read","dns.resolvers.read"]}
```

Data API is only available to local processes at `http://127.0.0.1:2233` (use the actual Core port if changed). Send `Authorization: Bearer ...`; no cookies, query parameters, request bodies, redirects or browser access. Management is performed through Core settings, not this data API. The native KeeneticOS credential remains private. Root processes are not sandboxed by this API.

| GET path | Capability | Data |
|---|---|---|
| `/api/native-gateway/v1/interfaces` | `interfaces.read` | `interfaces`: ID, name, state when available |
| `/api/native-gateway/v1/policies` | `policies.read` | `policies`: ID, description when available |
| `/api/native-gateway/v1/dns/resolvers` | `dns.resolvers.read` | `configured_counts` (DNS/DoT/DoH physical entries), `active_count`, `available` |

Responses contain `api_version`, `capability` and `data`. Errors contain `error`; 401 invalid identity, 403 missing permission or local boundary, 405 invalid method, 429 busy, 502/503 native failure or unsupported shape. HTTP-backed capabilities require the existing KeeneticOS token to be configured in Core settings. No native writes are exposed. A count is not a DNS health test.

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
