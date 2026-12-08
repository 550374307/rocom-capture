"""rkc HTTP 客户端：虚拟手柄 + 场景识别。"""
import json
import urllib.request

RKC = "http://127.0.0.1:8765"

class PadError(RuntimeError):
    pass

def _post(path, body, timeout=15):
    req = urllib.request.Request(RKC + path,
        data=json.dumps(body).encode(),
        headers={"Content-Type": "application/json"}, method="POST")
    with urllib.request.urlopen(req, timeout=timeout) as r:
        return json.loads(r.read())

def _get(path, timeout=15):
    with urllib.request.urlopen(RKC + path, timeout=timeout) as r:
        return json.loads(r.read())

def stick(lx, ly, ms):
    """推左摇杆。lx/ly: -32768~32767，ms: 保持毫秒。"""
    return _post("/pad/stick", {"lx": int(lx), "ly": int(ly), "ms": int(ms)}, timeout=ms/1000.0 + 8)

def rstick(rx, ry, ms):
    return _post("/pad/rstick", {"rx": int(rx), "ry": int(ry), "ms": int(ms)}, timeout=ms/1000.0 + 8)

def press(key, ms=300):
    return _post("/pad/press", {"keys": key, "ms": int(ms)}, timeout=ms/1000.0 + 8)

def trigger(side, value=255, ms=500):
    return _post("/pad/trigger", {"side": side, "value": int(value), "ms": int(ms)}, timeout=ms/1000.0 + 8)

def neutral():
    return _post("/pad/neutral", {})

def scene(timeout=20):
    return _get("/scene", timeout=timeout)

def pad_state():
    return _get("/pad/state")

def health():
    return _get("/health")
