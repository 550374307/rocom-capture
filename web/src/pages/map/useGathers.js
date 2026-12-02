import { useState, useEffect } from 'react'
import { subscribe } from '../../api'

// 野外可采集物(矿物/果树/魔法石)——二开新增。
//
// 后端从 0x014a 实体快照里挑出可采集 NPC(gamedata.GatherNpcInfo 白名单),经 SSE
// "gather" 广播 {scene, add:[{actorId,cfgId,name,item,quality,x,y,z}]}。
// 采集物是 NPC 实体:未采集的才下发,采走后服务器不再给,所以这里只增不删
// （同一 actorId 重复收到按 key 去重）。换场景时清空。
export function useGathers(account, sceneRes) {
  const [list, setList] = useState([])   // [{actorId,cfgId,name,item,quality,x,y,z,scene}]
  const [on, setOn] = useState(() => {
    try { return localStorage.getItem('map.gatherOn') === '1' } catch { return false }
  })

  // 换场景清空(采集物是场景内的)
  useEffect(() => { setList([]) }, [sceneRes])

  useEffect(() => subscribe((msg) => {
    if (msg.type !== 'gather') return
    const d = msg.data || {}
    const add = d.add || []
    if (add.length === 0) return
    setList((prev) => {
      const seen = new Set(prev.map((p) => p.actorId))
      const next = prev.slice()
      for (const a of add) {
        if (!seen.has(a.actorId)) {
          seen.add(a.actorId)
          next.push({ ...a, scene: d.scene })
        }
      }
      return next
    })
  }), [account])

  const toggle = () => {
    setOn((v) => {
      const n = !v
      try { localStorage.setItem('map.gatherOn', n ? '1' : '0') } catch {}
      return n
    })
  }

  // 只画当前场景的点
  const marks = on ? list.filter((p) => !sceneRes || p.scene === sceneRes) : []

  return { list, marks, on, toggle }
}
