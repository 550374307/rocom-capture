import React, { useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { AccountContext } from '../../context'
import { imgURL } from '../../components/icons'
import { Dropdown } from '../../components/dropdown'
import { snap } from '../map/motion'
import { usePanZoom } from '../map/usePanZoom'
import {
  subscribe, getPatrolPlan, getPatrolRuns, getPatrolRun, getPatrolStats,
  beginPatrol, postPatrolStation, endPatrol,
} from '../../api'

// 全图巡检页(二开新增)。
//
// 与实时地图页的关系:同一张底图、同一套 pan/zoom(直接复用 usePanZoom 与 motion 的 snap),
// 差别在**没有玩家箭头**——巡检要的是「这一片有没有稀有个体」,不是「我在哪」。
// 站点坐标由后端 /plan 聚类好并投影成 u/v(与 POI 同一套 db.Project),这里只负责画。
//
// 数据流:
//   /plan          聚类出站点序列(不落库,调参数就重算)
//   /begin         把当前站点序列变成一个批次,拿 runId
//   站内实时        订阅 SSE 的 wildpets,把「本站半径内的异色/炫彩」攒在本地
//   完成本站/跳过   一次 POST /station 把这一站的结果连同 hits 落库(异色由后端挑出来入库)
//   /end           收尾
//
// 为什么异色不边发现边入库:同一站重复上报会重复写 shiny_found,而巡检过程中玩家会来回走动、
// AOI 反复进出同一只。攒到「离开这一站」时一次性提交,一拍一次,天然幂等。

// STATUS 是站点状态到中文/色值的唯一口径,图例与 tooltip 都从这里取。
const STATUS = {
  pending: { label: '未巡', color: '#64748b' },
  done: { label: '已巡', color: '#22c55e' },
  found: { label: '有发现', color: '#f5b942' },
  skipped: { label: '已跳过', color: '#475569' },
}

// glassLabel 把 glass_type 翻成人话:1 普通炫彩 2 隐藏炫彩(与 pet/glass_info 同一套编号)。
const glassLabel = (g) => (g === 2 ? '隐藏炫彩' : g === 1 ? '炫彩' : '')

const fmtTime = (ts) => {
  if (!ts) return '—'
  const d = new Date(ts)
  const p = (n) => String(n).padStart(2, '0')
  return d.getMonth() + 1 + '/' + d.getDate() + ' ' + p(d.getHours()) + ':' + p(d.getMinutes())
}

// hitsJsonOf 把本地攒下的野怪观测收成后端认得的形状 {pets:[{species,lv,x,y,z,shiny,glassType,...}]}。
// 后端只挑 shiny=1 或 glassType>0 的入 shiny_found,其余字段原样留在 patrol_station.hits_json。
const hitsJsonOf = (list) => JSON.stringify({
  pets: (list || []).map((p) => ({
    species: p.n || '', lv: p.lv || 0,
    x: p.x, y: p.y, z: p.z || 0,
    shiny: (p.kinds || []).includes('shiny') ? 1 : 0,
    glassType: (p.kinds || []).includes('colorful') ? 1 : 0,
    mutation: p.mutation || 0,
  })),
})

export default function PatrolPage() {
  const account = useContext(AccountContext)

  // —— 规划参数 ——
  const [radius, setRadius] = useState(150)
  const [limit, setLimit] = useState(50)
  const [scene, setScene] = useState(10003)
  const [plan, setPlan] = useState(null)
  const [loading, setLoading] = useState(false)
  const [err, setErr] = useState('')

  // —— 运行态 ——
  const [runId, setRunId] = useState(null)
  const [cur, setCur] = useState(0)             // 当前站下标(plan.stations 的 idx)
  const [stStatus, setStStatus] = useState({})  // idx -> 状态(本地乐观值)
  const [hits, setHits] = useState({})          // idx -> 本地攒下的异色/炫彩观测
  const [histId, setHistId] = useState(null)    // 非空 = 正在看历史批次
  const [hist, setHist] = useState(null)        // 历史批次详情

  // —— 列表与汇总 ——
  const [runs, setRuns] = useState([])
  const [stats, setStats] = useState({ totalRuns: 0, totalShiny: 0, totalGlass: 0, bySpecies: [], found: [] })

  const [picked, setPicked] = useState(null)

  // —— 地图视图(复用实时地图页的 pan/zoom)——
  const view = usePanZoom(true, (target) => {
    const el = target && target.closest ? target.closest('.patrol-dot') : null
    setPicked(el ? Number(el.dataset.idx) : null)
  })
  const { focusRef, stRef } = view
  const worldRef = useRef(null)

  // applyFrame 把 focus/zoom 写成 world 层的平移;逐帧跑是因为拖动时直接改 focusRef
  // (不进 state,否则每次 pointermove 都重渲染整页)。与 MapPage 同一套算法,只是没有箭头。
  const applyFrame = useCallback(() => {
    const { zoom: z, vp: v } = stRef.current
    if (!worldRef.current) return
    const f = focusRef.current
    const px = (Math.min(v.w, v.h) || 900) * z
    const left = snap(v.w / 2 - f.u * px)
    const top = snap(v.h / 2 - f.v * px)
    worldRef.current.style.transform = 'translate3d(' + left + 'px,' + top + 'px,0)'
  }, [stRef, focusRef])

  useEffect(() => {
    let raf = 0
    const tick = () => { applyFrame(); raf = requestAnimationFrame(tick) }
    raf = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(raf)
  }, [applyFrame])
  useLayoutEffect(applyFrame)

  // 进页面给一个「全景」缩放:底图是正方形,视口通常更宽,zoom=1 会在左右留两条黑边。
  // 按 max(w,h)/min(w,h) 放到底图铺满视口为止(只做一次,之后用户自己缩放)。
  const fitted = useRef(false)
  useEffect(() => {
    const { w, h } = view.vp
    if (fitted.current || !w || !h) return
    fitted.current = true
    view.setFollow(false)
    view.setZoom(Math.min(4, Math.max(1, Math.max(w, h) / Math.min(w, h))))
  }, [view.vp]) // eslint-disable-line react-hooks/exhaustive-deps

  // —— 数据加载 ——
  const loadPlan = useCallback(async () => {
    setLoading(true)
    setErr('')
    try {
      const d = await getPatrolPlan({ radius, limit, scene })
      if (d && d.ok === false) {
        setErr('规划失败')
        setPlan(null)
      } else {
        setPlan(d || null)
        setPicked(null)
      }
    } catch {
      setErr('规划请求失败')
    } finally {
      setLoading(false)
    }
  }, [radius, limit, scene])

  const loadRuns = useCallback(() => {
    getPatrolRuns(20).then((d) => setRuns((d && d.runs) || [])).catch(() => {})
  }, [])

  const loadStats = useCallback(() => {
    getPatrolStats(200).then((d) => {
      if (!d) return
      setStats({
        totalRuns: d.totalRuns || 0, totalShiny: d.totalShiny || 0, totalGlass: d.totalGlass || 0,
        bySpecies: d.bySpecies || [], found: d.found || [],
      })
    }).catch(() => {})
  }, [])

  useEffect(() => { loadPlan() }, [loadPlan])
  useEffect(() => { loadRuns(); loadStats() }, [account, loadRuns, loadStats])

  // —— 站内实时:订阅 wildpets,把本站半径内的异色/炫彩攒起来 ——
  // 只在「有活动批次且不在看历史」时订阅;换站或换图时清空去重集。
  const curRef = useRef(0)
  curRef.current = cur
  const planRef = useRef(null)
  planRef.current = plan
  const radiusRef = useRef(radius)
  radiusRef.current = radius
  const seenRef = useRef(new Set())

  useEffect(() => {
    if (!runId || histId != null) return undefined
    seenRef.current = new Set()
    return subscribe((m) => {
      if (m.type !== 'wildpets') return
      const p = planRef.current
      const st = p && p.stations ? p.stations[curRef.current] : null
      if (!st) return
      const r = radiusRef.current * 100 // 米 -> 厘米
      const fresh = []
      for (const pet of ((m.data && m.data.pets) || [])) {
        if (pet.stale) continue
        const kinds = pet.kinds || []
        if (!kinds.includes('shiny') && !kinds.includes('colorful')) continue
        if (seenRef.current.has(pet.id)) continue
        if (Math.hypot(pet.x - st.x, pet.y - st.y) > r) continue
        seenRef.current.add(pet.id)
        fresh.push(pet)
      }
      if (!fresh.length) return
      const idx = curRef.current
      setHits((prev) => ({ ...prev, [idx]: [...(prev[idx] || []), ...fresh] }))
    })
  }, [runId, histId, account])

  // —— 批次操作 ——
  const start = async () => {
    if (!plan || !plan.stations || !plan.stations.length) return
    const stations = plan.stations.map((s) => ({
      x: s.x, y: s.y, nArea: s.nArea, nPet: s.nPet, legM: s.legM,
    }))
    const r = await beginPatrol({ radiusM: radius, sceneResId: scene, stations })
    if (r && r.runId) {
      setRunId(r.runId)
      setCur(0)
      setStStatus({})
      setHits({})
      setHistId(null)
      setHist(null)
      loadRuns()
    }
  }

  // commitStation 把第 idx 站的结果落库。status 缺省按「有没有发现」自动定成 found / done。
  const commitStation = async (idx, nextStatus) => {
    if (!runId) return
    const list = hits[idx] || []
    const status = nextStatus || (list.length ? 'found' : 'done')
    await postPatrolStation({ runId, idx, status, hitsJson: list.length ? hitsJsonOf(list) : '' })
    setStStatus((prev) => ({ ...prev, [idx]: status }))
  }

  const next = async () => {
    const idx = cur
    await commitStation(idx, null)
    setCur(Math.min(idx + 1, (plan && plan.stations ? plan.stations.length : 1) - 1))
    loadStats()
    loadRuns()
  }

  const skip = async () => {
    const idx = cur
    await commitStation(idx, 'skipped')
    setCur(Math.min(idx + 1, (plan && plan.stations ? plan.stations.length : 1) - 1))
    loadRuns()
  }

  const finish = async () => {
    if (!runId) return
    await commitStation(cur, null)
    await endPatrol(runId, 'done')
    setRunId(null)
    setCur(0)
    setStStatus({})
    setHits({})
    loadRuns()
    loadStats()
  }

  const abort = async () => {
    if (!runId) return
    await endPatrol(runId, 'aborted')
    setRunId(null)
    setCur(0)
    setStStatus({})
    setHits({})
    loadRuns()
  }

  // abortRun 给历史里卡在 running 的批次收尾(前端刷新会丢掉 runId,见上面的说明)。
  const abortRun = async (id) => {
    await endPatrol(id, 'aborted')
    setHistId(null)
    setHist(null)
    loadRuns()
  }

  const openRun = async (id) => {
    if (histId === id) { setHistId(null); setHist(null); return }
    const d = await getPatrolRun(id)
    if (d && d.run) { setHistId(id); setHist(d) }
  }

  // —— 渲染数据 ——
  const isHist = histId != null && hist
  const mapInfo = (isHist ? hist.map : plan && plan.map) || {}
  const stations = useMemo(() => {
    if (isHist) return hist.stations || []
    const list = (plan && plan.stations) || []
    return list.map((s) => ({ ...s, status: stStatus[s.idx] || 'pending' }))
  }, [isHist, hist, plan, stStatus])

  // 历史批次的异色按站点分组,画在 tooltip 里;活动批次的用本地攒下的那份。
  const foundByStation = useMemo(() => {
    const m = {}
    if (isHist) {
      for (const f of (hist.found || [])) (m[f.stationIdx] = m[f.stationIdx] || []).push(f)
    } else {
      for (const k of Object.keys(hits)) m[Number(k)] = hits[k]
    }
    return m
  }, [isHist, hist, hits])

  const vpSide = Math.min(view.vp.w || 0, view.vp.h || 0)
  const mapPx = (vpSide > 50 ? vpSide : 900) * (view.zoom || 1)

  const routePoints = useMemo(() => {
    if (!stations.length) return ''
    return stations
      .filter((s) => s.u != null && s.v != null)
      .map((s) => (s.u * mapPx) + ',' + (s.v * mapPx))
      .join(' ')
  }, [stations, mapPx])

  const curStation = !isHist && plan && plan.stations ? plan.stations[cur] : null
  const curHits = curStation ? (hits[curStation.idx] || []) : []
  const doneCount = stations.filter((s) => s.status && s.status !== 'pending').length
  const pickedStation = picked != null ? stations[picked] : null
  const pickedFound = pickedStation ? (foundByStation[pickedStation.idx] || []) : []

  return (
    <div className="patrol-page">
      <div className="patrol-topbar">
        <div className="patrol-topbar-title">
          <span className={'dot' + (runId ? ' on' : ' off')} />
          全图巡检
        </div>
        <Dropdown
          className="patrol-scene" title="巡检场景"
          opts={((plan && plan.scenes) || []).map((s) => [String(s.sceneResId),
            s.sceneName + ' · ' + s.nArea + ' 区域'])}
          value={String(scene)} onChange={(v) => setScene(Number(v))}
        />
        <div className="patrol-topbar-stat">
          <b>{plan ? plan.nAreas || 0 : '—'}</b> 刷新区域
          <span className="sep" />
          <b>{plan ? plan.nStations || 0 : '—'}</b> 站
          <span className="sep" />
          <b>{plan ? plan.totalKm || 0 : '—'}</b> km
          <span className="sep" />
          约 <b>{plan ? plan.estMinutes || 0 : '—'}</b> 分钟
        </div>
        <button className="btn" onClick={loadPlan} disabled={loading}>
          {loading ? '规划中…' : '重新规划'}
        </button>
      </div>

      <div className="patrol-shell">
        <div className="patrol-stage">
          <div className="patrol-vp" ref={view.vpRef} {...view.handlers}>
            <div className="patrol-world" ref={worldRef} style={{ width: mapPx, height: mapPx }}>
              {mapInfo.img ? (
                <img className="patrol-base" src={imgURL('bigmap/' + mapInfo.img + '.webp')} alt="" draggable={false} />
              ) : null}
              {stations.length > 1 && (
                <svg className="patrol-route" width={mapPx} height={mapPx} viewBox={'0 0 ' + mapPx + ' ' + mapPx}>
                  <polyline points={routePoints} />
                </svg>
              )}
              {stations.map((s) => (s.u == null ? null : (
                <div key={'st' + s.idx}
                  className={'patrol-dot ' + (s.status || 'pending') + (s.idx === cur && !isHist ? ' cur' : '')}
                  data-idx={s.idx}
                  style={{ left: s.u * mapPx, top: s.v * mapPx }}
                  title={'#' + s.idx + ' · ' + (STATUS[s.status] || STATUS.pending).label} />
              )))}
            </div>
            {!stations.length && (
              <div className="patrol-nomap">
                <div className="patrol-nomap-title">{err || '没有可巡检的站点'}</div>
                <div className="patrol-nomap-hint">
                  {plan && plan.nAreas === 0
                    ? 'wild_area 表为空:把 wild_area_pet.csv 放到 /opt/rocom/ 后重启服务即可导入。'
                    : '换个场景或调大半径再规划一次。'}
                </div>
              </div>
            )}
            {/* map-ctrl:usePanZoom 只对带这个类的元素跳过 setPointerCapture,
                否则 pointerup 被重定向到视口,桌面端点缩放按钮不触发 click。 */}
            <div className="patrol-zoombar map-ctrl">
              <button onClick={() => view.setZoom(Math.min(10, (view.zoom || 1) * 1.3))} title="放大">+</button>
              <span className="lvl">{Math.round((view.zoom || 1) * 100)}%</span>
              <button onClick={() => view.setZoom(Math.max(0.5, (view.zoom || 1) / 1.3))} title="缩小">−</button>
            </div>
            <div className="patrol-legend">
              {Object.keys(STATUS).map((k) => (
                <span key={k} className="patrol-legend-item">
                  <i style={{ background: STATUS[k].color }} />{STATUS[k].label}
                </span>
              ))}
            </div>
            {pickedStation && (
              <div className="patrol-tip">
                <div className="patrol-tip-head">
                  站点 #{pickedStation.idx}
                  <span className="patrol-tip-status" style={{ color: (STATUS[pickedStation.status] || STATUS.pending).color }}>
                    {(STATUS[pickedStation.status] || STATUS.pending).label}
                  </span>
                </div>
                <div className="patrol-tip-row"><span>坐标</span><b>{pickedStation.x}, {pickedStation.y}</b></div>
                <div className="patrol-tip-row"><span>覆盖区域</span><b>{pickedStation.nArea}</b></div>
                <div className="patrol-tip-row"><span>精灵种类</span><b>{pickedStation.nPet}</b></div>
                {(pickedStation.pets || []).length > 0 && (
                  <div className="patrol-tip-pets">{(pickedStation.pets || []).join(' · ')}</div>
                )}
                {pickedFound.length > 0 && (
                  <div className="patrol-tip-found">
                    <div className="patrol-tip-found-head">本站发现 {pickedFound.length} 只</div>
                    {pickedFound.map((f, i) => (
                      <div key={'f' + i} className="patrol-tip-found-row">
                        {f.species || f.n || '未知'}
                        {(f.glassType > 0 || (f.kinds || []).includes('colorful')) ? ' · ' + (glassLabel(f.glassType) || '炫彩') : ''}
                        {(f.shiny === 1 || (f.kinds || []).includes('shiny')) ? ' · 异色' : ''}
                      </div>
                    ))}
                  </div>
                )}
                <div className="patrol-tip-hint">点地图空白处关闭</div>
              </div>
            )}
          </div>
        </div>

        <aside className="patrol-side">
          <div className="patrol-side-scroll">
            <section className="patrol-card">
              <div className="patrol-card-head">
                <h3>{isHist ? '历史批次 #' + histId : runId ? '巡检进行中' : '巡检参数'}</h3>
                {runId && !isHist && (
                  <span className="patrol-progress">{doneCount}/{stations.length}</span>
                )}
              </div>

              {isHist ? (
                <>
                  <div className="patrol-kv"><span>开始</span><b>{fmtTime(hist.run.startedAt)}</b></div>
                  <div className="patrol-kv"><span>状态</span><b>{hist.run.status === 'done' ? '已完成' : hist.run.status === 'aborted' ? '已中止' : '进行中'}</b></div>
                  <div className="patrol-kv"><span>半径</span><b>{Math.round(hist.run.radiusM || 0)} m</b></div>
                  <div className="patrol-kv"><span>已巡</span><b>{hist.run.nDone}/{hist.run.nStations}</b></div>
                  <div className="patrol-kv"><span>异色/炫彩</span><b style={{ color: 'var(--gold)' }}>{hist.run.nFound}</b></div>
                  <button className="btn" onClick={() => { setHistId(null); setHist(null) }}>返回当前规划</button>
                  {/* 刷新/关页会让前端丢掉 runId,那个批次就永远停在 running。
                      这里给它一个收尾的出口,否则它会在历史里挂一辈子。 */}
                  {hist.run.status === 'running' && (
                    <button className="btn" onClick={() => abortRun(hist.run.id)}>中止此批次</button>
                  )}
                </>
              ) : (
                <>
                  <label className="patrol-field">
                    <span>覆盖半径 <b>{radius} m</b></span>
                    <input type="range" min="50" max="500" step="10" value={radius}
                      onChange={(e) => setRadius(Number(e.target.value))} />
                  </label>
                  <label className="patrol-field">
                    <span>站点数 <b>{limit}</b></span>
                    <input type="range" min="10" max="200" step="10" value={limit}
                      onChange={(e) => setLimit(Number(e.target.value))} />
                  </label>
                  {!runId ? (
                    <button className="btn primary patrol-wide"
                      onClick={start}
                      disabled={!plan || !stations.length}>
                      开始巡检
                    </button>
                  ) : (
                    <>
                      <div className="patrol-cur">
                        <div className="patrol-cur-head">
                          第 {cur + 1} / {stations.length} 站
                          {curHits.length > 0 && <span className="patrol-cur-hit">本站已发现 {curHits.length} 只</span>}
                        </div>
                        <div className="patrol-cur-coord">
                          {curStation ? curStation.x + ', ' + curStation.y : '—'}
                          {curStation && curStation.nPet ? ' · ' + curStation.nPet + ' 种' : ''}
                        </div>
                        {curHits.length > 0 && (
                          <div className="patrol-cur-list">
                            {curHits.map((h, i) => (
                              <span key={'h' + i} className="patrol-hit">
                                {h.n || '未知'}
                                {(h.kinds || []).includes('shiny') && <i className="patrol-tag shiny">异色</i>}
                                {(h.kinds || []).includes('colorful') && <i className="patrol-tag glass">炫彩</i>}
                              </span>
                            ))}
                          </div>
                        )}
                      </div>
                      <div className="patrol-row">
                        <button className="btn primary" onClick={next}title="提交本站结果并前进">完成本站</button>
                        <button className="btn" onClick={skip}>跳过</button>
                      </div>
                      <div className="patrol-row">
                        <button className="btn" onClick={finish}>结束批次</button>
                        <button className="btn" onClick={abort}>中止</button>
                      </div>
                      <p className="patrol-note">
                        本站的异色/炫彩先攒在本地,离开这一站时才一次性落库(同站重复上报会重复记)。
                      </p>
                    </>
                  )}
                </>
              )}
            </section>

            <section className="patrol-card">
              <div className="patrol-card-head"><h3>汇总</h3></div>
              <div className="patrol-stats">
                <div className="patrol-stat"><b>{stats.totalRuns}</b><span>批次</span></div>
                <div className="patrol-stat"><b style={{ color: '#7ad3ff' }}>{stats.totalShiny}</b><span>异色</span></div>
                <div className="patrol-stat"><b style={{ color: '#c792ea' }}>{stats.totalGlass}</b><span>炫彩</span></div>
              </div>
              {(stats.bySpecies || []).length > 0 && (
                <div className="patrol-species">
                  {stats.bySpecies.slice(0, 12).map((s) => (
                    <span key={s.species} className="patrol-species-tag">{s.species || '未知'} ×{s.n}</span>
                  ))}
                </div>
              )}
            </section>

            <section className="patrol-card">
              <div className="patrol-card-head">
                <h3>历史批次</h3>
                <button className="patrol-link" onClick={loadRuns}>刷新</button>
              </div>
              {runs.length === 0 ? (
                <div className="patrol-empty">还没有巡检记录</div>
              ) : (
                <div className="patrol-runs">
                  {runs.map((r) => (
                    <button key={r.id} className={'patrol-run' + (histId === r.id ? ' on' : '')}
                      onClick={() => openRun(r.id)}>
                      <span className="patrol-run-id">#{r.id}</span>
                      <span className="patrol-run-time">{fmtTime(r.startedAt)}</span>
                      <span className={'patrol-run-badge ' + r.status}>
                        {r.status === 'done' ? '完成' : r.status === 'aborted' ? '中止' : '进行中'}
                      </span>
                      <span className="patrol-run-num">{r.nDone}/{r.nStations}</span>
                      {r.nFound > 0 && <span className="patrol-run-found">★{r.nFound}</span>}
                    </button>
                  ))}
                </div>
              )}
            </section>

            <section className="patrol-card">
              <div className="patrol-card-head">
                <h3>异色画廊</h3>
                <button className="patrol-link" onClick={loadStats}>刷新</button>
              </div>
              {(stats.found || []).length === 0 ? (
                <div className="patrol-empty">还没有发现记录</div>
              ) : (
                <div className="patrol-gallery">
                  {(stats.found || []).map((f) => (
                    <div key={f.id} className="patrol-shiny">
                      <div className="patrol-shiny-name">{f.species || '未知'}</div>
                      <div className="patrol-shiny-tags">
                        {f.shiny === 1 && <i className="patrol-tag shiny">异色</i>}
                        {f.glassType > 0 && <i className="patrol-tag glass">{glassLabel(f.glassType)}</i>}
                        {f.lv > 0 && <i className="patrol-tag lv">Lv.{f.lv}</i>}
                      </div>
                      <div className="patrol-shiny-meta">
                        #{f.runId} / 站 {f.stationIdx} · {fmtTime(f.foundAt)}
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </section>
          </div>
        </aside>
      </div>
    </div>
  )
}
