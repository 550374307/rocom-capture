import React, { useState, useEffect, useRef, useContext, useCallback, useLayoutEffect, useMemo } from 'react'
import { subscribe, getPosition } from '../../api'
import { AccountContext } from '../../context'
import { imgURL } from '../../components/icons'
import { ZOOM_FALLBACK, defaultZoom, SMOOTH_TAU, snap, posAt, makeAnchor } from './motion'
import { usePanZoom } from './usePanZoom'
import { usePois } from './usePois'
import { useWildPets, wildTags, wildRing } from './useWildPets'
import { useFlowers, flowerTitle, isMutated } from './useFlowers'
import { useHomeNests, nestTitle } from './useHomeNests'
import { usePaint } from './usePaint'
import { PetDetailModal } from '../../components/PetDetailModal'
import LayerPanel from './LayerPanel'
import ExplorePanel from './ExplorePanel'
import { useWorldMap } from './useWorldMap'
import { useGathers } from './useGathers'
import { useMarks } from './useMarks'
import GatherCanvas from './GatherCanvas'
import TrackCanvas from './TrackCanvas'
import useTrack from './useTrack'
import { useRoutes } from './useRoutes'
import RoutePanel, { RouteDrawBar } from './RoutePanel'
import { useGatherLib } from './useGatherLib'
import GatherLibPanel from './GatherLibPanel'
import Terrain3D from './Terrain3D'
import WorldLibPanel from './WorldLibPanel'

// wildTitle 组一条野生宠物标记的悬停说明,格式:
//   {种类} Lv.44 异色炫彩 W 19% V -55
// W 是体重在本形态取值范围内的百分位(后端算好,与宠物列表/事件页的「W xx%」同一口径),
// V 是嗓音原值——与事件页那行保持一致,一眼能对上。收集模式下已收集的再注明一句。
function wildTitle(p, collected) {
  const head = [p.n || '野生宠物']
  if (p.lv) head.push('Lv.' + p.lv)
  head.push(...wildTags(p.kinds))
  // 大龙棋士没有个体属性(身高/体重/嗓音),只报身份;4 小时存活期由后端兜底清理。
  if ((p.kinds || []).includes('chess')) {
    return head.join(' ') + (p.stale ? ' (已离开视野)' : '')
  }
  const w = p.weightPct != null ? `${p.weightPct.toFixed(2)}%` : '-'
  let s = `${head.join(' ')} W ${w} V ${p.voice}`
  if (p.stale) s += ' (已离开视野)'
  if (collected) s += ' · 已收集(盒子里有同进化链的雌性满声音个体)'
  return s
}

// 实时地图页:地图软件式交互——方向箭头指示朝向、可缩放平移、默认放大跟随玩家。
// 位置来自 SSE position(玩家移动时逐包推送)+ 加载时 GET /api/position。仅自己。
// 另叠三类实时标记:POI 图层(固定点位)、野生宠物图层(附近刷出的稀有个体)与稀兽花种图层
// (每天/每两周重投的花种,炫彩靠逐朵检测攒出来)。
// 注:组件名不能叫 Map——会遮蔽内置 Map 构造器。
// GATHER_ICON 按采集物名称挑一个 emoji(素材图标后续可换成 BAG_ITEM 图标)。
// 点位库 8 大类配色（与 wiki 的图标色系接近）
const WPT_COLOR = {
  '传送和功能': '#3b82f6',
  '首领战': '#ef4444',
  '特殊玩法': '#a855f7',
  '奖励资源': '#f59e0b',
  '商店': '#14b8a6',
  '精灵生态': '#22c55e',
  '采集物': '#eab308',
  '对战NPC': '#f97316',
}

function GATHER_ICON(g) {
  const n = g.item || g.name || ''
  if (n.includes('灵石')) return '💠'
  if (n.includes('魔法石')) return '🔮'
  if (n.includes('矿石') || n.includes('矿')) return '⛏️'
  if (n.includes('果')) return '🍎'
  if (n.includes('花')) return '🌸'
  if (n.includes('草') || n.includes('叶')) return '🌿'
  if (n.includes('木') || n.includes('树')) return '🪵'
  return '📦'
}

// isEmojiIcon 判断图标值是不是 emoji(而非图片路径)。
// wiki 图层用 emoji 当图标(见 usePois 的 WIKI_ICON),它们没有对应的贴图文件,
// 塞进 <img src> 会拼成 "/img/⚔️" 破图,故必须按文本渲染。
function isEmojiIcon(ic) {
  return !!ic && !/\.(webp|png|jpg|jpeg|svg)$/i.test(ic) && !ic.includes('/')
}

