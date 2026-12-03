import { useCallback, useEffect, useMemo, useRef, useState } from 'react'

// 世界点位库的显示状态管理（二开）。
//
// 8 大类（按 wiki）：传送和功能 / 首领战 / 特殊玩法 / 奖励资源 /
//                   商店 / 精灵生态 / 采集物 / 对战NPC
//
// 坐标换算：
//   点位库 x/y 是地图图层坐标，范围 x[-2030~3723] y[-1159~3416]
//   底图用 u/v∈[0,1]，线性映射即可与底图对齐

// 归一化基准 = **世界（底图）范围**，不是点位库自身的范围。
//
// 推导（三步换算，均有实测依据）：
//   1) 点位库 x/y  ->  世界米:  world = x + 3072 + 1731 = x + 4803
//                                  world = y + 2816 + 1231 = y + 4047
//      (3072/2816 来自 roco-tools 自己的导出注释; 1731/1231 用游戏内
//       传送点「恩佐的秘密实验室-入口」实测校准)
//   2) 底图覆盖的世界范围: x[2568~7610]m  y[3324~8114]m
//      (来自真实高度图 heightfield, 2521x2395 @2m)
//   3) 两者相减即得点位库坐标下的底图边界:
//      x[-2235~2807]  y[-723~4067]
//
// 用玩家实测验证: 玩家世界(4358,6912)m -> 点位库(-445,2865)
//   -> u=0.355 v=0.749，落在图内正确位置。
const MAP_X_MIN = -2235
const MAP_X_MAX = 2807
const MAP_Y_MIN = -723
const MAP_Y_MAX = 4067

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
  const [data, setData] = useState({})   // group -> points[]

  // 已发起请求的组（用 ref 避免触发重渲染）
  const askedRef = useRef(new Set())

  useEffect(() => {
    try {
      localStorage.setItem(LS_KEY, JSON.stringify(Array.from(enabled)))
    } catch {}
  }, [enabled])

  const toggleGroup = useCallback((name) => {
    setEnabled((prev) => {
      const s = new Set(prev)
      if (s.has(name)) s.delete(name); else s.add(name)
      return s
    })
  }, [])

  // 加载：每次 enabled 变化时，把还没拿到的组拉下来。
  // 注意不要再把 data 放进依赖里（否则 setData -> 重建 effect -> 死循环）。
  useEffect(() => {
    let alive = true
    for (const name of enabled) {
      if (askedRef.current.has(name)) continue
      askedRef.current.add(name)
      fetch('/api/world/points?group=' + encodeURIComponent(name))
        .then((r) => r.json())
        .then((v) => {
          if (!alive) return
          if (v && Array.isArray(v.points)) {
            setData((prev) => (prev[name] ? prev : { ...prev, [name]: v.points }))
          } else {
            askedRef.current.delete(name)   // 失败允许重试
          }
        })
        .catch(() => { if (alive) askedRef.current.delete(name) })
    }
    return () => { alive = false }
  }, [enabled])

  // 已勾选且已加载的点位，换算成 u/v
  const visible = useMemo(() => {
    const out = []
    for (const g of enabled) {
      const pts = data[g]
      if (!pts) continue
      for (let i = 0; i < pts.length; i++) {
        const p = pts[i]
        const [u, v] = toUV(p.x, p.y)
        out.push({ g, n: p.n, t: p.t, x: p.x, y: p.y, u, v, k: g + ':' + i })
      }
    }
    return out
  }, [enabled, data])

  return {
    enabled, toggleGroup,
    collected, setCollected,
    toggleCollect: () => setCollected((v) => !v),
    visible,
    loaded: Object.keys(data).length,
  }
}
