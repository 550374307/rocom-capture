import React, { useEffect, useRef, useState, useCallback } from 'react'

// 三维场景渲染(二开) —— GPU 采样预烘焙高度图。
//
// 地形是静态的，因此服务端用 AREA_CONF 的多边形预栅格化成 height_<res>.png
// （R+G = 16 位相对高度，B = 覆盖度）与 walk_<res>.png（可走掩码）。
// 前端只画一张 N×N 网格，顶点着色器采样贴图取高度 —— 4200 个多边形
// 变成一次 draw call，旋转流畅。
//
// 叠加层：POI 地标、场景物块、玩家（含朝向）。

const N = 192   // 网格分辨率（192x192 = 36864 顶点，在 uint32 索引下安全）

const VS_MESH = `
attribute vec2 aUV;
uniform mat4 uMVP;
uniform sampler2D uHeight;
uniform float uZMin;
uniform float uZSpan;
uniform float uHR;
uniform float uShow;
varying float vT;
varying vec2 vUV;
void main() {
  vec4 h = texture2D(uHeight, aUV);
  float hz = (h.r * 255.0 * 256.0 + h.g * 255.0) / 65535.0;  // 0..1
  float covered = h.b;
  // hz 已是 0~1 归一化值，直接乘视觉高度比例即可；
  // 之前又乘 uZSpan(如 2631) 会把模型推出视锥，画面全黑。
  float y = hz * uHR * uShow;
  vT = hz;
  vUV = aUV;
  // 世界坐标：x = u-0.5, z(深度) = v-0.5, y = 高度
  gl_Position = uMVP * vec4(aUV.x - 0.5, y, aUV.y - 0.5, 1.0);
}`;

const FS_MESH = `
precision mediump float;
varying float vT;
varying vec2 vUV;
uniform sampler2D uWalk;
uniform float uShowWalk;
void main() {
  float w = texture2D(uWalk, vUV).r;
  // 高度着色：低=深青绿 -> 草绿 -> 黄褐 -> 灰白
  vec3 c;
  if (vT < 0.16)      c = vec3(0.10, 0.34, 0.40);
  else if (vT < 0.38) c = vec3(0.20, 0.50, 0.28);
  else if (vT < 0.60) c = vec3(0.38, 0.56, 0.24);
  else if (vT < 0.80) c = vec3(0.58, 0.50, 0.26);
  else                c = vec3(0.72, 0.72, 0.75);
  // 可走区域提亮，不可走压暗
  float k = 1.0;
  if (uShowWalk > 0.5) {
    k = w < 0.1 ? 0.35 : (w < 0.7 ? 0.72 : 1.12);
  }
  gl_FragColor = vec4(c * k, 1.0);
}`;

const VS_LINE = `
attribute vec3 aPos;
attribute vec3 aColor;
uniform mat4 uMVP;
uniform float uPointSize;
varying vec3 vC;
void main() {
  gl_Position = uMVP * vec4(aPos, 1.0);
  gl_PointSize = uPointSize;
  vC = aColor;
}`;
const FS_LINE = `
precision mediump float;
varying vec3 vC;
uniform float uAlpha;
void main() { gl_FragColor = vec4(vC, uAlpha); }`;

function m4mul(a, b) {
  const o = new Float32Array(16)
  for (let c = 0; c < 4; c++) for (let r = 0; r < 4; r++)
    o[c*4+r] = a[r]*b[c*4] + a[4+r]*b[c*4+1] + a[8+r]*b[c*4+2] + a[12+r]*b[c*4+3]
  return o
}
const m4rotY = (t) => { const c = Math.cos(t), s = Math.sin(t); return new Float32Array([c,0,-s,0, 0,1,0,0, s,0,c,0, 0,0,0,1]) }
const m4rotX = (t) => { const c = Math.cos(t), s = Math.sin(t); return new Float32Array([1,0,0,0, 0,c,s,0, 0,-s,c,0, 0,0,0,1]) }
const m4rotZ = (t) => { const c = Math.cos(t), s = Math.sin(t); return new Float32Array([c,s,0,0, -s,c,0,0, 0,0,1,0, 0,0,0,1]) }
const m4trans = (x,y,z) => new Float32Array([1,0,0,0, 0,1,0,0, 0,0,1,0, x,y,z,1])
function m4persp(fovy, aspect, near, far) {
  const f = 1/Math.tan(fovy/2), nf = 1/(near-far)
  return new Float32Array([f/aspect,0,0,0, 0,f,0,0, 0,0,(far+near)*nf,-1, 0,0,2*far*near*nf,0])
}

