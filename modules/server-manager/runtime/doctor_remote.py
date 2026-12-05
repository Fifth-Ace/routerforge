"""Fixed, read-only F13 observer program. JSON on stdin; no shell arguments from targets."""
import datetime as dt
import http.client
import ipaddress
import json
import shutil
import signal
import socket
import ssl
import subprocess
import sys
import time


def utc():
    return dt.datetime.now(dt.timezone.utc).isoformat(timespec='milliseconds').replace('+00:00', 'Z')


def allowed(ip):
    ip = ipaddress.ip_address(ip)
    if isinstance(ip, ipaddress.IPv6Address) and ip.ipv4_mapped:
        ip = ip.ipv4_mapped
    return not (ip.is_unspecified or ip.is_loopback or ip.is_link_local or ip.is_multicast or
                ip in (ipaddress.ip_address('255.255.255.255'), ipaddress.ip_address('100.100.100.200'),
                       ipaddress.ip_address('168.63.129.16'), ipaddress.ip_address('fd00:ec2::254')) or
                (ip.version == 4 and ip in ipaddress.ip_network('192.0.0.0/24')))


def timeout(*_):
    raise TimeoutError('probe deadline')


def check(t):
    started = time.monotonic()
    r = dict(targetId=t['id'], protocol=t['protocol'], startedAt=utc(), status='down', errorCode='NETWORK_FAILED')
    try:
        protocol, host, port, path = (t[x] for x in ('protocol', 'host', 'port', 'path'))
        if protocol not in ('dns','tcp','tls','http','https','icmp') or not isinstance(host, str) or not host or len(host) > 253:
            raise ValueError('target')
        if not isinstance(port, int) or not 0 <= port <= 65535 or (protocol not in ('dns','icmp') and port < 1):
            raise ValueError('port')
        if not isinstance(path, str) or not path.startswith('/') or len(path) > 1024 or any(ord(c) < 33 or ord(c) > 126 for c in path):
            raise ValueError('path')
        signal.alarm(6)
        addresses = list(dict.fromkeys(x[4][0] for x in socket.getaddrinfo(host, port or None, type=socket.SOCK_STREAM)))
        if not addresses:
            r['errorCode'] = 'DNS_EMPTY'
            return r
        if protocol == 'dns':
            r.update(status='up', errorCode='', dnsAnswers=addresses[:16])
            return r
        if not all(allowed(a) for a in addresses):
            r.update(status='unsupported', errorCode='ADDRESS_BLOCKED')
            return r
        ip = addresses[0]
        if protocol == 'icmp':
            binary = shutil.which('ping')
            if not binary:
                r.update(status='unsupported', errorCode='PING_UNAVAILABLE')
                return r
            args = [binary] + (['-6'] if ':' in ip else []) + ['-c','1','-W','2',ip]
            p = subprocess.run(args, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=4, check=False)
            if p.returncode == 0:
                r.update(status='up', errorCode='')
            else:
                r['errorCode'] = 'ICMP_FAILED'
            return r
        with socket.create_connection((ip, port), timeout=4) as raw:
            raw.settimeout(4)
            if protocol == 'tcp':
                r.update(status='up', errorCode='')
                return r
            if protocol in ('https', 'tls'):
                with ssl.create_default_context().wrap_socket(raw, server_hostname=host) as conn:
                    if protocol == 'tls':
                        r.update(status='up', errorCode='')
                        return r
                    http_check(conn, host, port, path, r)
            else:
                http_check(raw, host, port, path, r)
    except socket.gaierror:
        r['errorCode'] = 'DNS_FAILED'
    except ssl.SSLCertVerificationError:
        r['errorCode'] = 'TLS_CERTIFICATE'
    except ssl.SSLError:
        r['errorCode'] = 'TLS_FAILED'
    except (TimeoutError, subprocess.TimeoutExpired):
        r['errorCode'] = 'TIMEOUT'
    except ConnectionRefusedError:
        r['errorCode'] = 'TCP_REFUSED'
    except (ValueError, KeyError, TypeError):
        r.update(status='unsupported', errorCode='INVALID_TARGET')
    except (OSError, http.client.HTTPException):
        r['errorCode'] = 'NETWORK_FAILED'
    finally:
        signal.alarm(0)
        r.update(finishedAt=utc(), latencyMs=int((time.monotonic()-started)*1000))
    return r


def http_check(sock, host, port, path, r):
    # Connect to the checked DNS answer, but preserve Host/SNI and verify TLS.
    authority = ('[' + host + ']' if ':' in host else host) + ':' + str(port)
    client = http.client.HTTPConnection(host, port, timeout=4)
    client.sock = sock
    try:
        client.request('HEAD', path, headers={'Host': authority, 'Connection': 'close'})
        response = client.getresponse()
        code = response.status
        response.close()
        r.update(httpStatus=code, status='up' if 200 <= code < 400 else 'http-error',
                 errorCode='' if 200 <= code < 400 else 'HTTP_STATUS')
    finally:
        client.close()


def main():
    signal.signal(signal.SIGALRM, timeout)
    raw = sys.stdin.buffer.read(32769)
    if len(raw) > 32768:
        raise ValueError('request too large')
    data = json.loads(raw)
    if not isinstance(data, list) or not 1 <= len(data) <= 16:
        raise ValueError('target count')
    for t in data:
        # One small result per line allows progress and preserves completed probes.
        print(json.dumps(check(t), separators=(',', ':')), flush=True)


if __name__ == '__main__':
    main()
