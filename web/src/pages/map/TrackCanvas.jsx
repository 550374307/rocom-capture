import { useEffect, useRef } from 'react'

// 玩家轨迹热力图层(Canvas 渲染, 2026-12-09 新增)。

// 画在底图上的「别人走过哪里」: 
//   visits 越大颜色越深 -> 这是大多数玩家实际走的路线
//   actors >= 2        -> 多个不同玩家都走过, 交叉验证过可通行
//   z 落差 > 500cm     -> 标注(能不能飞/有无悬崖)

// 坐标系与 GatherCanvas 一致: 地图层边长 base = min(vp.w, vp.h) * zoom,
// 世界坐标经 mapPx 归一化后乘 base。

const CELL_MIN_PX = 2.5   // 格子小于这个像素就不画(避免糊成一片)
const MAX_TEX = 8192      // 与 GatherCanvas 一致的纹理上限

// visits -> 颜色(绿系, 越深越常走)
function colorOf(visits, actors) {
  // 单人走过: 黄绿; 多人验证: 深绿
  const t = Math.min(1, Math.log(1 + visits) / Math.log(11))  // 1->0.29, 10->1
  const multi = actors >= 2
  if (multi) {
    const a = 0.18 + 0.55 * t
    return 'rgba(34,197,94,' + a.toFixed(3) + ')'   // 深绿
  }
  const a = 0.14 + 0.40 * t
  return 'rgba(163,230,53,' + a.toFixed(3) + ')'     // 黄绿
}

export default function TrackCanvas({ cells, mapPx, focusRef, zoom, vp, showRough }) {
  const ref = useRef(null)

  const draw = () => {
    const cv = ref.current
    if (!cv || !mapPx) return
    const dpr = window.devicePixelRatio || 1
    const w = Math.max(1, Math.round(mapPx))
    const tex = Math.min(MAX_TEX, Math.round(w * dpr))
    const scale = tex / w

    cv.style.width = w + 'px'
    cv.style.height = w + 'px'
    if (cv.width !== tex) { cv.width = tex; cv.height = tex }

    const ctx = cv.getContext('2d')
    if (!ctx) return
    ctx.setTransform(1, 0, 0, 1, 0, 0)
    ctx.clearRect(0, 0, tex, tex)

    const f = focusRef && focusRef.current
    if (!f) return

    // 世界坐标 -> 画布像素
    // focus 提供 mapPx 对应的世界范围(worldSize)与中心(ox, oy)
    const worldSize = f.worldSize || 408000
    const ox = f.ox != null ? f.ox : 0
    const oy = f.oy != null ? f.oy : 0
    const pxPerWorld = w / worldSize
    const cellPx = (cells.__gridCm || 200) * pxPerWorld * scale

    if (cellPx < CELL_MIN_PX) return   // 太小, 画了也看不清

    for (const c of cells) {
      if (c.visits < 1) continue
      if (!showRough && c.actors < 2 && c.visits < 3) continue
      const sx = (c.gx - ox) * pxPerWorld * scale
      const sy = (c.gy - oy) * pxPerWorld * scale
      if (sx + cellPx < 0 || sy + cellPx < 0 || sx > tex || sy > tex) continue
      ctx.fillStyle = colorOf(c.visits, c.actors)
      ctx.fillRect(sx, sy, cellPx, cellPx)
      // 落差标记: z 差超过 5m 说明这里能上下跳/有悬崖
      const dz = (c.maxZ || 0) - (c.minZ || 0)
      if (dz > 500) {
        ctx.strokeStyle = 'rgba(239,68,68,0.75)'
        ctx.lineWidth = Math.max(1, cellPx * 0.12)
        ctx.strokeRect(sx, sy, cellPx, cellPx)
      }
    }
  }

  useEffect(() => {
    const raf = requestAnimationFrame(draw)
    return () => cancelAnimationFrame(raf)
  })

  return (
    <canvas
      ref={ref}
      style={{
        position: 'absolute',
        left: 0,
        top: 0,
        pointerEvents: 'none',
        zIndex: 3,
      }}
    />
  )
}