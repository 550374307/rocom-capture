import { useEffect, useRef, useState } from 'react'
import { imgURL } from '../../components/icons'

// 采集点图层(Canvas 渲染)——二开性能优化。
//
// 为什么不用 DOM: 静态采集点有 3932 个, 每个做成 <div><img/></div> 就是 7864 个节点,
// 且每个都带 filter: drop-shadow —— filter 会让元素各自形成 GPU 合成层,
// 3932 个合成层直接吃爆显存, 平移缩放每帧重绘全掉帧。
//
// 改用一张 <canvas>: 视口裁剪后一帧只画屏幕内的那几十个点, drawImage 在 GPU 上极便宜。
// 图标按 URL 缓存成 Image, 只解码一次。
//
// 坐标系: 地图层边长 base = min(vp.w, vp.h) * zoom, 点位归一化 (u,v) * base。
// 画布按 dpr 放大, 高分屏不糊。

const iconCache = new Map()
function getIcon(src) {
  let im = iconCache.get(src)
  if (im) return im
  im = new Image()
  im.decoding = 'async'
  im.__ready = false
  im.onload = () => { im.__ready = true }
  im.src = src
  iconCache.set(src, im)
  return im
}

export default function GatherCanvas({ marks, mapPx, focusRef, zoom, vp, onPick }) {
  const ref = useRef(null)
  const [iconVer, setIconVer] = useState(0)

  // 图标预热: 新出现的图标加载完 bump 一次, 触发重画。
  useEffect(() => {
    let pending = 0
    for (const m of marks) {
      if (!m.icon) continue
      const im = getIcon(imgURL(m.icon))
      if (im.__ready) continue
      pending++
      im.addEventListener('load', () => setIconVer((v) => v + 1), { once: true })
    }
    if (pending === 0) setIconVer((v) => v + 1)
  }, [marks])

  // 真正绘制。每帧由下面的 rAF 调用, 焦点变化才重画。
  const draw = () => {
    const cv = ref.current
    if (!cv || !mapPx) return
    const dpr = window.devicePixelRatio || 1
    const w = Math.max(1, Math.round(mapPx))
    // backing store 封顶: w*dpr 超过浏览器单面纹理上限(Chrome 16384)时 canvas
    // 会静默变白 —— 这就是「放大后白屏」。样式尺寸照旧(浏览器拉伸位图),
    // 只把位图分辨率封在 MAX_TEX, 高倍时图标略糊但绝不变白。
    const MAX_TEX = 8192
    const tex = Math.min(MAX_TEX, Math.round(w * dpr))
    const scale = tex / w
    // CSS 尺寸必须**每帧**更新,不能只在 backing store 变化时更新:
    // 封顶后 tex 恒为 8192,继续放大时 cv.width 不再变,若把 CSS 尺寸也放在
    // 这个 if 里就会卡在旧值 —— 画布实际显示尺寸与底图(mapPx)不一致,
    // 表现为「滚轮缩放时采集物不跟随、越放大越偏」。
    cv.style.width = w + 'px'
    cv.style.height = w + 'px'
    if (cv.width !== tex) {
      // backing store 尺寸变化会清空内容,故只在真变时赋值(后面照常重画)。
      cv.width = tex
      cv.height = tex
    }
    const g = cv.getContext('2d')
    g.setTransform(scale, 0, 0, scale, 0, 0)
    g.clearRect(0, 0, w, w)

    // base 必须等于 canvas 的 CSS 边长 w(= mapPx),否则点位与底图错位。
    // 早前用 min(vp.w,vp.h)*zoom 反推:mapPx = vpSide*zoom 时两者相等,
    // 但静态视图传的是固定 1000px、实时视图 mapPx 也可能被静态层公式影响,
    // 一旦不等,放大到 500% 以上点位就整体偏移。
    const base = w
    const f = (focusRef && focusRef.current) || { u: 0.5, v: 0.5 }
    // 视口裁剪: 地图层被 translate3d 平移, 屏幕可见范围换算成层内归一化区间(留 2% 余量)
    let u0 = 0, u1 = 1, v0 = 0, v1 = 1
    if (vp.w && vp.h) {
      // 地图层被 translate3d 平移:屏幕可见范围换算成层内归一化区间。
      // 平移量按 base(=canvas 边长)算,与 CSS 尺寸一致。
      const left = vp.w / 2 - f.u * base
      const top = vp.h / 2 - f.v * base
      u0 = Math.max(0, -left / base - 0.02)
      u1 = Math.min(1, (vp.w - left) / base + 0.02)
      v0 = Math.max(0, -top / base - 0.02)
      v1 = Math.min(1, (vp.h - top) / base + 0.02)
    }

    const size = Math.min(40, Math.max(14, 22 * (zoom || 1)))
    // 低倍缩放时 3932 个点在图上是糊成一片的: 同格只画一个, 且优先未采集。
    // 网格边长取 size*0.7 —— 比图标略小, 保证视觉上仍连续, 又不会堆叠。
    // 高倍(zoom>=1.6)时格子足够大, 等于不聚合。
    const cell = Math.max(1, size * 0.7)
    const inv = 1 / cell
    const cellMap = new Map()
    // 数字键: 原先用 "x:y" 字符串拼接,每帧 3932 次分配 + Map 字符串哈希,
    // 拖动时明显掉帧。cell 边长换算成整数格号后合成一个 32 位数字键。
    const half = size / 2
    let drawn = 0
    for (let mi = 0; mi < marks.length; mi++) {
      const m = marks[mi]
      if (m.u < u0 || m.u > u1 || m.v < v0 || m.v > v1) continue
      const x = m.u * base
      const y = m.v * base
      // 同格已有点: 若这个更值得画(state 更靠前: 1未采集 < 0未确认 < 2已采集), 替换掉
      const k = (((x * inv) | 0) << 16) ^ ((y * inv) | 0)
      const prevIdx = cellMap.get(k)
      const rank = m.state === 1 ? 0 : m.state === 0 ? 1 : 2
      if (prevIdx !== undefined) {
        const pm = marks[prevIdx]
        const prank = pm.state === 1 ? 0 : pm.state === 0 ? 1 : 2
        if (prank <= rank) continue
      }
      cellMap.set(k, mi)
      const im = m.icon ? iconCache.get(imgURL(m.icon)) : null
      g.globalAlpha = m.state === 2 ? 0.35 : m.state === 0 ? 0.6 : 1
      if (im && im.__ready) {
        g.drawImage(im, x - half, y - half, size, size)
      } else {
        g.fillStyle = '#eab308'
        g.beginPath()
        g.arc(x, y, size * 0.3, 0, Math.PI * 2)
        g.fill()
      }
      drawn++
    }
    g.globalAlpha = 1
    cv.__drawn = drawn
  }

  // rAF 驱动: 逐帧比较关键量, 变了才重画。
  // 必须自己跑 sf: 平移是直接写 .map-world 的 transform(不经 React),
  // focusRef.current 变化不会触发重渲染, 只在 deps 变化时画会导致裁剪区间错位。
  useEffect(() => {
    let raf = 0
    let last = ''
    const tick = () => {
      const f = (focusRef && focusRef.current) || {}
      const key = [f.u, f.v, mapPx, zoom, vp.w, vp.h, marks.length, iconVer].join('|')
      if (key !== last) {
        last = key
        draw()
      }
      raf = requestAnimationFrame(tick)
    }
    raf = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(raf)
  })

  // 点击: Canvas 无子元素, 按坐标反查最近的点
  const handleClick = (e) => {
    if (!onPick || !mapPx) return
    const cv = ref.current
    const r = cv.getBoundingClientRect()
    const px = e.clientX - r.left
    const py = e.clientY - r.top
    const base = (Math.min(vp.w, vp.h) || 1) * zoom
    const size = Math.min(40, Math.max(14, 22 * (zoom || 1)))
    let best = null
    let bestD = size * 0.8
    for (const m of marks) {
      const d = Math.hypot(m.u * base - px, m.v * base - py)
      if (d < bestD) { bestD = d; best = m }
    }
    if (best) onPick(best)
  }

  return (
    <canvas
      ref={ref}
      className="map-gather-canvas"
      onClick={handleClick}
      style={{ position: 'absolute', left: 0, top: 0, pointerEvents: onPick ? 'auto' : 'none' }}
    />
  )
}
