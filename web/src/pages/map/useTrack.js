import { useEffect, useState, useRef } from 'react'

// 玩家轨迹热力数据(2026-12-09 新增)。
//
// 数据来源: /api/script/passable —— 别的玩家走过的格子聚合。
// 为什么有用: 静态地形只推「能不能站」, 推不出「这条路实际通不通」
// (坡度/碰撞体/水面), 而别人走过 = 实测证明能走。
//
// 刷新策略: 轨迹是持续积累的, 但变化不快。
//   60s 轮询一次足够; 页面不可见时暂停。

const REFRESH_MS = 60000

export default function useTrack(account, opts = {}) {
  const { grid = 200, min = 1, limit = 3000 } = opts
  const [cells, setCells] = useState([])
  const [stats, setStats] = useState({ total: 0, gridCm: grid, minVisit: min })
  const [err, setErr] = useState(null)
  const alive = useRef(true)

  useEffect(() => {
    alive.current = true
    return () => { alive.current = false }
  }, [])

  useEffect(() => {
    let timer = null

    const load = async () => {
      try {
        const q = new URLSearchParams({ grid: String(grid), min: String(min), limit: String(limit) })
        if (account) q.set('account', account)
        const r = await fetch('/api/script/passable?' + q.toString())
        const d = await r.json()
        if (!alive.current) return
        if (!d.ok) {
          setErr(d.error || 'passable 失败')
          setCells([])
          return
        }
        setErr(null)
        setCells(d.cells || [])
        setStats({ total: d.total || 0, gridCm: d.gridCm || grid, minVisit: d.minVisit || min })
      } catch (e) {
        if (alive.current) setErr(String(e.message || e))
      }
    }

    const tick = () => {
      if (document.visibilityState === 'visible') load()
    }
    tick()
    timer = setInterval(tick, REFRESH_MS)
    return () => { if (timer) clearInterval(timer) }
  }, [account, grid, min, limit])

  return { cells, stats, err }
}