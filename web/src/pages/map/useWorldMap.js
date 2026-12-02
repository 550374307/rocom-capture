import { useState, useEffect } from 'react'
import { getWorldMap } from '../../api'

// 地名探索进度(精灵踪迹/露天对战/眠枭之星)——二开新增。
//
// 数据来自 /api/worldmap(后端从传送通知 0x015c 解析落库),
// 按地名聚合返回 [{camp, name, items:[{type, got, total}]}]。
// 传送后刷新(SSE 无对应事件,就按固定间隔 + 页面可见时拉一次,够用)。

export function useWorldMap(account) {
  const [list, setList] = useState([])
  const [open, setOpen] = useState(false)

  const load = () => getWorldMap().then((v) => setList(v || [])).catch(() => {})

  useEffect(() => {
    load()
    // 传送后数据才会变;这里每 30s 轻量刷一次,地图页常驻期间能跟上。
    const t = setInterval(load, 30000)
    return () => clearInterval(t)
  }, [account])

  return { list, open, setOpen }
}
