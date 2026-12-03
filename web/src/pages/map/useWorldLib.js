import { useCallback, useEffect, useMemo, useRef, useState } from 'react'

// 世界点位库的显示状态管理（二开）。
//
// 职责：
//   1. 记住哪些分组被勾选（localStorage 持久化）
//   2. 按需拉取各分组的点位（带缓存，避免重复请求）
//   3. 把图层坐标 (lng/lat) 换算成底图归一化 u/v
//
// 坐标换算（关键）：
//   点位库的 x/y 是地图图层坐标，范围约 x[-2030~3723] y[-1159~3416]
//   底图口径是 u/v∈[0,1]，需要线性映射。
//   用实测锚点反推：玩家世界坐标(m) 与此处 player.u/v 已知，
//   而点位库与世界坐标的关系是 x_world_m ≈ grid_x + 1731（已校准）。
//   这里直接用地图坐标范围做归一化，与底图对齐。

const MAP_X_MIN = -2030
const MAP_X_MAX = 3723
const MAP_Y_MIN = -1159
const MAP_Y_MAX = 3416

export function toUV(x, y) {
  return [
    (x - MAP_X_MIN) / (MAP_X_MAX - MAP_X_MIN),
    (y - MAP_Y_MIN) / (MAP_Y_MAX - MAP_Y_MIN),
  ]
}

const LS_KEY = 'map.worldGroups'

export default function useWorldLib() {
  const [enabled, setEnabled] = useState(() => {
    try {
      const s = JSON.parse(localStorage.getItem(LS_KEY) || '[]')
      return new Set(Array.isArray(s) ? s : [])
    } catch { return new Set() }
  })
  const [collected, setCollected] = useState(false)
  const [data, setData] = useState({})        // group -> points[]
  const loadingRef = useRef(new Set())

  // 持久化
  useEffect(() => {
    try { localStorage.setItem(LS_KEY, JSON.stringify(Array.from(enabled))) } catch {}
  }, [enabled])

  const toggleGroup = useCallback((name) => {
    setEnabled((prev) => {
      const s = new Set(prev)
      if (s.has(name)) s.delete(name); else s.add(name)
      return s
    })
  }, [])

  // 按需加载某组
  const ensure = useCallback((name) => {
    if (data[name] || loadingRef.current.has(name)) return
    loadingRef.current.add(name)
    fetch('/api/world/points?group=' + encodeURIComponent(name))
      .then((r) => r.json())
      .then((v) => {
        if (v && Array.isArray(v.points)) {
          setData((prev) => ({ ...prev, [name]: v.points }))
        }
      })
      .catch(() => {})
  }, [data])

  // 勾选的分组自动加载
  useEffect(() => {
    for (const g of enabled) ensure(g)
  }, [enabled, ensure])

  // 当前应显示的点位（已换算 u/v）
  const visible = useMemo(() => {
    const out = []
    for (const g of enabled) {
      const pts = data[g]
      if (!pts) continue
      for (const p of pts) {
        const [u, v] = toUV(p.x, p.y)
        out.push({ ...p, g, u, v })
      }
    }
    return out
  }, [enabled, data])

  return {
    enabled, toggleGroup, collected,
    setCollected, toggleCollect: () => setCollected((v) => !v),
    visible, data, ensure,
  }
}
