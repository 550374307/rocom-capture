"""UI 认知模型 —— 界面节点 + 转移边。

2026-12-09。用户要求:

> 「能通过逆向UI间的连接关系，来形成你对进行什么操作后能到什么UI
>   有个你自己的认知，形成你自己的数据库、认知模型吗」

## 三层数据

1. **界面节点**（node）
   - id / 名称 / 识别判据（模板）/ 可用元素（坐标）
2. **转移边**（edge）
   - from -> to，触发方式（按键 / 点击某元素）
3. **观察记录**（observation）
   - 每次实机验证的结果，用于给边打分

## 已知数据源

    F:/Portable/ui_assets_work/ui_specs/*.json    12 界面元素坐标
    /f/child-session-client/assets/scenes.json     19 场景 ID
    navdata/keybinding_resolved.json               68 键位
    navdata/umg_layout.json                        3148 蓝图

## 设计原则

- **边要带证据**。source 字段标明是「逆向推导」还是「实机验证」。
- **不猜**。没有实测过的边标 confidence=0，只在文档里留待验证。
- **可增量**。每次实机测试后 update_edge 写回。
"""

import json
import os

# 默认路径
GRAPH_PATH = "navdata/ui_graph.json"


class UIGraph:
    """UI 认知模型。"""

    def __init__(self, path=None):
        self.path = path or GRAPH_PATH
        self.nodes = {}     # id -> {name, aliases, spec, evidence}
        self.edges = []     # [{from, to, trigger, source, confidence, note}]
        self._load()

    # ── 持久化 ──────────────────────────────────────────
    def _load(self):
        if not self.path or not os.path.exists(self.path):
            return
        try:
            d = json.load(open(self.path, encoding="utf-8"))
            self.nodes = d.get("nodes") or {}
            self.edges = d.get("edges") or []
        except Exception:
            pass

    def save(self, path=None):
        p = path or self.path
        os.makedirs(os.path.dirname(p) or ".", exist_ok=True)
        json.dump({
            "version": 1,
            "nodes": self.nodes,
            "edges": self.edges,
        }, open(p, "w", encoding="utf-8"), ensure_ascii=False, indent=1)
        return p

    # ── 节点 ────────────────────────────────────────────
    def add_node(self, nid, name, aliases=None, spec=None, evidence=""):
        self.nodes[nid] = {
            "name": name,
            "aliases": aliases or [],
            "spec": spec,          # ui_specs 里的文件名（不含 .json）
            "evidence": evidence,
        }
        return nid

    def add_edge(self, src, dst, trigger, source="reverse", confidence=0.0,
                 note=""):
        """加一条转移边。

        trigger: {"kind": "key", "key": "start", "hold_ms": 120}
                 或 {"kind": "click", "elem": "地图", "ui": "主页"}
        source: "reverse"(逆向推导) / "measured"(实机验证) / "doc"(文档)
        confidence: 0~1，实机验证过给 1.0
        """
        for e in self.edges:
            if (e["from"] == src and e["to"] == dst
                    and e["trigger"] == trigger):
                # 已有则更新置信度
                if confidence > e.get("confidence", 0):
                    e["confidence"] = confidence
                    e["source"] = source
                    e["note"] = note or e.get("note", "")
                return
        self.edges.append({
            "from": src, "to": dst, "trigger": trigger,
            "source": source, "confidence": confidence, "note": note,
        })

    # ── 查询 ────────────────────────────────────────────
    def out_edges(self, nid, min_conf=0.0):
        return [e for e in self.edges
                if e["from"] == nid and e.get("confidence", 0) >= min_conf]

    def find_path(self, src, dst, max_depth=4, min_conf=0.5):
        """BFS 找路径。返回 [edge,...] 或 None。"""
        if src == dst:
            return []
        seen = {src}
        queue = [(src, [])]
        while queue:
            cur, path = queue.pop(0)
            if len(path) >= max_depth:
                continue
            for e in self.out_edges(cur, min_conf=min_conf):
                nxt = e["to"]
                if nxt in seen:
                    continue
                np_ = path + [e]
                if nxt == dst:
                    return np_
                seen.add(nxt)
                queue.append((nxt, np_))
        return None

    def describe(self):
        """人类可读的摘要。"""
        lines = ["节点 %d 个，边 %d 条" % (len(self.nodes), len(self.edges))]
        for nid, n in sorted(self.nodes.items()):
            outs = self.out_edges(nid)
            lines.append("  %-16s %s  (%d 条出边)" % (nid, n["name"], len(outs)))
        return chr(10).join(lines)


# ── 从现有数据构建 ──────────────────────────────────────
def build_from_specs(g, spec_dir):
    """从 ui_specs 目录导入界面节点。"""
    if not os.path.isdir(spec_dir):
        return 0
    n = 0
    for fn in sorted(os.listdir(spec_dir)):
        if not fn.endswith(".json"):
            continue
        name = fn[:-5]
        nid = "ui:" + name
        g.add_node(nid, name, spec=name,
                   evidence="ui_assets_work/ui_specs/" + fn)
        n += 1
    return n


def load_scene_ids(scenes_json):
    """读 child-session-client/assets/scenes.json 的场景清单。"""
    if not os.path.exists(scenes_json):
        return []
    d = json.load(open(scenes_json, encoding="utf-8"))
    return [(s.get("id"), s.get("display")) for s in (d.get("scenes") or [])]
