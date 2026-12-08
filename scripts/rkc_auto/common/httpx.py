import json
import socket
import time
import urllib.error
import urllib.request

from . import PAD, RO, CTX

# 固定重试间隔（秒）。不指数退避 —— 游戏自动化里指数退避是负优化。
# 借鉴 child-session-client: '固定 2 秒重试（之前是指数退避 2s→4s→…→30s，
# 导致游戏窗口启动后裁剪迟迟不生效）'
RETRY_DELAY_S = 0.6


def _retryable(exc):
    # 只有连接层/临时性失败才值得重试。
    # HTTP 4xx（除 429）重试无意义 —— 请求本身有问题。
    if isinstance(exc, urllib.error.HTTPError):
        return exc.code in (429, 502, 503, 504)
    if isinstance(exc, (socket.timeout, TimeoutError)):
        return True
    if isinstance(exc, urllib.error.URLError):
        r = exc.reason
        if isinstance(r, (socket.timeout, ConnectionRefusedError,
                          ConnectionResetError, ConnectionAbortedError)):
            return True
        if isinstance(r, OSError):
            return True
        return False
    return False


def _url(base, path):
    if str(path).startswith('http'):
        return path
    return base + path


def get_json(path, base=None, timeout=8.0, retries=1):
    # GET 并解析 JSON。失败返回 {'err': ...}，不抛异常。
    url = _url(base or RO, path)
    last = ''
    for attempt in range(retries + 1):
        try:
            with urllib.request.urlopen(url, context=CTX, timeout=timeout) as r:
                return json.loads(r.read().decode())
        except Exception as e:
            last = '%s: %s' % (type(e).__name__, str(e)[:70])
            if attempt >= retries or not _retryable(e):
                break
            time.sleep(RETRY_DELAY_S)
    return {'err': last}


def post_json(path, payload=None, base=None, timeout=15.0, retries=1):
    # POST JSON。失败返回 {'err': ...}。
    url = _url(base or PAD, path)
    data = json.dumps(payload).encode() if payload is not None else None
    last = ''
    for attempt in range(retries + 1):
        try:
            req = urllib.request.Request(
                url, data=data,
                headers={'Content-Type': 'application/json'})
            with urllib.request.urlopen(req, timeout=timeout) as r:
                body = r.read().decode()
            return json.loads(body) if body else {}
        except Exception as e:
            last = '%s: %s' % (type(e).__name__, str(e)[:70])
            if attempt >= retries or not _retryable(e):
                break
            time.sleep(RETRY_DELAY_S)
    return {'err': last}


def health(base=None, timeout=4.0):
    # 探活。返回 (ok, 详情)。
    # 三态借鉴 child-session-client 的 Test-Pipe:
    #   OK 连得上 / Denied 连得上但被拒 / Missing 连不上
    url = _url(base or PAD, '/health')
    try:
        with urllib.request.urlopen(url, context=CTX, timeout=timeout) as r:
            return True, 'OK'
    except urllib.error.HTTPError as e:
        if e.code in (401, 403):
            return False, 'Denied(%d)' % e.code
        return False, 'HTTP %d' % e.code
    except urllib.error.URLError as e:
        return False, 'Missing(%s)' % str(getattr(e, 'reason', e))[:40]
    except Exception as e:
        return False, '%s: %s' % (type(e).__name__, str(e)[:40])
