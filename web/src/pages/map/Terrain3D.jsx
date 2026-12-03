import React, { useEffect, useRef, useState, useCallback } from 'react'

// 三维地形示意(二开新增)。
//
// 数据源 /api/terrain?scene=<resId>: AREA_CONF 的区域多边形,每个顶点带 xyz。
// 渲染方式: Canvas 2D 手写等距投影(不引入 Three.js,保持包体轻量)。
//   - 世界 (u,v,z) -> 屏幕 (x,y): 绕 Z 轴旋转 + 俯仰,正交投影
//   - 按 z 着色(低=深绿/水,高=浅黄/山顶)
//   - 可拖拽旋转、滚轮缩放
//
// 定位: 这是「示意」——能看出地形起伏、分层、可走区域分布,
// 不是游戏渲染的复刻。

const PITCH_DEFAULT = 0.62      // 俯仰角(弧度)

export default function Terrain3D({ sceneResId, height = 420 }) {
  const cvsRef = useRef(null)
  const [data, setData] = useState(null)
  const [err, setErr] = useState('')
  const [yaw, setYaw] = useState(0.6)
  const [zoom, setZoom] = useState(1.0)
  const [showWalkable, setShowWalkable] = useState(true)
  const dragRef = useRef(null)

  useEffect(() => {
    if (!sceneResId) return
    setErr('')
    fetch('/api/terrain?scene=' + sceneResId)
      .then((r) => r.json())
      .then((v) => {
        if (v.error) { setErr(v.error); setData(null) } else setData(v)
      })
      .catch((e) => setErr(String(e)))
  }, [sceneResId])

  const draw = useCallback(() => {
    const cvs = cvsRef.current
    if (!cvs || !data) return
    const dpr = window.devicePixelRatio || 1
    const W = cvs.clientWidth, H = cvs.clientHeight
    cvs.width = W * dpr; cvs.height = H * dpr
    const g = cvs.getContext('2d')
    g.setTransform(dpr, 0, 0, dpr, 0, 0)
    g.clearRect(0, 0, W, H)

    const cosY = Math.cos(yaw), sinY = Math.sin(yaw)
    const cosP = Math.cos(PITCH_DEFAULT), sinP = Math.sin(PITCH_DEFAULT)
    const scale = Math.min(W, H) * 0.78 * zoom
    const cx = W / 2, cy = H / 2

    const zmin = data.zmin, zmax = data.zmax
    const zspan = Math.max(1, zmax - zmin)

    // 世界归一化 (u,v,z) -> 屏幕
    // z 归一化到 0~1 后再乘一个「视觉高度比例」，保证与 uv 同一量级；
    // 之前乘 (zspan*Z_SCALE) 会让 zspan 大的场景（如大陆 50000+）把画面拉成一条竖线。
    const HEIGHT_RATIO = 0.22   // 最高点相对最低点，视觉上高出地图宽度的 22%
    function proj(u, v, z) {
      const x = u - 0.5, y = v - 0.5
      const zz = ((z - zmin) / zspan - 0.5) * HEIGHT_RATIO
      // 绕 Z 轴旋转
      const rx = x * cosY - y * sinY
      const ry = x * sinY + y * cosY
      // 俯仰：水平分量压缩，高度分量按 sinP 投影
      const sy = ry * cosP - zz * sinP
      return [cx + rx * scale, cy + sy * scale]
    }

    // 收集所有多边形，按平均 z 排序(远->近)
    const polys = data.polys
      .filter((p) => (showWalkable ? p.t === 1 : true))
      .map((p) => {
        const zs = p.p.map((q) => q[2])
        const avgZ = zs.reduce((a, b) => a + b, 0) / zs.length
        return { p, avgZ }
      })
      .sort((a, b) => a.avgZ - b.avgZ)

    for (const { p, avgZ } of polys) {
      g.beginPath()
      p.p.forEach((q, i) => {
        const [sx, sy] = proj(q[0], q[1], q[2])
        if (i === 0) g.moveTo(sx, sy); else g.lineTo(sx, sy)
      })
      g.closePath()

      // 高度着色：低=青绿(低地/水边)，中=草绿，高=黄褐(山地)
      const t = (avgZ - zmin) / zspan
      const hue = 165 - t * 130        // 165(青绿) -> 35(橙黄)
      const light = 34 + t * 30
      g.fillStyle = 'hsla(' + hue + ', 45%, ' + light + '%, 0.55)'
      g.strokeStyle = 'hsla(' + hue + ', 55%, ' + (light + 22) + '%, 0.85)'
      g.lineWidth = p.t === 1 ? 0.8 : 0.5
      g.fill()
      g.stroke()
    }

    // 场景名与统计
    g.fillStyle = '#9ca3af'
    g.font = '12px system-ui, sans-serif'
    g.fillText(data.name + '  ' + data.polys.length + ' 区域  z[' + zmin + '~' + zmax + ']', 10, H - 10)
  }, [data, yaw, zoom, showWalkable])

  useEffect(() => { draw() }, [draw])
  useEffect(() => {
    const onResize = () => draw()
    window.addEventListener('resize', onResize)
    return () => window.removeEventListener('resize', onResize)
  }, [draw])

  const onDown = (e) => { dragRef.current = { x: e.clientX, yaw } }
  const onMove = (e) => {
    if (!dragRef.current) return
    setYaw(dragRef.current.yaw + (e.clientX - dragRef.current.x) * 0.008)
  }
  const onUp = () => { dragRef.current = null }
  const onWheel = (e) => {
    e.preventDefault()
    setZoom((z) => Math.max(0.4, Math.min(3, z * (e.deltaY > 0 ? 0.9 : 1.1))))
  }

  return (
    <div className="terrain3d">
      <div className="terrain3d-bar">
        <span>三维地形示意</span>
        <label>
          <input type="checkbox" checked={showWalkable}
            onChange={(e) => setShowWalkable(e.target.checked)} />
          只看可走区域
        </label>
        <span className="terrain3d-hint">拖拽旋转 · 滚轮缩放</span>
      </div>
      {err && <div className="terrain3d-err">{err}</div>}
      {!data && !err && <div className="terrain3d-loading">加载地形…</div>}
      <canvas ref={cvsRef}
        style={{ width: '100%', height: height + 'px', cursor: 'grab', display: 'block' }}
        onMouseDown={onDown} onMouseMove={onMove}
        onMouseUp={onUp} onMouseLeave={onUp} onWheel={onWheel} />
    </div>
  )
}