export default function Terrain3D({ sceneResId, playerPos, height = 520 }) {
  const cvsRef = useRef(null)
  const glState = useRef(null)
  const [meta, setMeta] = useState(null)
  // texVer 只用来在贴图到货后触发一次重绘（见 Image.onload）。
  const [texVer, bumpTexVer] = useState(0)
  const [err, setErr] = useState('')
  const [yaw, setYaw] = useState(0.6)
  const [pitch, setPitch] = useState(0.9)
  const [roll, setRoll] = useState(0)
  const [zoom, setZoom] = useState(1)
  const [showWalk, setShowWalk] = useState(true)
  const [showMarks, setShowMarks] = useState(true)
  const [showProps, setShowProps] = useState(true)
  const [flat, setFlat] = useState(false)
  const dragRef = useRef(null)

  // 加载元数据（POI/物块/尺寸）与贴图
  useEffect(() => {
    if (!sceneResId) return
    setErr(''); setMeta(null)
    fetch('/api/scene3d?scene=' + sceneResId)
      .then((r) => r.json())
      .then((v) => { if (v.error) setErr(v.error); else setMeta(v) })
      .catch((e) => setErr(String(e)))
  }, [sceneResId])

  // 初始化 WebGL
  useEffect(() => {
    const cvs = cvsRef.current
    if (!cvs) return
    const gl = cvs.getContext('webgl', { antialias: true, preserveDrawingBuffer: false })
    if (!gl) { setErr('浏览器不支持 WebGL'); return }
    // 65536 顶点索引超过 uint16 上限，必须启用 32 位索引扩展
    const uintExt = gl.getExtension('OES_element_index_uint')
    if (!uintExt) { setErr('浏览器不支持 32 位索引（OES_element_index_uint）'); return }

    function sh(type, src) {
      const s = gl.createShader(type)
      gl.shaderSource(s, src); gl.compileShader(s)
      if (!gl.getShaderParameter(s, gl.COMPILE_STATUS)) { console.error(gl.getShaderInfoLog(s)); return null }
      return s
    }
    function prog(vs, fs) {
      const p = gl.createProgram()
      gl.attachShader(p, sh(gl.VERTEX_SHADER, vs))
      gl.attachShader(p, sh(gl.FRAGMENT_SHADER, fs))
      gl.linkProgram(p)
      if (!gl.getProgramParameter(p, gl.LINK_STATUS)) { console.error(gl.getProgramInfoLog(p)); return null }
      return p
    }

    // 网格顶点（UV 即可，高度在着色器里采样）
    const uvs = []
    const idx = []
    for (let y = 0; y < N; y++) for (let x = 0; x < N; x++) uvs.push(x/(N-1), y/(N-1))
    for (let y = 0; y < N-1; y++) for (let x = 0; x < N-1; x++) {
      const a = y*N+x, b = a+1, c = a+N, d = c+1
      idx.push(a, c, b, b, c, d)
    }
    const uvBuf = gl.createBuffer()
    gl.bindBuffer(gl.ARRAY_BUFFER, uvBuf)
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(uvs), gl.STATIC_DRAW)
    const idxBuf = gl.createBuffer()
    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, idxBuf)
    gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, new Uint32Array(idx), gl.STATIC_DRAW)

    glState.current = {
      gl,
      progMesh: prog(VS_MESH, FS_MESH),
      progLine: prog(VS_LINE, FS_LINE),
      uvBuf, idxBuf, indexCount: idx.length,
      texH: null, texW: null, loadedScene: null,
    }
  }, [])

  // 场景切换时加载贴图
  useEffect(() => {
    const st = glState.current
    if (!st || !sceneResId) return
    const gl = st.gl
    if (st.loadedScene === sceneResId) return

    let cancelled = false
    function loadTex(url) {
      return new Promise((resolve) => {
        const img = new Image()
        img.crossOrigin = 'anonymous'
        img.onload = () => {
          if (cancelled) return resolve(null)
          const t = gl.createTexture()
          gl.bindTexture(gl.TEXTURE_2D, t)
          gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, img)
          gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR)
          gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR)
          gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE)
          gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE)
          resolve(t)
        }
        img.onerror = () => resolve(null)
        img.src = url
      })
    }
    Promise.all([
      loadTex('/img/terrain/height_' + sceneResId + '.png'),
      loadTex('/img/terrain/walk_' + sceneResId + '.png'),
    ]).then(([th, tw]) => {
      if (cancelled) return
      st.texH = th; st.texW = tw; st.loadedScene = sceneResId
      st.needRender = true
      // 关键：贴图是异步 Image.onload 到货的，此时没有任何 state 变化，
      // 而重绘只由 useEffect([draw]) 驱动 —— 不 setState 就永远不重绘，
      // 画布会一直空白，直到用户拖一下鼠标（yaw 变）才出现地形。
      bumpTexVer((n) => n + 1)
    })
    return () => { cancelled = true }
  }, [sceneResId])

  const draw = useCallback(() => {
    const cvs = cvsRef.current
    const st = glState.current
    if (!cvs || !st || !st.progMesh) return
    const gl = st.gl
    const dpr = window.devicePixelRatio || 1
    const W = cvs.clientWidth, H = cvs.clientHeight
    if (!W || !H) return
    if (cvs.width !== W*dpr || cvs.height !== H*dpr) { cvs.width = W*dpr; cvs.height = H*dpr }
    gl.viewport(0, 0, cvs.width, cvs.height)
    gl.clearColor(0.04, 0.07, 0.12, 1)
    gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT)
    gl.enable(gl.DEPTH_TEST)

    const zmin = meta ? meta.zmin : 0
    const zspan = meta ? Math.max(1, meta.zmax - meta.zmin) : 1
    const HR = 0.32

    let mvp = m4persp(Math.PI/4, W/H, 0.05, 100)
    mvp = m4mul(mvp, m4trans(0, -0.08, -1.9/zoom))
    mvp = m4mul(mvp, m4rotY(yaw))
    mvp = m4mul(mvp, m4rotX(pitch))
    mvp = m4mul(mvp, m4rotZ(roll))

    // ---- 地形网格 ----
    if (st.texH) {
      gl.useProgram(st.progMesh)
      gl.uniformMatrix4fv(gl.getUniformLocation(st.progMesh, 'uMVP'), false, mvp)
      gl.uniform1f(gl.getUniformLocation(st.progMesh, 'uZMin'), zmin)
      gl.uniform1f(gl.getUniformLocation(st.progMesh, 'uZSpan'), zspan)
      gl.uniform1f(gl.getUniformLocation(st.progMesh, 'uHR'), HR)
      gl.uniform1f(gl.getUniformLocation(st.progMesh, 'uShow'), flat ? 0.0 : 1.0)
      gl.uniform1f(gl.getUniformLocation(st.progMesh, 'uShowWalk'), showWalk ? 1 : 0)

      gl.activeTexture(gl.TEXTURE0)
      gl.bindTexture(gl.TEXTURE_2D, st.texH)
      gl.uniform1i(gl.getUniformLocation(st.progMesh, 'uHeight'), 0)
      if (st.texW) {
        gl.activeTexture(gl.TEXTURE1)
        gl.bindTexture(gl.TEXTURE_2D, st.texW)
        gl.uniform1i(gl.getUniformLocation(st.progMesh, 'uWalk'), 1)
      }

      const aUV = gl.getAttribLocation(st.progMesh, 'aUV')
      gl.bindBuffer(gl.ARRAY_BUFFER, st.uvBuf)
      gl.enableVertexAttribArray(aUV)
      gl.vertexAttribPointer(aUV, 2, gl.FLOAT, false, 0, 0)
      gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, st.idxBuf)
      gl.drawElements(gl.TRIANGLES, st.indexCount, gl.UNSIGNED_INT, 0)
    }

    // ---- 叠加层（线/点）----
    const drawLine = (verts, colors, mode, alpha, ps) => {
      if (!verts.length) return
      gl.useProgram(st.progLine)
      gl.uniformMatrix4fv(gl.getUniformLocation(st.progLine, 'uMVP'), false, mvp)
      gl.uniform1f(gl.getUniformLocation(st.progLine, 'uAlpha'), alpha == null ? 1 : alpha)
      gl.uniform1f(gl.getUniformLocation(st.progLine, 'uPointSize'), ps || 3)
      const pb = gl.createBuffer()
      gl.bindBuffer(gl.ARRAY_BUFFER, pb)
      gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(verts), gl.DYNAMIC_DRAW)
      const ap = gl.getAttribLocation(st.progLine, 'aPos')
      gl.enableVertexAttribArray(ap)
      gl.vertexAttribPointer(ap, 3, gl.FLOAT, false, 0, 0)
      const cb = gl.createBuffer()
      gl.bindBuffer(gl.ARRAY_BUFFER, cb)
      gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(colors), gl.DYNAMIC_DRAW)
      const ac = gl.getAttribLocation(st.progLine, 'aColor')
      gl.enableVertexAttribArray(ac)
      gl.vertexAttribPointer(ac, 3, gl.FLOAT, false, 0, 0)
      gl.drawArrays(mode, 0, verts.length/3)
      gl.deleteBuffer(pb); gl.deleteBuffer(cb)
    }
    const W2H = (z) => ((z - zmin) / zspan) * HR

    // POI 地标
    if (showMarks && meta && meta.marks) {
      const lv = [], lc = [], pv = [], pc = []
      for (const m of meta.marks) {
        const hz = W2H(m.z)
        lv.push(m.u-0.5, hz, m.v-0.5, m.u-0.5, hz+0.04, m.v-0.5)
        lc.push(0.35,0.8,1.0, 0.35,0.8,1.0)
        pv.push(m.u-0.5, hz+0.04, m.v-0.5)
        pc.push(0.7,0.95,1.0)
      }
      drawLine(lv, lc, gl.LINES, 0.85)
      drawLine(pv, pc, gl.POINTS, 1, 5)
    }

    // 物块
    if (showProps && meta && meta.props) {
      const pv = [], pc = []
      for (const p of meta.props) {
        const hz = W2H(p.z)
        pv.push(p.u-0.5, hz, p.v-0.5, p.u-0.5, hz+0.018, p.v-0.5)
        pc.push(0.95,0.75,0.35, 0.95,0.75,0.35)
      }
      drawLine(pv, pc, gl.LINES, 1)
    }

    // 玩家
    if (playerPos && playerPos.u != null) {
      const hz = W2H(playerPos.z) + 0.02
      const u = playerPos.u - 0.5, v = playerPos.v - 0.5
      drawLine([u, hz, v], [1,0.28,0.28], gl.POINTS, 1, 16)
      const rad = (playerPos.heading || 0) * Math.PI / 180
      const L = 0.055
      drawLine([u, hz, v, u + Math.cos(rad)*L, hz, v - Math.sin(rad)*L],
               [1,0.28,0.28, 1,0.6,0.6], gl.LINES, 1)
    }
  }, [meta, yaw, pitch, roll, zoom, showWalk, showMarks, showProps, flat, playerPos, texVer])

  useEffect(() => { draw() }, [draw])
  useEffect(() => {
    const onR = () => draw()
    window.addEventListener('resize', onR)
    return () => window.removeEventListener('resize', onR)
  }, [draw])

  const onDown = (e) => { dragRef.current = { x: e.clientX, y: e.clientY, yaw, pitch }; e.currentTarget.style.cursor = 'grabbing' }
  const onMove = (e) => {
    const d = dragRef.current; if (!d) return
    setYaw(d.yaw + (e.clientX - d.x) * 0.008)
    setPitch(Math.max(-1.55, Math.min(1.55, d.pitch - (e.clientY - d.y) * 0.008)))
  }
  const onUp = (e) => { dragRef.current = null; if (e.currentTarget) e.currentTarget.style.cursor = 'grab' }
  const onWheel = (e) => { e.preventDefault(); setZoom(z => Math.max(0.3, Math.min(6, z * (e.deltaY > 0 ? 0.88 : 1.14)))) }

  return (
    <div className="terrain3d">
      <div className="terrain3d-bar">
        <span>三维场景</span>
        <label><input type="checkbox" checked={showWalk} onChange={e => setShowWalk(e.target.checked)} />可走区</label>
        <label><input type="checkbox" checked={showMarks} onChange={e => setShowMarks(e.target.checked)} />地标</label>
        <label><input type="checkbox" checked={showProps} onChange={e => setShowProps(e.target.checked)} />物块</label>
        <label><input type="checkbox" checked={flat} onChange={e => setFlat(e.target.checked)} />压平</label>
        <label className="t3d-slider">俯仰<input type="range" min="-1.55" max="1.55" step="0.02" value={pitch} onChange={e => setPitch(parseFloat(e.target.value))} /></label>
        <label className="t3d-slider">滚转<input type="range" min="-1.57" max="1.57" step="0.02" value={roll} onChange={e => setRoll(parseFloat(e.target.value))} /></label>
        <button onClick={() => { setYaw(0.6); setPitch(0.9); setRoll(0); setZoom(1) }}>复位</button>
      </div>
      {err && <div className="terrain3d-err">{err}</div>}
      <canvas ref={cvsRef}
        style={{ width: '100%', height: height + 'px', cursor: 'grab', display: 'block' }}
        onMouseDown={onDown} onMouseMove={onMove} onMouseUp={onUp}
        onMouseLeave={onUp} onWheel={onWheel} />
      {meta && <div className="terrain3d-stat">
        {meta.name} · {meta.markPts && meta.markPts.length ? meta.markPts.length + ' 个我的标记 · ' : ''}{meta.marks ? meta.marks.length : 0} 地标
        {meta.props && meta.props.length ? ' · ' + meta.props.length + ' 物块' : ''}
        {' '}· 地图 {meta.widthM ? meta.widthM.toFixed(0) : '?'}m × {meta.widthM ? meta.widthM.toFixed(0) : '?'}m
        {' '}· 高差 {meta.zspanM ? meta.zspanM.toFixed(0) : '?'}m
        {' '}· 拖拽旋转 滚轮缩放
      </div>}
    </div>
  )
}
