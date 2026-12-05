import { useState, useEffect } from 'react'
import { getMarkGroups, subscribe } from '../../api'

// 玩家地图自定义标记(0x0277)——二开新增。
//
// 玩家在地图上标的点(「143 米外的矿」这种)由抓包拿到世界坐标, 存 map_mark 表。
// 这里按 mark_type 分组, 供图层面板做「按种类显示」的开关。
//
// mark_type 是客户端选图标用的枚举, 游戏侧没有可靠的中文名(见后端 markTypeLabel),
// 所以分组标签是「标记 N」; 点自己的名字由玩家填, 逐点悬浮显示。
const LS_ON = 'map.marksOn'
const LS_TYPE = 'map.markTypes'   // 关掉的类型数组

const loadBool = (k) => { try { return localStorage.getItem(k) === '1' } catch { return false } }
const loadArr = (k) => {
  try {
    const v = JSON.parse(localStorage.getItem(k))
    return Array.isArray(v) ? v : []
  } catch { return [] }
}

export function useMarks(account, sceneRes) {
  const [groups, setGroups] = useState([])
  const [list, setList] = useState([])
  const [ver, setVer] = useState(0)
  const [on, setOn] = useState(() => loadBool(LS_ON))
  const [typeOff, setTypeOff] = useState(() => new Set(loadArr(LS_TYPE)))

  useEffect(() => {
    if (!account) return
    let alive = true
    getMarkGroups({ account, scene: sceneRes || undefined })
      .then((d) => {
        if (!alive) return
        setGroups(d.groups || [])
        setList(d.marks || [])
      })
      .catch(() => {})
    return () => { alive = false }
  }, [account, sceneRes, ver])

  useEffect(() => subscribe((msg) => {
    if (msg.type === 'mapmark') setVer((v) => v + 1)
  }), [account])

  const toggle = () => {
    setOn((v) => {
      const n = !v
      try { localStorage.setItem(LS_ON, n ? '1' : '0') } catch {}
      return n
    })
  }

  const toggleType = (t) => {
    setTypeOff((prev) => {
      const next = new Set(prev)
      if (next.has(t)) next.delete(t)
      else next.add(t)
      try { localStorage.setItem(LS_TYPE, JSON.stringify([...next])) } catch {}
      return next
    })
  }

  const marks = !on ? [] : list.filter((m) => !typeOff.has(m.type))

  return { groups, list, marks, on, typeOff, toggle, toggleType }
}
