"""RouterForge Collector: protocol v1/v2, installation accounting and module statistics.

No IP, URL, event payload or installation ID is logged. Run behind a private
HTTPS reverse proxy; only /v1/events should be publicly routed.
"""
import base64
import contextlib
import datetime as dt
import hmac
import html
import json
import os
import re
import sqlite3
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import urlsplit

MAX_BODY = 2048
HEX32 = re.compile(r"^[0-9a-f]{32}$")
VERSION = re.compile(r"^[0-9A-Za-z][0-9A-Za-z.+_~\-]{0,49}$")
ARCHES = frozenset(("mips", "mipsel", "arm64", "unknown"))
CHANNELS = frozenset(("stable", "beta", "dev"))
# BEGIN GENERATED OFFICIAL TELEMETRY MODULES
MODULES = frozenset((
    "admin",
    "antiscan-manager",
    "crowdsec-manager",
    "dns",
    "dns-router",
    "monitoring",
    "network-tools",
    "nfqws-manager",
    "port-access-manager",
    "profiling",
    "server-manager",
))
# END GENERATED OFFICIAL TELEMETRY MODULES
# Bound incoming lists independently of this collector's catalog revision.
MAX_MODULES = 32
MODULE_ID = re.compile(r"^[a-z0-9][a-z0-9-]{0,47}$")
# Legacy v1 remains accepted for devices that have not yet upgraded.
BANDS = frozenset(("0-19", "20-39", "40-59", "60-79", "80-100", "unavailable"))
TEMP_BANDS = frozenset(("below-40", "40-49", "50-59", "60-69", "70-79", "80-plus", "unavailable"))
HEALTH = frozenset(("ok", "degraded", "unavailable"))
EVENT_KEYS = {
    1: {
        "register": frozenset(("schema_version", "kind", "installation_id", "event_id", "core_version")),
        "presence": frozenset(("schema_version", "kind", "installation_id", "event_id")),
        "diagnostic": frozenset(("schema_version", "kind", "installation_id", "event_id", "core_version", "architecture", "cpu_load_band", "ram_load_band", "temperature_band_c", "health_code")),
    },
    2: {
        "register": frozenset(("schema_version", "kind", "installation_id", "event_id", "core_version", "release_channel")),
        "presence": frozenset(("schema_version", "kind", "installation_id", "event_id", "core_version", "release_channel")),
        "diagnostic": frozenset(("schema_version", "kind", "installation_id", "event_id", "core_version", "release_channel", "architecture", "modules")),
    },
}


def validate(payload):
    if not isinstance(payload, dict) or type(payload.get("schema_version")) is not int or payload["schema_version"] not in EVENT_KEYS:
        raise ValueError("unsupported schema")
    schema = payload["schema_version"]
    kind = payload.get("kind")
    if kind not in EVENT_KEYS[schema] or set(payload) != EVENT_KEYS[schema][kind]:
        raise ValueError("unexpected event fields")
    if not isinstance(payload.get("installation_id"), str) or not HEX32.fullmatch(payload["installation_id"]):
        raise ValueError("invalid installation_id")
    if not isinstance(payload.get("event_id"), str) or not HEX32.fullmatch(payload["event_id"]):
        raise ValueError("invalid event_id")
    if schema == 2 or kind in ("register", "diagnostic"):
        if not isinstance(payload.get("core_version"), str) or not VERSION.fullmatch(payload["core_version"]):
            raise ValueError("invalid core version")
    if schema == 2:
        if payload.get("release_channel") not in CHANNELS:
            raise ValueError("invalid release channel")
        if kind == "diagnostic":
            if payload.get("architecture") not in ARCHES:
                raise ValueError("invalid architecture")
            mods = payload.get("modules")
            if not isinstance(mods, list) or len(mods) > MAX_MODULES:
                raise ValueError("invalid module list")
            seen = set()
            known = []
            for mod in mods:
                if not isinstance(mod, dict) or set(mod) != {"id", "version"}:
                    raise ValueError("invalid module record")
                name, version = mod["id"], mod["version"]
                if not isinstance(name, str) or not MODULE_ID.fullmatch(name) or name in seen:
                    raise ValueError("invalid or repeated module")
                if not isinstance(version, str) or not VERSION.fullmatch(version):
                    raise ValueError("invalid module version")
                seen.add(name)
                # A newer Core may know additional modules. Accept the event,
                # but never store identifiers outside our official catalog.
                if name in MODULES:
                    known.append(mod)
            return {**payload, "modules": known}
    elif kind == "diagnostic":
        if payload["architecture"] not in ARCHES:
            raise ValueError("invalid arch")
        if payload["cpu_load_band"] not in BANDS or payload["ram_load_band"] not in BANDS:
            raise ValueError("invalid utilization")
        if payload["temperature_band_c"] not in TEMP_BANDS or payload["health_code"] not in HEALTH:
            raise ValueError("invalid diagnosis")
    return payload


