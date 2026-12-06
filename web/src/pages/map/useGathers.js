import { useState, useEffect } from 'react'
import { getGatherPoints, subscribe } from '../../api'

// 野外可采集物(矿物/果树/花)——二开新增。
//
// 数据来源: GET /api/script/gather_points —— wiki_poi.json 的 wt_gather(3932 个静态点)
// + 后端按 AOI 实测推断的状态(1=未采集 / 2=已采集 / 0=未确认)。
//
// 两种开关, 各管一件事:
//   图层开关(on)      这个图层画不画
//   种类开关(kindOn)  每种矿物/花各画不画, 图标用它自己的图(gather_<iconId>.webp)
//   采集模式(collectOn)  只显示还没采的(隐藏已采集)
const LS_ON = 'map.gatherOn'
const LS_KIND = 'map.gatherKindsOn' // 开启的种类名数组, 默认全关(开了哪项才显示哪项)
const LS_COLLECT = 'map.gatherCollect'

const loadBool = (k) => { try { return localStorage.getItem(k) === '1' } catch { return false } }
const loadArr = (k) => {
  try {
    const v = JSON.parse(localStorage.getItem(k))
    return Array.isArray(v) ? v : []
  } catch { return [] }
}

export function useGathers(account, sceneRes) {
  const [pts, setPts] = useState([])
  const [stats, setStats] = useState({ total: 0, unpicked: 0, collected: 0, unknown: 0 })
  const [groups, setGroups] = useState([])      // [{name,icon,total,unpicked,collected}]
  const [ver, setVer] = useState(0)
  const [on, setOn] = useState(() => loadBool(LS_ON))
  const [collectOn, setCollectOn] = useState(() => loadBool(LS_COLLECT))
  const [kindOn, setKindOn] = useState(() => new Set(loadArr(LS_KIND)))

  useEffect(() => {
    if (!sceneRes) return
    let alive = true
    getGatherPoints({ account, res: sceneRes })
      .then((d) => {
        if (!alive) return
        setPts(d.points || [])
        setGroups(d.groups || [])
        setStats({
          total: d.total || 0, unpicked: d.unpicked || 0,
          collected: d.collected || 0, unknown: d.unknown || 0,
        })
      })
      .catch(() => {})
    return () => { alive = false }
  }, [account, sceneRes, ver])

  useEffect(() => subscribe((msg) => {
    if (msg.type === 'gather' || msg.type === 'gather_state') setVer((v) => v + 1)
  }), [account])

  const toggle = () => {
    setOn((v) => {
      const n = !v
      try { localStorage.setItem(LS_ON, n ? '1' : '0') } catch {}
      return n
    })
  }

  const toggleCollect = () => {
    setCollectOn((v) => {
      const n = !v
      try { localStorage.setItem(LS_COLLECT, n ? '1' : '0') } catch {}
      return n
    })
  }

  // 种类开关: 关掉的名字进黑名单(默认全开, 这样新种出现时不会悄悄消失)
  const toggleKind = (name) => {
    setKindOn((prev) => {
      const next = new Set(prev)
      if (next.has(name)) next.delete(name)
      else next.add(name)
      try { localStorage.setItem(LS_KIND, JSON.stringify([...next])) } catch {}
      return next
    })
  }

  // 采集模式下隐藏已采集的点(与眠枭之星收集模式一致); 未确认的照常显示。
  const marks = !on ? [] : pts.filter((p) => {
    if (!kindOn.has(p.name)) return false
    if (collectOn && p.state === 2) return false
    return true
  })

  return {
    pts, marks, stats, groups, on, collectOn, kindOn,
    toggle, toggleCollect, toggleKind,
  }
}
