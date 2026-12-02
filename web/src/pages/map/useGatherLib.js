import { useState, useEffect, useCallback } from 'react'

// 采集点库(二开新增)。
//
// 与 useGathers 的区别:
//   useGathers  = 实时 SSE,只显示「当前场景、当前还没被采走」的点(采集物是场景实体,
//                 采走后服务器不再下发,所以它天然只增不减、换场景清空);
//   useGatherLib = 历史累积库,来自 /api/script/gathers,包含**跑过的所有场景**记录,
//                 即使现在已被采走、或人不在那个场景,也查得到。
//
// 用途:自动采矿脚本的前置「踩点」界面——先看清哪个场景有哪些采集点、坐标各是多少,
// 再把它们串成跑图路线。

export function useGatherLib(account) {
  const [open, setOpen] = useState(false)
  const [stats, setStats] = useState({ total: 0, byScene: {} })
  const [scene, setScene] = useState(0)      // 0 = 全部
  const [list, setList] = useState([])
  const [loading, setLoading] = useState(false)

  // 覆盖统计(哪些场景已有数据)
  const loadStats = useCallback(() => {
    fetch('/api/gather/stats' + (account ? '?account=' + encodeURIComponent(account) : ''))
      .then((r) => r.json())
      .then((v) => setStats(v || { total: 0, byScene: {} }))
      .catch(() => {})
  }, [account])

  // 指定场景的采集点
  const loadList = useCallback((sceneRes) => {
    setLoading(true)
    const q = new URLSearchParams()
    if (account) q.set('account', account)
    if (sceneRes) q.set('scene', sceneRes)
    fetch('/api/script/gathers?' + q.toString())
      .then((r) => r.json())
      .then((v) => setList(Array.isArray(v) ? v : []))
      .catch(() => setList([]))
      .finally(() => setLoading(false))
  }, [account])

  useEffect(() => { if (open) loadStats() }, [open, loadStats])
  useEffect(() => { if (open) loadList(scene) }, [open, scene, loadList])

  // 按采集物名归并计数(界面上先看「这个场景有哪些种类」)
  const byName = {}
  for (const p of list) {
    const k = p.item || p.name || ('cfg' + p.cfgId)
    if (!byName[k]) byName[k] = { name: k, cfgId: p.cfgId, count: 0, points: [] }
    byName[k].count++
    byName[k].points.push(p)
  }
  const groups = Object.values(byName).sort((a, b) => b.count - a.count)

  return { open, setOpen, stats, scene, setScene, list, groups, loading, loadStats, loadList }
}