class Store:
    def __init__(self, path):
        self.path = str(path)
        Path(self.path).parent.mkdir(parents=True, exist_ok=True)
        self._setup()

    @contextlib.contextmanager
    def connect(self):
        db = sqlite3.connect(self.path, timeout=5, isolation_level=None)
        try:
            db.execute("PRAGMA busy_timeout=5000")
            db.execute("PRAGMA journal_mode=WAL")
            yield db
        finally:
            db.close()

    def _setup(self):
        with self.connect() as db:
            db.executescript("""
            CREATE TABLE IF NOT EXISTS installations (
                installation_id TEXT PRIMARY KEY,
                first_seen TEXT NOT NULL,
                last_seen TEXT NOT NULL,
                first_core_version TEXT NOT NULL
            );
            CREATE TABLE IF NOT EXISTS events (
                event_id TEXT PRIMARY KEY,
                kind TEXT NOT NULL,
                received_at TEXT NOT NULL
            );
            CREATE TABLE IF NOT EXISTS diagnostics (
                day TEXT NOT NULL, architecture TEXT NOT NULL, health_code TEXT NOT NULL,
                core_version TEXT NOT NULL, cpu_band TEXT NOT NULL, ram_band TEXT NOT NULL,
                temp_band TEXT NOT NULL, count INTEGER NOT NULL,
                PRIMARY KEY(day,architecture,health_code,core_version,cpu_band,ram_band,temp_band)
            );
            CREATE TABLE IF NOT EXISTS installed_modules (
                installation_id TEXT NOT NULL,
                module_id TEXT NOT NULL,
                version TEXT NOT NULL,
                PRIMARY KEY(installation_id,module_id),
                FOREIGN KEY(installation_id) REFERENCES installations(installation_id)
            );
            CREATE INDEX IF NOT EXISTS idx_installations_last_seen ON installations(last_seen);
            """)
            cols = {row[1] for row in db.execute("PRAGMA table_info(installations)")}
            for name, definition in (
                ("current_core_version", "TEXT NOT NULL DEFAULT ''"),
                ("release_channel", "TEXT NOT NULL DEFAULT 'unknown'"),
                ("architecture", "TEXT NOT NULL DEFAULT 'unknown'"),
                ("last_diagnostic_at", "TEXT NOT NULL DEFAULT ''"),
            ):
                if name not in cols:
                    db.execute("ALTER TABLE installations ADD COLUMN " + name + " " + definition)
            db.execute("UPDATE installations SET current_core_version=first_core_version WHERE current_core_version=''")

    def receive(self, payload, now=None):
        payload = validate(payload)
        now = now or dt.datetime.now(dt.timezone.utc)
        stamp = now.isoformat(timespec="seconds")
        kind = payload["kind"]
        schema = payload["schema_version"]
        with self.connect() as db:
            try:
                db.execute("BEGIN IMMEDIATE")
                if db.execute("SELECT 1 FROM events WHERE event_id=?", (payload["event_id"],)).fetchone():
                    db.commit()
                    return True
                iid = payload["installation_id"]
                exists = db.execute("SELECT 1 FROM installations WHERE installation_id=?", (iid,)).fetchone()
                if not exists and kind != "register":
                    db.rollback()
                    return False
                if kind == "register":
                    db.execute("""INSERT INTO installations(installation_id,first_seen,last_seen,first_core_version,current_core_version,release_channel)
                                  VALUES (?,?,?,?,?,?) ON CONFLICT(installation_id)
                                  DO UPDATE SET last_seen=excluded.last_seen""",
                               (iid, stamp, stamp, payload["core_version"], payload["core_version"],
                                payload.get("release_channel", "unknown")))
                else:
                    db.execute("UPDATE installations SET last_seen=? WHERE installation_id=?", (stamp, iid))
                if schema == 2:
                    db.execute("""UPDATE installations SET current_core_version=?,release_channel=?
                                  WHERE installation_id=?""", (payload["core_version"], payload["release_channel"], iid))
                    if kind == "diagnostic":
                        db.execute("UPDATE installations SET architecture=?, last_diagnostic_at=? WHERE installation_id=?",
                                   (payload["architecture"], stamp, iid))
                        # Authoritative snapshot: removed modules must disappear from counts.
                        db.execute("DELETE FROM installed_modules WHERE installation_id=?", (iid,))
                        db.executemany("INSERT INTO installed_modules(installation_id,module_id,version) VALUES (?,?,?)",
                                       [(iid, x["id"], x["version"]) for x in payload["modules"]])
                elif kind == "diagnostic":
                    dims = (now.date().isoformat(), payload["architecture"], payload["health_code"],
                            payload["core_version"], payload["cpu_load_band"], payload["ram_load_band"],
                            payload["temperature_band_c"])
                    db.execute("""INSERT INTO diagnostics(day,architecture,health_code,core_version,cpu_band,ram_band,temp_band,count)
                                  VALUES (?,?,?,?,?,?,?,1)
                                  ON CONFLICT(day,architecture,health_code,core_version,cpu_band,ram_band,temp_band)
                                  DO UPDATE SET count=count+1""", dims)
                db.execute("INSERT INTO events(event_id,kind,received_at) VALUES(?,?,?)",
                           (payload["event_id"], kind, stamp))
                db.commit()
                return True
            except Exception:
                db.rollback()
                raise

    def metrics(self, now=None):
        now = now or dt.datetime.now(dt.timezone.utc)
        d7 = (now - dt.timedelta(days=7)).isoformat(timespec="seconds")
        d30 = (now - dt.timedelta(days=30)).isoformat(timespec="seconds")
        d1 = (now - dt.timedelta(days=1)).isoformat(timespec="seconds")
        with self.connect() as db:
            row = db.execute("""SELECT COUNT(*),
                 COALESCE(SUM(CASE WHEN first_seen>=? THEN 1 ELSE 0 END),0),
                 COALESCE(SUM(CASE WHEN last_seen>=? THEN 1 ELSE 0 END),0),
                 COALESCE(SUM(CASE WHEN last_seen>=? THEN 1 ELSE 0 END),0)
                 FROM installations""", (d1, d7, d30)).fetchone()
            daily = db.execute("SELECT substr(first_seen,1,10),COUNT(*) FROM installations GROUP BY substr(first_seen,1,10) ORDER BY 1 DESC LIMIT 30").fetchall()
            channels = db.execute("""SELECT release_channel, COUNT(*) FROM installations
                                     WHERE last_seen>=? GROUP BY release_channel ORDER BY COUNT(*) DESC""", (d30,)).fetchall()
            versions = db.execute("""SELECT release_channel,current_core_version,COUNT(*) FROM installations
                                     WHERE last_seen>=? GROUP BY release_channel,current_core_version
                                     ORDER BY COUNT(*) DESC LIMIT 15""", (d30,)).fetchall()
            coverage = db.execute("SELECT COUNT(*) FROM installations WHERE last_diagnostic_at>=?", (d7,)).fetchone()[0]
            module_counts = db.execute("""SELECT m.module_id,COUNT(*) FROM installed_modules m
                    JOIN installations i ON i.installation_id=m.installation_id
                    WHERE i.last_seen>=? AND i.last_diagnostic_at>=?
                    GROUP BY m.module_id ORDER BY COUNT(*) DESC,m.module_id""", (d30,d7)).fetchall()
            module_versions = db.execute("""SELECT m.module_id,m.version,COUNT(*) FROM installed_modules m
                    JOIN installations i ON i.installation_id=m.installation_id
                    WHERE i.last_seen>=? AND i.last_diagnostic_at>=?
                    GROUP BY m.module_id,m.version ORDER BY m.module_id,COUNT(*) DESC LIMIT 60""", (d30,d7)).fetchall()
            architectures = db.execute("""SELECT architecture, COUNT(*) FROM installations
                            WHERE last_seen>=? AND last_diagnostic_at>=?
                            GROUP BY architecture ORDER BY COUNT(*) DESC""", (d30,d7)).fetchall()
            legacy_arch = db.execute("SELECT architecture,SUM(count) FROM diagnostics GROUP BY architecture ORDER BY 2 DESC").fetchall()
        return {"registered_total": row[0], "new_24h": row[1], "active_7d": row[2],
                "active_30d": row[3], "daily": daily, "channels": channels, "versions": versions,
                "telemetry_7d": coverage, "module_stats": module_counts,
                "module_versions": module_versions, "architectures": architectures,
                "architecture_reports": legacy_arch}

    def prune_events(self, older_days=45):
        threshold = (dt.datetime.now(dt.timezone.utc) - dt.timedelta(days=older_days)).isoformat(timespec="seconds")
        with self.connect() as db:
            db.execute("DELETE FROM events WHERE received_at < ?", (threshold,))