export default function MapPage() {
  const account = useContext(AccountContext)
  const [pos, setPos] = useState(null) // 最近一个移动包(工具栏文字、底图选择);箭头位置另由 anchor 逐帧算出
  const [imgError, setImgError] = useState(false)
  const [layerError, setLayerError] = useState(false)
  const [collapsed, setCollapsed] = useState(true)  // 移动端图层抽屉(桌面侧栏常驻,此值不起作用)
  const sceneRef = useRef(null) // 当前底图名(换底图=换场景/等级才重置缩放/跟随)
  const layerRef = useRef(null) // 当前叠加层图名(换层仅重试层图,不动缩放)

  const [detailGid, setDetailGid] = useState(null) // 点小窝里的宠物 → 宠物详情弹窗
  // 地图内标记的「点一下」由 usePanZoom 判定后回调(平移要捕获指针,标记收不到 click),
  // 故这里认按下时的元素:落在住了宠物的小窝上就开详情。
  const onTap = useCallback((target) => {
    const gid = target.closest?.('.map-nest')?.dataset.gid
    if (gid) setDetailGid(Number(gid))
  }, [])

  const hasMap = !!(pos && pos.u != null && pos.img && !imgError)
  const view = usePanZoom(hasMap, onTap)
  const { focusRef, stRef } = view
  // 无实时位置时默认用卡洛西亚大陆(10003)，这样点位图层也能浏览
  const pois = usePois(account, (pos ? pos.sceneResId : 0) || 10003)

  // 无实时位置时的 POI 备份加载：直接拉 10003 的点位，
  // 不依赖 usePois（它会因 account 切换/场景变化重置）。
  // 无位置视图底图尺寸：固定 1000px（不跟 view.zoom，避免 500% 放大）
  // 视图模式: 'auto' 有实时位置就用实时、没有就静态(默认);'static' 强制看静态全图;
  // 'live' 强制实时(没位置时显示等待提示)。用户诉求:同时只显示一套,按钮可手动切。
  const [viewMode, setViewMode] = useState(() => {
    try { return localStorage.getItem('map.viewMode') || 'auto' } catch { return 'auto' }
  })
  const setMode = (m) => {
    setViewMode(m)
    try { localStorage.setItem('map.viewMode', m) } catch {}
  }
  // isLive:实际该渲染哪一套。auto 时跟随是否有位置。
  // 强制实时但当前没有位置时,仍回退到静态 —— 实时分支的渲染直接读 pos.sceneName /
  // pos.img / pos.x,pos 为 null 会 TypeError(线上崩过)。想要"等实时"的话由
  // 那个模式自己的等待提示承担,不是把空 pos 塞进实时渲染。
  const isLive = viewMode === 'static' ? false : !!pos
  // 静态视图用独立缩放:实时视图默认 500%(ZOOM_FALLBACK,贴近玩家看细节),
  // 静态视图要的是**全景**,故默认 100%;两套各自记忆,互不干扰。
  const [staticZoom, setStaticZoom] = useState(() => {
    try { return Number(localStorage.getItem('map.staticZoom')) || 1 } catch { return 1 }
  })
  const setStaticZoomP = (z) => {
    const n = Math.min(10, Math.max(0.25, z))
    setStaticZoom(n)
    try { localStorage.setItem('map.staticZoom', String(n)) } catch {}
  }
  const staticPx = 1000
  // 静态视图专用:地图层是 1000px 固定方块且用 CSS 居中(不经 applyFrame 平移),
  // 故给 GatherCanvas 一个自洽的假视口与固定居中的焦点,让它算出 0..1 的全幅裁剪窗口。
  const STATIC_VP = { w: staticPx, h: staticPx }
  const staticFocusRef = useRef({ u: 0.5, v: 0.5 })
  const staticWorldRef = useRef(null) // 静态层专用:不与实时分支共用 worldRef(基准不同会漂)
  const [staticPois, setStaticPois] = useState(null)
  useEffect(() => {
    let alive = true
    fetch('/api/pois?res=10003' + (account ? '&account=' + encodeURIComponent(account) : ''))
      .then((r) => r.json())
      .then((d) => { if (alive && d && Array.isArray(d.pois)) setStaticPois(d) })
      .catch(() => {})
    return () => { alive = false }
  }, [account])
  const wilds = useWildPets(account)
  const flowers = useFlowers(account, pos && pos.sceneResId)
  const world = useWorldMap(account)
  const gathers = useGathers(account, pos && pos.sceneResId)

  // 玩家轨迹热力(2026-12-09): 别人走过的格子聚合, 60s 刷新
  const track = useTrack(account)
  const [showTrackRough, setShowTrackRough] = useState(false)
  const marks = useMarks(account, pos && pos.sceneResId)
  const routes = useRoutes(account, pos && pos.sceneResId)
  const gatherLib = useGatherLib(account)
  // "我的数据"：把抓包得到的采集点按类别分组，供点位库第二数据源使用
  const mineGroups = useMemo(() => {
    const gl = (gathers && gathers.list) || []
    if (!gl.length) return []
    const byKind = new Map()
    for (const g of gl) {
      const k = g.kind === 'teleport' ? '传送点' : '采集物'
      if (!byKind.has(k)) byKind.set(k, [])
      byKind.get(k).push(g)
    }
    return Array.from(byKind, ([name, points]) => ({ name, points }))
  }, [gathers])
  // 注：WorldLibPanel（点位库面板）尚未接入渲染，原先这里调用
  // useWorldLib/useProgress 但结果无人消费 —— 每次进地图页都白打
  // /api/world/groups 与 /api/script/progress 两个请求。
  // 面板接入时把这两个 hook 一起加回来（见 WorldLibPanel.jsx 头部说明）。

  // 区域探索进度（按区域名关联 wiki 的 region，可直接画在地图上）
  const [regionProg, setRegionProg] = useState(null)
  const [showRegions, setShowRegions] = useState(false)
  useEffect(() => {
    if (!account) return
    let alive = true
    fetch('/api/regions/progress?account=' + encodeURIComponent(account))
      .then((r) => r.json())
      .then((d) => { if (alive && Array.isArray(d)) setRegionProg(d) })
      .catch(() => {})
    return () => { alive = false }
  }, [account])
  const [show3d, setShow3d] = useState(false)
  const [pickedPoi, setPickedPoi] = useState(null)
  const home = useHomeNests(account)
  // 涂地:把「见到过野生宠物」的方向涂上色(玩家 ↔ 宠物之间那条带子),遍历找稀有个体时
  // 看哪片还没扫。分层地图与地表各涂各的,故要把当前层 id 一并给它。
  const paint = usePaint(account, pos && pos.sceneResId, pos && pos.layer && pos.layer.id, pos && pos.paintable)

  // 逐帧外推的锚点:最近一个移动包的位置/速度/朝向 + 收到它时与画面位置的落差(cu/cv/dh)。
  const anchorRef = useRef(null)
  const dispRef = useRef(null) // 当前画面上的位置/朝向(每帧算出,供下一个包算落差)
  const worldRef = useRef(null)
  const arrowRef = useRef(null)

  // applyFrame 按当前时刻把锚点外推成画面位置,并直接写 transform(不经 React,免每帧重渲染)。
  // 平移量与箭头位置都对齐整设备像素(见 motion.js snap),否则箭头会相对地图晃半个像素。
  const applyFrame = useCallback(() => {
    const a = anchorRef.current
    const { zoom: z, follow: fl, vp: v } = stRef.current
    // 无 anchor（没有实时位置）时直接返回，不写 transform——
    // 让静态分支自己用 CSS translate(-50%,-50%) 居中，否则会被这里覆盖成
    // translate3d(-336px, -2575px) 把底图推走、点位全挤到左上角。
    if (!a || !worldRef.current) return
    const dt = (performance.now() - a.t0) / 1000
    const decay = Math.exp(-dt / SMOOTH_TAU) // 与上一帧位置的落差随时间抹平
    const p = posAt(a, dt)
    const u = p.u + a.cu * decay
    const w = p.v + a.cv * decay
    const heading = a.heading + a.dh * decay
    dispRef.current = { u, v: w, heading }
    if (fl) focusRef.current = { u, v: w }

    const f = focusRef.current
    const px = (Math.min(v.w, v.h) || 1) * z
    const left = snap(v.w / 2 - f.u * px)
    const top = snap(v.h / 2 - f.v * px)
    worldRef.current.style.transform = `translate3d(${left}px, ${top}px, 0)`
    if (arrowRef.current) {
      // 世界 yaw(0=东/右,逆时针+)→ 默认朝上的箭头旋转 heading+90(CSS 顺时针,屏幕Y向下)。
      arrowRef.current.style.transform =
        `translate3d(${snap(left + u * px)}px, ${snap(top + w * px)}px, 0) translate(-50%,-50%) rotate(${heading + 90}deg)`
    }
  }, [stRef, focusRef])

  // 逐帧循环:即使没有新包也要跑——外推、落差收敛、跟随都是随时间连续变化的。
  useEffect(() => {
    let raf = 0
    const tick = () => { applyFrame(); raf = requestAnimationFrame(tick) }
    raf = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(raf)
  }, [applyFrame])
  // 渲染后(缩放/视口/底图变化)立刻按新参数重画一帧,免得等到下一帧才对齐。
  useLayoutEffect(applyFrame)

  const applyPos = useCallback((p) => {
    // 只更新分层的消息(后端在区域进/出事件后推,如传送落地进洞时玩家还站着不动):
    // 只叠加/撤下切片图,不碰位置锚点——否则会用旧位置重置外推,箭头往回跳。
    if (p.layerOnly) {
      const li = p.layer ? p.layer.img : ''
      if (li !== layerRef.current) {
        layerRef.current = li
        setLayerError(false)
      }
      setPos((prev) => (prev ? { ...prev, layer: p.layer || null, sceneName: p.sceneName || prev.sceneName } : prev))
      return
    }
    setPos(p)
    const sceneChanged = p.img !== sceneRef.current
    // 底图变化(换场景、家园换等级)才重置缩放/跟随并重试底图;同底图内移动不打断手动缩放/平移。
    if (sceneChanged) {
      sceneRef.current = p.img
      setImgError(false)
      view.setZoom(defaultZoom(p))
      view.setFollow(true)
    }
    // 叠加层变化(进/出/换洞穴层)只重试层图,不动缩放/跟随——与外层保持一致。
    const li = p.layer ? p.layer.img : ''
    if (li !== layerRef.current) {
      layerRef.current = li
      setLayerError(false)
    }
    if (p.u == null) { // 该场景无底图:无从投影,也就无从外推
      anchorRef.current = null
      dispRef.current = null
      return
    }
    anchorRef.current = makeAnchor(p, sceneChanged ? null : dispRef.current, sceneChanged)
    if (sceneChanged || !dispRef.current) focusRef.current = { u: p.u, v: p.v } // 新场景:视口先对准玩家
  }, []) // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    let alive = true
    sceneRef.current = null
    layerRef.current = null
    anchorRef.current = null
    dispRef.current = null
    setPos(null); setImgError(false); setLayerError(false); view.setFollow(true); view.setZoom(ZOOM_FALLBACK)
    getPosition().then((p) => { if (alive && p) applyPos(p) }).catch(() => {})
    return () => { alive = false }
  }, [account, applyPos]) // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => subscribe((m) => { if (m.type === 'position') applyPos(m.data) }), [account, applyPos])

  // 地图层尺寸只跟缩放/视口走(平移与箭头位置逐帧写 transform,不在渲染里算)。
  // 底图层尺寸：视口还没测量出来时（首帧/无位置分支）用兜底值，
  // 否则 mapPx 会退化成 1~5px，点位全挤在左上角。
  const vpSide = Math.min(view.vp.w || 0, view.vp.h || 0)
  const mapPx = (vpSide > 50 ? vpSide : 900) * (view.zoom || 1)

  return (
    <div className="map-page">
      {/* 顶栏 + 左侧图层面板 + 地图三段式(布局参考 biligame nrc wiki 地图) */}
      <div className="map-topbar">
        <div className="map-topbar-title">
          <span className={"dot" + (pos ? "" : " off")} />
          实时地图
        </div>
        <div className="map-topbar-search">
          <span style={{ opacity: .5 }}>搜</span>
          <input placeholder="搜索点位、精灵、采集物…" />
        </div>
        <div className="map-topbar-scene">
          {pos ? (<><b>{pos.sceneName || "未知场景"}</b>
            <span style={{ color: "var(--muted)" }}>
              {Math.round(pos.x / 100)},{Math.round(pos.y / 100)}m</span></>)
            : <span style={{ color: "var(--muted)" }}>无位置数据</span>}
        </div>
      </div>

      <div className="map-shell">
        <aside className={"map-sidebar" + (collapsed ? " hide" : "")}>
          <div className="map-sidebar-head">
            <h3>图层与功能</h3>
            <p>勾选要显示的点位类型；功能面板从下方入口打开。</p>
          </div>
          <div className="map-sidebar-scroll">
            <div className="map-grid">
              <button className="map-grid-btn" onClick={() => world.setOpen(true)}>
                <span className="ico">探</span><span>探索进度</span>
              </button>
              <button className={"map-grid-btn" + (routes.open ? " on" : "")} onClick={() => routes.setOpen(!routes.open)}>
                <span className="ico">路</span><span>跑图路线</span>
              </button>
              <button className="map-grid-btn" onClick={() => gatherLib.setOpen(true)}>
                <span className="ico">采</span><span>采集点库</span>
              </button>
              <button className={'map-grid-btn' + (showRegions ? ' on' : '')} onClick={() => setShowRegions(!showRegions)}>
                <span className="ico">区</span><span>区域进度</span>
              </button>
              <button className={"map-grid-btn" + (show3d ? " on" : "")} onClick={() => setShow3d(!show3d)}>
                <span className="ico">3D</span><span>三维地形</span>
              </button>
            </div>
            <LayerPanel pois={pois} wilds={wilds} flowers={flowers} paint={paint} gathers={gathers} marks={marks} collapsed={collapsed} onClose={() => setCollapsed(true)} />
          </div>
        </aside>

        <div className="map-stage">
        {gatherLib.open && <GatherLibPanel lib={gatherLib} onClose={() => gatherLib.setOpen(false)} />}
        {show3d && pos && (<div className="map-3d-panel">// playerPos 必须传：Terrain3D 里 if (playerPos && playerPos.u != null) 那段
            // 是偏移箭头与定点，不传就等于三维视图里永远没有玩家（死代码）。
            <Terrain3D sceneResId={pos.sceneResId} playerPos={pos} height={400} /></div>)}
        {routes.open && <RoutePanel routes={routes} account={account} onClose={() => routes.setOpen(false)} />}
        <RouteDrawBar routes={routes} />
        {world.open && <ExplorePanel world={world} onClose={() => world.setOpen(false)} />}

        {(!isLive || (viewMode === 'live' && !pos)) && !(staticPois && (staticPois.pois || []).length > 0) && <div className="empty">{viewMode === 'live' ? '等待实时位置…(需后端正在抓包/回放,且玩家已登录并移动过)' : '正在加载静态地图…'}</div>}

        {/* 无实时位置时:仍显示底图与点位库(用默认场景 10003) */}
        
		{/* 点击地图图标后的详情卡 */}
		{pickedPoi && (
			<div className="poi-detail-card" onClick={() => setPickedPoi(null)}>
				<div className="poi-detail-name">{pickedPoi.n || "(未命名)"}</div>
				<div className="poi-detail-row"><span>类型</span><b>{pickedPoi.k}</b></div>
				<div className="poi-detail-row"><span>坐标</span><b>{Number.isFinite(pickedPoi.x) ? Math.round(pickedPoi.x) + ", " + Math.round(pickedPoi.y) : "—"}</b></div>
				<div className="poi-detail-hint">点任意处关闭</div>
			</div>
		)}
{!isLive && staticPois && (staticPois.pois || []).length > 0 && (
          <div className="map-vp" ref={view.vpRef} {...view.handlers}>
            <div className="map-world map-world-static" ref={staticWorldRef}
              style={{ width: staticPx, height: staticPx,
                left: "50%", top: "50%",
                position: "absolute",
                transform: "translate(-50%, -50%) scale(" + staticZoom + ")" }}>
              <img className="map-base" src={imgURL("bigmap/10003.webp")} alt=""
                draggable={false} style={{ width: "100%", height: "100%" }} />
              {/* 无实时位置时也渲染 POI（用 10003 的点位），这样能直接看图层效果。
                  注意：这里**必须**也挂 onClick —— 早前只有「有实时位置」那个分支挂了，
                  于是没抓到位置时（例如刚启动、玩家没上线）地图上近 8000 个图标全是死的，
                  点不动也看不到详情卡。 */}
              {/* 静态视图的 POI:同样走 pois.marks(图层面板开关对它生效),
                  并且必须用 <img> 带 src —— 早前是空 <div>,没有背景图也没有 src,
                  8000 个"图标"实际全是看不见的空盒子。 */}
              {/* 区域探索进度:实时分支也要画(原先只在静态分支有,玩家在线时
                点「区域进度」按钮完全没反应)。 */}
            {showRegions && (regionProg || []).filter((r) => r.u != null && (r.items || []).length > 0).map((r, i) => (
              <div key={'rg' + i}
                className="map-region"
                style={{ left: r.u * mapPx, top: r.v * mapPx,
                  borderColor: r.pct >= 1 ? '#22c55e' : r.pct > 0 ? '#f59e0b' : '#64748b' }}
                title={r.name + ' · ' + Math.round((r.pct || 0) * 100) + '%'}>
                <span>{Math.round((r.pct || 0) * 100)}%</span>
              </div>
            ))}
              {pois.marks.map((p, i) => {
                const ic = pois.iconOf[p.k] || ''
                const cls = 'map-poi' + (pois.isSure(p) ? ' sure' : '') + (pois.isGot(p) ? ' got' : '')
                const st = { left: p.u * staticPx, top: p.v * staticPx }
                return isEmojiIcon(ic) ? (
                  <span key={'np' + p.k + i} className={cls + ' map-poi-emoji'} title={p.n}
                    onClick={() => setPickedPoi(p)} style={st}>{ic}</span>
                ) : (
                  <img key={'np' + p.k + i} alt="" draggable={false} className={cls}
                    src={imgURL(ic)} title={p.n}
                    onClick={() => setPickedPoi(p)} style={st} />
                )
              })}
              {/* 静态视图同样画采集物(wiki 3932 点 + 采集状态):这些是固定坐标,
                  不依赖实时位置,静态视图也该能看到并据此规划路线。 */}
              {gathers.marks.length > 0 && (
                <GatherCanvas
                  marks={gathers.marks}
                  mapPx={staticPx}
                  focusRef={staticFocusRef}
                  zoom={1}
                  vp={STATIC_VP}
                  onPick={setPickedPoi}
                />
              )}
              {/* 玩家自定义标记(0x0277):落库的世界坐标,静态视图同样可看。 */}
              {marks.marks.map((m) => (
                <div key={'mk' + m.markId}
                  className={'map-mark' + (m.isTrack ? ' track' : '')}
                  title={m.name || ('标记 ' + (m.type || ''))}
                  style={{ left: m.u * staticPx, top: m.v * staticPx }} />
              ))}
              {/* 区域探索进度：有进度的区域画圆点 + 完成率 */}
              {showRegions && (regionProg || []).filter((r) => r.u != null && (r.items || []).length > 0).map((r, i) => (
                <div key={'rg' + i}
                  className="map-region"
                  style={{ left: r.u * staticPx, top: r.v * staticPx,
                    borderColor: r.pct >= 1 ? '#22c55e' : r.pct > 0 ? '#f59e0b' : '#64748b' }}
                  title={r.name + ' · ' + Math.round((r.pct || 0) * 100) + '%'}>
                  <span>{Math.round((r.pct || 0) * 100)}%</span>
                </div>
              ))}
            </div>
          </div>
        )}

        {isLive && (hasMap ? (
        <div className="map-vp" ref={view.vpRef} {...view.handlers}>
          <div className="map-world" ref={worldRef} style={{ width: mapPx, height: mapPx }}
            onClick={(e) => {
              // 编辑态:点地图落一个路线点。把点击位置换算成世界坐标
              // (u,v 是底图归一化坐标;x = OX + u*Side,由当前 pos 的 x/u 反解 OX 与 Side)
              if (!routes.editing || !pos) return
              const rect = e.currentTarget.getBoundingClientRect()
              const u = (e.clientX - rect.left) / rect.width
              const v = (e.clientY - rect.top) / rect.height
              // 直接用后端下发的投影参数：u = (x - ox) / side。
              // 早前拿 pos.x / pos.u 反解 side，那只在 ox=0 时才成立；
              // 10003 实测 ox=306000 side=408000 时反解出的 side 大 2.5 倍，
              // 点地图 0.6 处的真实坐标 550800 会算成 612000，偏 612 米 ——
              // 而 /api/script/route 直接拿这串 x/y 导航，等于跑错地方。
              const side = pos.side || 0
              const OX = pos.ox || 0
              const OY = pos.oy || 0
              let wx = pos.x, wy = pos.y
              if (side > 0) {
                wx = Math.round(OX + u * side)
                wy = Math.round(OY + v * side)
              } else {
                // 没有底图参数（老后端 / 无底图场景）：保持玩家坐标，但明确告知
                console.warn("缺少 ox/side，路线落点回退为玩家坐标")
              }
              routes.addPoint({ x: wx, y: wy, z: pos.z || 0, u, v })
            }}>
            <img className="map-base" src={imgURL(`bigmap/${pos.img}.webp`)} alt={pos.sceneName}
              draggable={false} onError={() => setImgError(true)} />
            {pos.layer && !layerError && (
              <img className="map-layer" src={imgURL(`bigmap/${pos.layer.img}.webp`)} alt="" draggable={false}
                onError={() => setLayerError(true)}
                style={{
                  left: pos.layer.u0 * mapPx, top: pos.layer.v0 * mapPx,
                  width: (pos.layer.u1 - pos.layer.u0) * mapPx, height: (pos.layer.v1 - pos.layer.v0) * mapPx,
                }} />
            )}
            {/* 涂地:淡填充用一张格子位图(canvas,一格 8m),边界用 SVG 路径描细线——
                位图放大会糊,矢量则由浏览器按当前缩放重新栅格化,放到最大描边依旧是细线
                (vector-effect:non-scaling-stroke,见 usePaint 与 map.css)。
                两层都只在「有新格子」时重画一次;平移缩放全靠 .map-world 的 transform 与
                CSS 尺寸,不触发重绘。压在标记之下、层图之上。 */}
            {paint.on && paint.ready && (<>
              <canvas className="map-paint" ref={paint.attach}
                width={paint.w} height={paint.h}
                style={{ width: mapPx, height: mapPx }} />
              <svg className="map-paint-edge" viewBox={`0 0 ${paint.w} ${paint.h}`}
                preserveAspectRatio="none" style={{ width: mapPx, height: mapPx }}>
                <path d={paint.edge} />
              </svg>
            </>)}
            {/* POI 标记:与底图同属 .map-world(一起平移,不会相对底图抖动);尺寸恒定不随缩放变大,
                故位置用 left/top + translate(-50%,-50%) 定在锚点上。洞穴层的点也用底图投影,自然
                落在层图上。 */}
            {/* 跑图路线:编辑中的点与已保存的路线都画成折线 */}
            {(() => {
              const segs = []
              const cur = routes.editing ? routes.points : []
              if (cur.length > 1) segs.push({ key: "cur", pts: cur, cls: "drawing" })
              const act = routes.list.find((x) => x.id === routes.activeId)
              if (act && act.points && act.points.length > 1) {
                // 已存路线点是世界坐标,需投影;复用 pos 的 OX/Side 反解
                const side = pos && pos.u ? (pos.x / pos.u) : 0
                if (side > 0 && pos) {
                  const OX = pos.x - pos.u * side
                  const OY = pos.y - pos.v * side
                  const pts = act.points.map((pt) => ({ u: (pt.x - OX) / side, v: (pt.y - OY) / side }))
                  segs.push({ key: "act", pts, cls: "saved" })
                }
              }
              if (!segs.length) return null
              return (
                <svg className="map-route-layer" viewBox="0 0 1 1" preserveAspectRatio="none"
                  style={{ width: mapPx, height: mapPx }}>
                  {segs.map((sg) => (
                    <polyline key={sg.key} className={"route-line " + sg.cls}
                      points={sg.pts.map((p) => p.u + ',' + p.v).join(' ')} />
                  ))}
                  {(cur.length > 0 ? cur : []).map((p, i) => (
                    <circle key={i} className="route-dot" cx={p.u} cy={p.v} r="0.006" />
                  ))}
                </svg>
              )
            })()}
            {pois.marks.map((p, i) => {
              const ic = pois.iconOf[p.k] || ''
              const cls = 'map-poi' + (pois.isSure(p) ? ' sure' : '') + (pois.isGot(p) ? ' got' : '')
              const st = { left: p.u * mapPx, top: p.v * mapPx }
              return isEmojiIcon(ic) ? (
                <span key={i} className={cls + ' map-poi-emoji'} title={p.n}
                  onClick={() => setPickedPoi(p)} style={st}>{ic}</span>
              ) : (
                <img key={i} alt="" draggable={false} className={cls}
                  src={imgURL(ic)} title={p.n}
                  onClick={() => setPickedPoi(p)} style={st} />
              )
            })}
            {/* 大龙棋士:数据来自 wildpets(不是 POI 清单),但按地图图标的样式直接画游戏贴纸,
                无圆环,高度与其它地图图标一致;离开视野的最后所见压暗。 */}
            {wilds.chessMarks.map((p) => (
              <img key={p.id} alt="" draggable={false}
                className={'map-poi' + (p.stale ? ' chess-stale' : '')}
                src={imgURL(p.img)} title={wildTitle(p)}
                style={{ left: p.u * mapPx, top: p.v * mapPx }} />
            ))}
            {/* 稀兽花种:按花里那只混血精灵的血脉画大地图图标(与游戏内一致),里面是异色或炫彩个体的
                描一圈金色——与眠枭之星收集模式里「已确认还在」的点同一个视觉语言;是哪一种写在
                悬浮说明里,不另加标识。定位方式同 POI。 */}
            {flowers.marks.map((f) => (
              <img key={f.id} alt="" draggable={false}
                className={'map-poi map-flower' + (isMutated(f) ? ' sure' : '')}
                src={imgURL(f.icon)} title={flowerTitle(f)}
                style={{ left: f.u * mapPx, top: f.v * mapPx }} />
            ))}
            {/* 家园小窝:空窝画个虚线圈,住了宠物画头像;窝上有蛋则右上角挂个蛋图标;
                学院小窝(与之配对的蛋必定继承窝里那只的性格)描边换成绿色,与游戏里那个绿窝对应。
                悬浮看简要信息(见 nestTitle),点住户看宠物详情。同属 .map-world 一起平移。 */}
            {home.marks.map((n) => (
              <div key={n.id} title={nestTitle(n)}
                className={'map-nest' + (n.pet ? '' : ' empty') + (n.academy ? ' academy' : '')}
                data-gid={n.pet ? n.pet.gid : undefined}
                style={{ left: n.u * mapPx, top: n.v * mapPx }}>
                {n.pet
                  ? (n.pet.img ? <img src={imgURL(n.pet.img)} alt="" draggable={false} /> : <span>🐾</span>)
                  : <span className="map-nest-empty">空</span>}
                {n.egg && <img className="map-nest-egg" src={imgURL(n.egg.icon)} alt="" draggable={false} />}
              </div>
            ))}
            {/* 野生宠物标记:圆头像 + 类别描边(异色/炫彩、污染、最大/最小声音),同属 .map-world 一起
                平移。与 POI 同样尺寸恒定,故用 left/top + translate(-50%,-50%) 钉在锚点上。
                描边色按命中类别算(见 wildRing),不用 CSS 类组合——组合数太多。
                收集模式下已收集的加 .collected(头像上一道斜线,见 useWildPets 的 collected)。 */}
            {/* 采集点:Canvas 渲染(3932 个点若用 DOM + filter 会各自形成合成层, 直接卡死)。
                视口裁剪 + 图标缓存见 GatherCanvas.jsx。 */}
            {gathers.marks.length > 0 && (
              <GatherCanvas
                marks={gathers.marks}
                mapPx={mapPx}
                focusRef={focusRef}
                zoom={view.zoom || 1}
                vp={view.vp}
                onPick={setPickedPoi}
              />
            )}
            {/* 玩家轨迹热力(2026-12-09): 别人走过的格子 = 实测可通行。
                静态地形推不出「这条路通不通」, 但走过就是证据。
                visits 越深越常走, actors>=2 是多玩家交叉验证。 */}
            {track.cells.length > 0 && (
              <TrackCanvas
                cells={Object.assign(track.cells, { __gridCm: track.stats.gridCm })}
                mapPx={mapPx}
                focusRef={focusRef}
                zoom={view.zoom || 1}
                vp={view.vp}
                showRough={showTrackRough}
              />
            )}
            {/* 玩家自定义标记(0x0277):画成小旗, 正在追踪的高亮。 */}
            {marks.marks.map((m) => (
              <div key={'mk' + m.markId}
                className={'map-mark' + (m.isTrack ? ' track' : '')}
                title={m.name || ('标记 ' + (m.type || ''))}
                style={{ left: m.u * mapPx, top: m.v * mapPx }}>
                {m.isTrack ? '◎' : '◇'}
              </div>
            ))}
            {wilds.marks.map((p) => {
              const got = wilds.collected(p)
              const chess = (p.kinds || []).includes('chess')
              return (
                <div key={p.id} title={wildTitle(p, got)}
                  className={'map-wild' + (p.stale ? ' stale' : '') + (got ? ' collected' : '') + (chess ? ' chess' : '')}
                  style={{ left: p.u * mapPx, top: p.v * mapPx, ...wildRing(p.kinds) }}>
                  {p.img ? <img src={imgURL(p.img)} alt="" draggable={false} /> : <span>🐾</span>}
                </div>
              )
            })}
          </div>
          <div className="map-arrow" ref={arrowRef}>
            <svg viewBox="0 0 24 24" width="30" height="30">
              <path d="M12 2 L20 21 L12 16 L4 21 Z" fill="var(--red)" stroke="#fff" strokeWidth="1.5" strokeLinejoin="round" />
            </svg>
          </div>
          {/* 图层入口:仅窄屏显示(桌面侧栏常驻);带 .map-ctrl 类使点它不触发地图拖动。
              不复用 .filter-toggle——它的 display:none 会被后定义的 .map-btn{display:flex} 盖掉。 */}
          <button className="map-btn map-ctrl map-layers-btn" title="图层"
            onClick={() => setCollapsed((c) => !c)}>☰</button>
        </div>
        ) : (
          <div className="map-nomap">
            <div className="map-nomap-name">{pos.sceneName || '未知场景'}</div>
            <div className="muted">该场景无底图,仅显示坐标</div>
            <div className="map-coords">X {pos.x} · Y {pos.y} · Z {pos.z}</div>
          </div>
        ))}
        {/* 底部:场景层切换(复刻 wiki 地底分层标签)。当前只有地表层有底图,其余占位 */}
        <div className="map-floorbar">
          {/* 分层底图由后端按玩家所在区域自动切换（pos.layer.img），
              所以这里只做「状态指示」：当前在哪层就高亮哪层，不能点。
              早前四个按钮是死代码（无 onClick），看着能点实际无效，已修正。 */}
          <button className={"map-floor-tab" + (pos && pos.layer ? "" : " on")}
            title={pos && pos.layer ? "当前在地下层，点此查看地表" : "当前在地表"}>大地图</button>
          <button className={"map-floor-tab" + (pos && pos.layer ? " on" : " off")}
            title={pos && pos.layer ? ("当前层：" + (pos.layer.name || pos.layer.img || "地下")) : "进入洞穴后自动切换"}>
            {pos && pos.layer ? (pos.layer.name || "地下层") : "地底（未进入）"}
          </button>
        </div>

        {/* 视图切换:自动(有位置用实时) / 静态全图 / 强制实时 —— 同一时刻只渲染一套地图。 */}
        {/* 右下角控件组:视图切换 + 缩放 + 回到当前位置,同一容器同一套样式。
            视图切换放最上面:它是「看哪套地图」的总开关,其余是地图内的操作。 */}
        <div className="map-zoombar">
          <button className={"view" + (viewMode !== 'auto' ? " on" : "")}
            onClick={() => setMode(viewMode === 'auto' ? 'static' : viewMode === 'static' ? 'live' : 'auto')}
            title={'视图:' + (viewMode === 'auto' ? '自动(有实时位置就用实时)' : viewMode === 'static' ? '强制静态全图' : '强制实时') + ' · 点击切换'}>
            {viewMode === 'auto' ? '自动' : viewMode === 'static' ? '静态' : '实时'}
          </button>
          <span className="sep" />
          <button title="放大" onClick={() => isLive
            ? view.zoomAround(1.4, view.vp.w / 2, view.vp.h / 2)
            : setStaticZoomP(staticZoom * 1.4)}>+</button>
          <span className="lvl">{Math.round((isLive ? (view.zoom || 1) : staticZoom) * 100)}%</span>
          <button title="缩小" onClick={() => isLive
            ? view.zoomAround(1 / 1.4, view.vp.w / 2, view.vp.h / 2)
            : setStaticZoomP(staticZoom / 1.4)}>-</button>
          <button title="回到当前位置" onClick={() => view.setFollow(true)}
            style={{ color: view.follow ? "var(--accent)" : undefined }}>@</button>
        </div>

        </div>{/* /map-stage */}
      </div>{/* /map-shell */}
      {detailGid != null && <PetDetailModal gid={detailGid} onClose={() => setDetailGid(null)} />}
    </div>
  )
}
