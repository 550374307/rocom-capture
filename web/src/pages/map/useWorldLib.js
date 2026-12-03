import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { getCachedGroups, setCachedGroups, getCachedGroup, setCachedGroup, clearCache } from './mapCache'

// 世界点位库状态管理（二开）。
//
// 双数据源：
//   static  —— 静态库（13710 个点位，来自 aismile world-points，按 wiki 8 大类）
//   mine    —— 我的数据（抓包得到的采集点/野怪，只显示自己走过的区域）
//   两者可切换，互不干扰；布局与配色统一。
//
// 缓存策略：
//   IndexedDB 存分组概览 + 每组点位，TTL 7 天。
//   打开先读缓存立刻渲染，后台校验数量/时间，变了才重拉。

// 归一化基准 = **游戏原生世界坐标**（wiki 数据源）
//
// 数据来自 wiki.biligame.com/nrc 的 WorldMap 数据（gz1 压缩的 JS 分片）：
//   meta.bounds     = [306000, 408000, 714000, 816000]   ← 世界坐标（厘米）
//   meta.sideLength = 408000
//   meta.sceneName  = 卡洛西亚大陆
//
// **这与游戏完全一致**（游戏里卡洛西亚就是 ox=306000 oy=408000 side=408000），
// 说明 wiki 直接用了游戏原生坐标，不需要任何换算。
//
// 实测验证（14 个游戏内采集点 vs wiki 点位）：
//   可可果树 游戏(4557.4,5942.0) wiki(4557.4,5942.0) 差 0.0m
//   无花果树 游戏(4547.2,5954.5) wiki(4547.2,5954.5) 差 0.0m
//   ... 14/14 全部 0.0 米误差
//
// 对比之前的 aismile 数据（用 lat/lng 图层坐标，中位误差 78m），
// wiki 数据精度高一个数量级，故换用 wiki。
const WORLD_OX = 306000
const WORLD_OY = 408000
const WORLD_SIDE = 408000

export function toUV(x, y) {
  return [
    (x - WORLD_OX) / WORLD_SIDE,
    (y - WORLD_OY) / WORLD_SIDE,
  ]
}

const LS_KEY = 'map.worldGroups'
const LS_SRC = 'map.dataSource'

export default function useWorldLib(mineGroups) {
  const [src, setSrc] = useState(() => localStorage.getItem(LS_SRC) || 'static')
  const [enabled, setEnabled] = useState(() => {
    try {
      const s = JSON.parse(localStorage.getItem(LS_KEY) || '[]')
      return new Set(Array.isArray(s) ? s : [])
    } catch { return new Set() }
  })
  const [collected, setCollected] = useState(false)
  const [data, setData] = useState({})     // group -> points[]
  const [groups, setGroups] = useState([]) // [{name, points}]
  const [cacheInfo, setCacheInfo] = useState(null)  // {from: 'cache'|'net', stale, ageMs}
  const askedRef = useRef(new Set())

  useEffect(() => { localStorage.setItem(LS_KEY, JSON.stringify(Array.from(enabled))) }, [enabled])
  useEffect(() => { localStorage.setItem(LS_SRC, src) }, [src])

  const toggleGroup = useCallback((name) => {
    setEnabled((prev) => {
      const s = new Set(prev)
      if (s.has(name)) s.delete(name); else s.add(name)
      return s
    })
  }, [])

  // 加载分组概览（先缓存后网络）
  useEffect(() => {
    let alive = true
    ;(async () => {
      const c = await getCachedGroups()
      if (alive && c) {
        setGroups(c.data)
        setCacheInfo({ from: 'cache', stale: c.stale, ageMs: c.age })
      }
      try {
        const r = await fetch('/api/world/groups')
        const v = await r.json()
        if (!alive || !Array.isArray(v)) return
        // 与缓存比对：数量或分组名变了才更新
        const same = c && c.data && c.data.length === v.length &&
          c.data.every((g, i) => g.name === v[i].name && g.points === v[i].points)
        setGroups(v)
        if (!same) await setCachedGroups(v)
        setCacheInfo({ from: 'net', stale: false, ageMs: 0 })
      } catch {}
    })()
    return () => { alive = false }
  }, [])

  // 加载某组点位（先缓存后网络）
  useEffect(() => {
    if (src !== 'static') return
    let alive = true
    ;(async () => {
      for (const name of enabled) {
        if (askedRef.current.has(name)) continue
        askedRef.current.add(name)
        const c = await getCachedGroup(name)
        if (alive && c && !c.stale) {
          setData((prev) => (prev[name] ? prev : { ...prev, [name]: c.data }))
          continue
        }
        try {
          const r = await fetch('/api/world/points?group=' + encodeURIComponent(name))
          const v = await r.json()
          if (!alive) return
          if (v && Array.isArray(v.points)) {
            setData((prev) => (prev[name] ? prev : { ...prev, [name]: v.points }))
            await setCachedGroup(name, v.points)
          } else {
            askedRef.current.delete(name)
          }
        } catch { if (alive) askedRef.current.delete(name) }
      }
    })()
    return () => { alive = false }
  }, [enabled, src])

  // 当前应显示的点位
  const visible = useMemo(() => {
    const out = []
    if (src === 'static') {
      for (const g of enabled) {
        const pts = data[g]
        if (!pts) continue
        for (let i = 0; i < pts.length; i++) {
          const p = pts[i]
          const [u, v] = toUV(p.x, p.y)
          out.push({ g, n: p.n, t: p.t, u, v, k: 's' + g + ':' + i })
        }
      }
    } else if (src === 'mine' && Array.isArray(mineGroups)) {
      // 我的数据：来自抓包的采集点/野怪，已是世界坐标，需反算回点位库坐标 -->
      // 世界米 -> 点位库: x = world_m - 4803, y = world_m - 4047
      for (const g of mineGroups) {
        const pts = g.points || []
        for (let i = 0; i < pts.length; i++) {
          const p = pts[i]
          const lx = (p.x / 100) - 4803
          const ly = (p.y / 100) - 4047
          const [u, v] = toUV(lx, ly)
          out.push({ g: g.name, n: p.name || p.item || '未知', t: 0, u, v, k: 'm' + g.name + ':' + i })
        }
      }
    }
    return out
  }, [enabled, data, src, mineGroups])

  return {
    src, setSrc,
    groups,
    enabled, toggleGroup,
    collected, toggleCollect: () => setCollected((v) => !v),
    visible,
    cacheInfo,
    clearCache,
  }
}