class Handler(BaseHTTPRequestHandler):
    store = None
    admin_password = ""
    admin_user = "admin"
    server_version = "RouterForgeTelemetry"
    sys_version = ""

    def log_message(self, fmt, *args):
        return  # No IP, payloads or identifiers in application logs

    def _headers(self, status, content_type):
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Cache-Control", "no-store")
        self.send_header("X-Content-Type-Options", "nosniff")
        self.send_header("Referrer-Policy", "no-referrer")
        self.send_header("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'none'; frame-ancestors 'none'")
        self.end_headers()

    def json_reply(self, status, value):
        data = json.dumps(value, separators=(",", ":")).encode()
        self._headers(status, "application/json; charset=utf-8")
        self.wfile.write(data)

    def _admin_ok(self):
        raw = self.headers.get("Authorization", "")
        if not raw.startswith("Basic "):
            return False
        try:
            creds = base64.b64decode(raw[6:], validate=True).decode("utf-8")
        except (ValueError, UnicodeDecodeError):
            return False
        expected = self.admin_user + ":" + self.admin_password
        return hmac.compare_digest(creds.encode(), expected.encode())

    def do_POST(self):
        if urlsplit(self.path).path != "/v1/events" or "?" in self.path:
            return self.json_reply(404, {"error": "not found"})
        if self.headers.get("Content-Type", "").split(";")[0].strip() != "application/json":
            return self.json_reply(415, {"error": "json required"})
        try:
            size = int(self.headers.get("Content-Length", "-1"))
        except ValueError:
            size = -1
        if size < 1 or size > MAX_BODY:
            return self.json_reply(413, {"error": "invalid size"})
        try:
            data = self.rfile.read(size)
            item = json.loads(data)
            ok = self.store.receive(item)
        except (json.JSONDecodeError, ValueError, TypeError, KeyError):
            return self.json_reply(400, {"error": "invalid event"})
        except sqlite3.Error:
            return self.json_reply(503, {"error": "storage unavailable"})
        if not ok:
            return self.json_reply(409, {"error": "register required"})
        return self.json_reply(200, {"accepted": True})

    def do_GET(self):
        p = urlsplit(self.path).path
        if p == "/healthz":
            return self.json_reply(200, {"ok": True})
        if p not in ("/", "/admin"):
            return self.json_reply(404, {"error": "not found"})
        if not self._admin_ok():
            self.send_response(401)
            self.send_header("WWW-Authenticate", 'Basic realm="RouterForge Telemetry"')
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            return
        m = self.store.metrics()
        body = dashboard(m).encode("utf-8")
        self._headers(200, "text/html; charset=utf-8")
        self.wfile.write(body)


def dashboard(m):
    """Private analytics; render the existing aggregate metrics, no JS or new data."""
    def esc(value):
        return html.escape(str(value), quote=True)

    def num(value):
        return f"{int(value):,}".replace(",", " ")

    def percent(value, total):
        return f"{100 * value / total:.1f}".replace(".", ",") + "%" if total else "—"

    def width(value, total):
        return max(0, min(100, 100 * value / total)) if total else 0

    def label(name):
        return {"dns": "DNS", "dns-router": "DNS Router", "nfqws-manager": "NFQWS Manager",
                "network-tools": "Network Tools", "port-access-manager": "Port Access Manager",
                "crowdsec-manager": "CrowdSec Manager", "antiscan-manager": "Antiscan Manager",
                "server-manager": "Server Manager", "admin": "Admin", "monitoring": "Monitoring",
                "profiling": "Profiling", "arm64": "ARM64", "mips": "MIPS", "mipsel": "MIPSEL",
                "unknown": "Неизвестно"}.get(name, str(name))

    def badge(channel):
        c = str(channel).lower()
        cls = c if c in {"stable", "beta", "dev"} else "unknown"
        return f'<span class="tag {cls}">{esc(c.upper())}</span>'

    def card(name, value, note, accent=""):
        return (f'<article class="kpi {accent}"><div class="caption">{esc(name)}</div>'
                f'<strong>{num(value)}</strong><div class="muted">{esc(note)}</div></article>')

    def meter(name, value, total, color="blue", extra=""):
        return (f'<div class="meter"><div class="meter-label"><span>{esc(name)}</span>'
                f'<span class="meter-value"><b>{num(value)}</b><small>{esc(percent(value,total))}</small></span></div>'
                f'<div class="track" role="img" aria-label="{esc(name)}: {num(value)}"><i class="{color}" style="width:{width(value,total):.3f}%"></i></div>{extra}</div>')

    def table(headers, rows, empty="Пока нет данных"):
        head = "".join(f'<th scope="col">{esc(h)}</th>' for h in headers)
        body = "".join("<tr>" + "".join(f"<td>{c}</td>" for c in row) + "</tr>" for row in rows)
        if not body:
            body = f'<tr><td colspan="{len(headers)}" class="muted">{esc(empty)}</td></tr>'
        return f'<div class="table-wrap"><table><thead><tr>{head}</tr></thead><tbody>{body}</tbody></table></div>'

    total, active, covered = m['registered_total'], m['active_30d'], m['telemetry_7d']
    today = dt.datetime.now(dt.timezone.utc).date()
    days = [(today - dt.timedelta(days=i)).isoformat() for i in range(29, -1, -1)]
    daily = dict(m['daily'])
    values = [int(daily.get(d, 0)) for d in days]
    highest = max(values, default=0)
    step = max(1, (highest + 3) // 4)
    ceiling = step * 4
    # 30 calendar days, including zeros. The last bar is today's partial UTC day.
    bars = ''.join(f'<div class="day" title="{d}: {num(n)}"><div class="daybar{" today" if d == days[-1] else ""}" style="height:{100*n/ceiling:.3f}%"></div><span class="sr-only">{d}: {num(n)}</span></div>' for d,n in zip(days,values))
    axis = ''.join(f'<span>{num(i*step)}</span>' for i in range(4,-1,-1))
    ticks = ''.join(f'<span>{dt.date.fromisoformat(days[i]).strftime("%d.%m")}</span>' for i in (0,7,14,21,29))
    trend = (f'<div class="chart-summary"><strong>{num(sum(values))}</strong><span>новых за 30 календарных дней</span></div>'
             f'<div class="chart"><div class="y-axis">{axis}</div><div class="plot" role="group" aria-label="Новые установки по дням UTC">{bars}</div><div class="x-axis">{ticks}</div></div>'
             '<div class="chart-note"><i></i> Новые установки <span>Сегодня — неполный день · UTC</span></div>'
             '<details class="daily-details"><summary>Данные по дням</summary>' + table(['Дата (UTC)','Установок'],[(esc(d),num(n)) for d,n in reversed(list(zip(days,values)))]) + '</details>')
    channels = dict(m['channels'])
    channel_order = list(dict.fromkeys(['stable','beta','dev']+list(channels)))
    colors = {'stable':'green','beta':'amber','dev':'violet'}
    channel_rows = ''.join(meter(c.upper(),channels.get(c,0),active,colors.get(c,'blue')) for c in channel_order if c in {'stable','beta','dev'} or channels.get(c,0))
    composition = ''.join(f'<i class="{colors.get(c,"blue")}" style="width:{width(channels.get(c,0),active):.3f}%" title="{esc(c)}: {num(channels.get(c,0))}"></i>' for c in channel_order)
    arch = ''.join(meter(label(a),n,covered,'blue') for a,n in m['architectures']) or '<p class="muted">Нет свежих сведений.</p>'
    core = table(['Канал','Версия Core','Установок'],[(badge(c),f'<code>{esc(v)}</code>',num(n)) for c,v,n in m['versions']])
    # Missing reports are not zero installations. Keep them distinct from counted modules.
    counts = dict(m['module_stats'])
    official = set(MODULES)
    ids = sorted(official | set(counts),key=lambda x: (-counts.get(x,0),str(x)))
    popularity = ''.join(meter(label(k),counts[k],covered) if k in counts else f'<div class="module-empty"><span>{esc(label(k))}</span><small>Нет данных</small></div>' for k in ids)
    if not ids:
        popularity = '<p class="muted">Нет свежих сведений.</p>'
    grouped = {}
    for key, version, n in m['module_versions']:
        grouped.setdefault(key,[]).append((version,n))
    module_groups = []
    for key in ids:
        versions = grouped.get(key,[])
        if not versions:
            module_groups.append(f'<div class="module-empty"><span>{esc(label(key))}</span><small>Нет данных о версиях</small></div>')
            continue
        content = table(['Версия','Установок'],[(f'<code>{esc(v)}</code>',num(n)) for v,n in versions])
        module_groups.append(f'<details class="module-group"><summary><span class="module-name">{esc(label(key))}</span><span class="summary-meta">{num(len(versions))} верс. <b>{num(counts.get(key,sum(n for _,n in versions)))}</b></span></summary>{content}</details>')
    module_versions = ''.join(module_groups)
    cards = ''.join([card('Всего зарегистрировано',total,'За всё время'),card('Новых за 24 часа',m['new_24h'],'Скользящее окно','accent'),card('Активны за 7 дней',m['active_7d'],f"{percent(m['active_7d'],total)} от всех регистраций"),card('Активны за 30 дней',active,f'{percent(active,total)} от всех регистраций')])
    timestamp = dt.datetime.now(dt.timezone.utc).strftime('%d.%m.%Y · %H:%M UTC')
    css = '''
:root{color-scheme:dark;--bg:#0e131a;--panel:#161e29;--line:#283546;--fg:#edf3fa;--muted:#9aadc2;--blue:#69b5e7;--green:#57c7a1;--amber:#e5b46a;--violet:#a69bf1;font-family:system-ui,-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;background:var(--bg);color:var(--fg)}
*{box-sizing:border-box}body{margin:0;padding:24px 24px 30px}main{max-width:1360px;margin:auto}h1,h2,p{margin:0}h1{font-size:clamp(23px,3vw,30px);letter-spacing:-.04em;line-height:1.2}h2{font-size:16px;letter-spacing:-.015em}p{line-height:1.55}.muted,.caption{color:var(--muted);font-size:12px;line-height:1.55}.eyebrow{font-size:10px;font-weight:700;letter-spacing:.16em;color:var(--blue);text-transform:uppercase;margin-bottom:7px}.head{display:flex;justify-content:space-between;align-items:flex-start;gap:12px;margin:0 0 20px}.head p{margin-top:5px}.stamp{text-align:right;font-size:12px;color:var(--muted);white-space:nowrap}.stamp strong{display:block;color:var(--fg);font-weight:550;margin-top:3px}.kpis{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:12px;margin-bottom:16px}.kpi,.panel{background:var(--panel);border:1px solid var(--line);border-radius:12px;min-width:0}.kpi{padding:14px 16px}.kpi strong{display:block;font-size:34px;line-height:1.2;font-variant-numeric:tabular-nums;letter-spacing:-.055em;margin:8px 0 4px}.kpi.accent strong{color:var(--green)}.panel{padding:16px 18px}.panel-head{display:flex;align-items:baseline;justify-content:space-between;gap:8px;flex-wrap:wrap;margin-bottom:14px}.overview{display:grid;grid-template-columns:minmax(0,1.85fr) minmax(0,1fr);align-items:start;gap:14px}.stack{display:grid;gap:14px}.chart-summary{display:flex;align-items:baseline;gap:10px;flex-wrap:wrap;margin:0 0 16px}.chart-summary strong{font-size:28px;letter-spacing:-.04em;font-variant-numeric:tabular-nums}.chart-summary span{font-size:12px;color:var(--muted)}.chart{display:grid;grid-template-columns:25px minmax(0,1fr);grid-template-rows:176px 22px;gap:7px 8px}.y-axis{display:flex;flex-direction:column;justify-content:space-between;color:var(--muted);font-size:10px;text-align:right;line-height:1}.plot{display:grid;grid-template-columns:repeat(30,minmax(0,1fr));gap:clamp(2px,.48vw,6px);height:100%;border-bottom:1px solid var(--line);background:repeating-linear-gradient(to top,transparent 0,transparent calc(25% - 1px),#283546 calc(25% - 1px),#283546 25%)}.day{height:100%;display:flex;align-items:flex-end;min-width:0}.daybar{background:var(--blue);border-radius:3px 3px 0 0;width:100%;min-height:0}.daybar.today{background:var(--green)}.day:hover .daybar{filter:brightness(1.35)}.x-axis{grid-column:2;display:flex;justify-content:space-between;color:var(--muted);font-size:10px}.chart-note{display:flex;align-items:center;gap:6px;flex-wrap:wrap;color:var(--muted);font-size:11px;margin:8px 0 0}.chart-note i{width:7px;height:7px;background:var(--blue);border-radius:2px}.chart-note span{margin-left:auto}.composition{display:flex;gap:2px;height:10px;border-radius:4px;overflow:hidden;background:var(--line);margin:0 0 14px}.track{height:6px;background:#293848;border-radius:4px;overflow:hidden}.track i,.composition i{display:block;height:100%;flex-shrink:0}.blue{background:var(--blue)}.green{background:var(--green)}.amber{background:var(--amber)}.violet{background:var(--violet)}.meter{margin:9px 0}.meter:last-child{margin-bottom:0}.meter-label{display:flex;justify-content:space-between;gap:8px;align-items:center;font-size:12px;margin-bottom:6px}.meter-value{display:flex;align-items:baseline;gap:9px;white-space:nowrap;font-variant-numeric:tabular-nums}.meter-value b{font-size:12px}.meter-value small{color:var(--muted);font-size:11px;min-width:44px;text-align:right}.section-head{display:flex;align-items:baseline;justify-content:space-between;gap:10px;flex-wrap:wrap;margin:22px 0 10px}.section-head h2{font-size:19px}.modules{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1.35fr);gap:14px;align-items:start}.coverage{padding:12px 14px;border:1px solid var(--line);border-radius:9px;margin-bottom:14px;background:#121923;display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap}.coverage b{font-variant-numeric:tabular-nums}.table-wrap{overflow:auto}table{width:100%;border-collapse:collapse;font-size:12px;line-height:1.4}th,td{text-align:left;padding:8px 9px;border-bottom:1px solid var(--line)}th{font-size:11px;color:var(--muted);font-weight:600;background:#141b25}td:last-child,th:last-child{text-align:right;font-variant-numeric:tabular-nums}tbody tr:last-child td{border-bottom:0}code{font:12px ui-monospace,SFMono-Regular,Consolas,monospace;overflow-wrap:anywhere;color:#d4e2f1}.tag{display:inline-flex;font-size:10px;font-weight:700;letter-spacing:.04em;border-radius:4px;padding:3px 6px;background:#293848;color:#c6d4e3}.tag.stable{background:#1b3d37;color:#87dfbd}.tag.beta{background:#3e3426;color:#f1ca8c}.tag.dev{background:#37314e;color:#c6bdf8}.module-group{border-bottom:1px solid var(--line)}.module-group:last-child{border-bottom:0}summary{cursor:pointer;list-style:none}summary::-webkit-details-marker{display:none}summary:before{content:'›';font-size:17px;color:var(--muted);margin-right:7px;display:inline-block}details[open]>summary:before{transform:rotate(90deg)}.module-group summary{display:flex;align-items:center;gap:4px;padding:9px 1px;font-size:12px}.module-name{font-weight:600;overflow-wrap:anywhere}.summary-meta{display:flex;align-items:center;gap:12px;margin-left:auto;color:var(--muted);font-size:11px;white-space:nowrap}.summary-meta b{font-size:13px;color:var(--fg);min-width:30px;text-align:right;font-variant-numeric:tabular-nums}.module-group .table-wrap{padding:0 0 8px 15px}.module-empty{display:flex;justify-content:space-between;align-items:center;gap:8px;font-size:12px;padding:10px 0;border-bottom:1px solid var(--line);color:var(--muted)}.module-empty small{font-size:11px;text-align:right}.module-empty:last-child{border-bottom:0}.daily-details{border-top:1px solid var(--line);margin-top:12px;padding-top:10px;font-size:12px;color:var(--muted)}.daily-details .table-wrap{max-height:250px;margin-top:8px}footer{font-size:11px;color:var(--muted);margin-top:18px;line-height:1.6}.sr-only{position:absolute;width:1px;height:1px;padding:0;margin:-1px;overflow:hidden;clip:rect(0,0,0,0);white-space:nowrap;border:0}summary:focus-visible{outline:2px solid var(--blue);outline-offset:3px;border-radius:3px}
@media(min-width:1051px){.overview>.panel{min-height:350px}.stack .panel{padding:14px 16px}.core-panel{margin-top:14px}}
@media(max-width:1050px){body{padding:16px}.overview{grid-template-columns:minmax(0,1.3fr) minmax(0,1fr)}.modules{grid-template-columns:1fr 1fr}.kpi strong{font-size:29px}}
@media(max-width:740px){body{padding:12px}.head{flex-direction:column;gap:8px}.stamp{text-align:left}.kpis{grid-template-columns:repeat(2,minmax(0,1fr));gap:8px}.kpi{padding:11px 12px}.kpi strong{font-size:28px}.overview,.modules{grid-template-columns:minmax(0,1fr);gap:10px}.panel{padding:13px 12px}.chart{grid-template-rows:145px 20px}.chart-note span{margin-left:0}.section-head{margin-top:18px}.core-panel{margin-top:10px}}
'''
    return f'''<!doctype html><html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>RouterForge — аналитика</title><style>{css}</style></head><body><main>
<header class="head"><div><div class="eyebrow">RouterForge / Analytics</div><h1>Статистика проекта</h1><p class="muted">Установки, активность и версии компонентов</p></div><div class="stamp">Снимок при открытии страницы<strong>{esc(timestamp)}</strong></div></header>
<section class="kpis" aria-label="Установки RouterForge">{cards}</section>
<section class="overview"><article class="panel"><div class="panel-head"><h2>Новые установки</h2><span class="muted">30 календарных дней</span></div>{trend}</article><div class="stack"><article class="panel"><div class="panel-head"><h2>Каналы</h2><span class="muted">{num(active)} · 30 дней</span></div><div class="composition">{composition}</div>{channel_rows}</article><article class="panel"><div class="panel-head"><h2>Архитектуры</h2><span class="muted">{num(covered)} отчётов устройств</span></div>{arch}</article></div></section>
<section class="panel core-panel"><div class="panel-head"><h2>Версии Core</h2><span class="muted">Активны 30 дней · до 15 версий</span></div>{core}</section>
<div class="section-head"><h2>Модули RouterForge</h2><span class="muted">Свежие диагностические снимки · 7 дней</span></div><div class="coverage"><span>Устройства с отчётом за 7 дней: <b>{num(covered)}</b></span><span class="muted">Без диагностики сведения о модулях не передаются</span></div>
<section class="modules"><article class="panel"><div class="panel-head"><h2>Популярность модулей</h2><span class="muted">Доля среди {num(covered)} установок</span></div>{popularity}</article><article class="panel"><div class="panel-head"><h2>Версии модулей</h2><span class="muted">Раскрой нужный модуль · до 60 сочетаний</span></div>{module_versions}</article></section>
<footer>Активность означает последнее обращение к Collector, а не текущее подключение. «Нет данных» не означает отсутствие установок. Нет отслеживания удаления, IP-адресов или истории посещений.</footer></main></body></html>'''


def run():
    password = os.environ.get("RF_ADMIN_PASSWORD", "")
    if len(password) < 20 or password in ("change-me", "changeme"):
        raise SystemExit("RF_ADMIN_PASSWORD must contain >=20 characters")
    Handler.store = Store(os.environ.get("RF_DB_PATH", "/data/telemetry.sqlite"))
    Handler.admin_password = password
    port = int(os.environ.get("RF_PORT", "8000"))
    httpd = ThreadingHTTPServer(("0.0.0.0", port), Handler)
    httpd.daemon_threads = True
    httpd.serve_forever()


if __name__ == "__main__":
    run()
