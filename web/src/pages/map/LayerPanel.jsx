import React from 'react'
import { imgURL } from '../../components/icons'
import { WILD_LAYERS, CHESS_LAYER } from './useWildPets'

// 采集物分类:按名称关键字把 54 种归成 花草 / 菌菇 / 果树 / 矿石 / 其它。
// 用户诉求:种类太多平铺难找,要能折叠展开、按类批量开关。
const GATHER_CATS = [
  { k: 'flora', n: '花草', re: /花|草|兰|铃|叶|藤|莲|葵|薇/ },
  { k: 'fungus', n: '菌菇', re: /菇|菌|耳|茄/ },
  { k: 'tree', n: '果树', re: /树|果/ },
  { k: 'ore', n: '矿石', re: /石|矿|晶|玉|刚|琉璃|碧玺|锥/ },
]
function gatherCat(name) {
  for (const c of GATHER_CATS) if (c.re.test(name || '')) return c.k
  return 'other'
}
const CAT_ORDER = [...GATHER_CATS.map((c) => c.k), 'other']
const CAT_NAME = Object.fromEntries([...GATHER_CATS.map((c) => [c.k, c.n]), ['other', '其它']])

// LayerPanel 图层侧栏:POI 图层开关;可收集图层(眠枭之星/不咕钟零件)行右侧另有收集模式小开关
// (开 = 隐藏该图层已收集的点,判定来源见 usePois.js)。另有「野生宠物」一组:不是固定点位,
// 而是附近实时刷出的稀有个体(见 useWildPets.js);其中最大/最小声音两行也有收集模式开关
// (开 = 已收集的标记划斜线,不隐藏)。「稀兽花种」并入「地图图标」一组:它同样是
// 地图图标,只是点位每天/每两周重投、由流量攒出而非后端 POI 清单(见 useFlowers.js)。
// 家园小窝不在此列:那层始终开着,不给开关也不占图例(见 useHomeNests.js)。
// 复用宠物列表那套 .filters:桌面常驻左列,移动端为侧滑抽屉(collapsed 控制开合)。
export default function LayerPanel({ pois, wilds, flowers, paint, gathers, collapsed, onClose }) {
  const { kinds, poiOn, togglePoi, collectOn, toggleCollect } = pois
  // 采集物面板:搜索关键词 + 折叠展开的分类集合(默认全折叠,避免 54 项平铺)。
  const [gk, setGk] = React.useState('')
  const [gOpen, setGOpen] = React.useState(() => new Set())
  const toggleCat = (k) => setGOpen((prev) => {
    const n = new Set(prev)
    if (n.has(k)) n.delete(k); else n.add(k)
    return n
  })
  // 按分类归组,组内按总数降序;搜索词命中名称才保留。
  const gatherByCat = React.useMemo(() => {
    const kw = gk.trim().toLowerCase()
    const map = new Map()
    for (const g of (gathers && gathers.groups) || []) {
      if (kw && !(g.name || '').toLowerCase().includes(kw)) continue
      const c = gatherCat(g.name)
      if (!map.has(c)) map.set(c, [])
      map.get(c).push(g)
    }
    for (const list of map.values()) list.sort((a, b) => (b.total || 0) - (a.total || 0))
    return CAT_ORDER.filter((c) => map.has(c)).map((c) => ({ k: c, n: CAT_NAME[c], items: map.get(c) }))
  }, [gathers && gathers.groups, gk])
  // 花种没有收集模式(异色/炫彩随列表就位,不用逐朵去点),故排在同样没有收集开关的图层
  // (魔力之源…眠枭庇护所)之后、带收集开关的那批(眠枭之星/不咕钟零件)之前;
  // 一个收集图层都没有的场景里就排在末尾。
  const flowerAt = (() => {
    const i = kinds.findIndex((k) => k.collect)
    return i < 0 ? kinds.length : i
  })()
  /* 稀兽花种同样是地图图标,只是点位不固定(每天/每两周重投),故不走后端的 POI kinds,
     而由 useFlowers 从流量里攒出来。
     本场景没有花种时整行不出现,与上面那些「本场景无点位就不给开关」的图层一致。
     图上有异色或炫彩花种时整行高亮:开这层就是为了找它,不该还得自己在几十朵里挨个看。
     参观好友世界时画的是**好友的**花,图层名标出来,免得当成自己的。 */
  const flowerRow = flowers.num > 0 ? (
    <div className="map-layer-row" key="flowers">
      <button className={'map-layer-btn' + (flowers.on ? ' on' : '') + (flowers.on && flowers.mutated ? ' mutated' : '')}
        onClick={flowers.toggle}
        title={[flowers.visit ? '正在参观的好友世界里的花种' : null,
          flowers.mutated ? `其中 ${flowers.mutated} 朵是异色或炫彩` : null,
        ].filter(Boolean).join(' · ') || undefined}>
        <img src={imgURL('flower/img_icon_huazhong_png.webp')} alt="" draggable={false} />
        <span className="map-layer-name">{flowers.visit ? '稀兽花种(好友)' : '稀兽花种'}</span>
        <span className="muted">{flowers.num}</span>
      </button>
    </div>
  ) : null
  /* 大龙棋士:与稀兽花种一样不是 POI 清单里的固定点,而是连续捕捉在附近刷出的赛季 NPC
     (数据仍走 wildpets,后端只推带龙龙骰的大个体)。整行始终显示(本场景没有时计数为 0),
     方便提前打开开关;排在「地图图标」组最后一行(不咕钟零件下面)。 */
  const chessRow = (
    <div className="map-layer-row" key="chess">
      <button className={'map-layer-btn' + (wilds.chessOn ? ' on' : '')}
        onClick={wilds.toggleChess}
        title={wilds.numChessStale
          ? `视野内 ${wilds.numChess - wilds.numChessStale} · 已离开视野 ${wilds.numChessStale}`
          : undefined}>
        <img src={imgURL(CHESS_LAYER.icon)} alt="" draggable={false} />
        <span className="map-layer-name">{CHESS_LAYER.n}</span>
        <span className="muted">{wilds.numChess}</span>
      </button>
    </div>
  )
  return (
    <>
      <div className={'filters-backdrop' + (collapsed ? '' : ' show')} onClick={onClose} />
      <aside className={'filters map-filters' + (collapsed ? ' collapsed' : '')}>
        <div className="filters-bar">
          <span className="filters-title">图层</span>
          <button className="icon-btn" onClick={onClose} aria-label="关闭图层">✕</button>
        </div>
        <div className="filter-group">
          <label>地图图标</label>
          {kinds.map((k, i) => (
            <React.Fragment key={k.k}>
              {i === flowerAt && flowerRow}
              <div className="map-layer-row">
                <button className={'map-layer-btn' + (poiOn.has(k.k) ? ' on' : '')}
                  onClick={() => togglePoi(k.k)}>
                  <img src={imgURL(k.icon)} alt="" draggable={false} />
                  <span className="map-layer-name">{k.n}</span>
                  <span className="muted">{k.num}</span>
                </button>
                {k.collect && (
                  <button className={'map-collect-btn' + (collectOn.has(k.k) ? ' on' : '')}
                    onClick={() => toggleCollect(k.k)} disabled={!poiOn.has(k.k)}
                    title="收集模式:显示全部,已收集的点半透明压暗(需先开启图层)" aria-label={`${k.n}收集模式`}
                    aria-pressed={collectOn.has(k.k)}>✓</button>
                )}
              </div>
            </React.Fragment>
          ))}
          {flowerAt >= kinds.length && flowerRow}
          {chessRow}
        </div>
        {/* 采集物(矿物/果树/魔法石):与野生宠同属「实时刷出的实体」,不是固定 POI。
            只有走过的地方才会出现在列表里(服务器按 AOI 下发,见 useGathers.js)。 */}
        {gathers && gathers.groups.length > 0 && (
          <div className="filter-group">
            <label>采集物</label>
            {/* 主开关:样式与「地图图标」那组一致(色块 + 名称 + 数量),不再用 img。 */}
            <div className="map-layer-row">
              <button className={'map-layer-btn' + (gathers.on ? ' on' : '')}
                onClick={gathers.toggle}
                title="静态采集点全集(wiki wt_gather 3932 个), 状态由后端按 AOI 实测推断">
                <span className="map-wild-swatch" style={{ borderColor: '#f59e0b' }} />
                <span className="map-layer-name">采集物</span>
                <span className="muted">{gathers.marks.length}/{gathers.stats.total}</span>
              </button>
              {/* 收集模式:与眠枭之星同一套按钮与语义(显示全部,已收集的压暗) */}
              <button className={'map-collect-btn' + (gathers.collectOn ? ' on' : '')}
                onClick={gathers.toggleCollect} disabled={!gathers.on}
                title="收集模式:显示全部,已采集的点半透明压暗(需先开启图层)"
                aria-label="采集物收集模式" aria-pressed={gathers.collectOn}>✓</button>
            </div>
            {/* 搜索:54 种平铺难找,按名称筛一遍 */}
            <div className="map-gather-search">
              <input placeholder="搜索采集物,如 黄石榴石 / 海神花" value={gk}
                onChange={(e) => setGk(e.target.value)} />
              {gk && <button className="map-gather-clear" onClick={() => setGk('')} title="清空">✕</button>}
            </div>
            {/* 分类折叠:花草 / 菌菇 / 果树 / 矿石 / 其它,默认全折叠。
                类名右侧显示「已开/总数」,点类名展开;展开后逐项开关。 */}
            {gatherByCat.map((cat) => {
              const open = gOpen.has(cat.k)
              const onCnt = cat.items.filter((g) => gathers.kindOn.has(g.name)).length
              return (
                <div className={'map-gather-cat' + (open ? ' open' : '')} key={cat.k}>
                  <button className="map-gather-cat-head" onClick={() => toggleCat(cat.k)}>
                    <span className="chev">{open ? '▾' : '▸'}</span>
                    <span className="map-layer-name">{cat.n}</span>
                    <span className="muted">{onCnt > 0 ? onCnt + '/' : ''}{cat.items.length}</span>
                  </button>
                  {open && (
                    <div className="map-gather-kinds">
                      {cat.items.map((g) => {
                        const on = gathers.kindOn.has(g.name)
                        return (
                          <button key={g.name}
                            className={'map-gather-kind' + (on ? ' on' : ' off')}
                            onClick={() => gathers.toggleKind(g.name)}
                            title={g.name + ' · 共' + g.total + ' 未采集' + g.unpicked + ' 已采集' + g.collected + (on ? '(已开启)' : '(未开启,点击显示)')}>
                            {g.icon
                              ? <img src={imgURL(g.icon)} alt="" draggable={false} />
                              : <span className="map-gather-dot" />}
                            <em>{g.name}</em>
                            <b>{g.unpicked > 0 ? g.unpicked : ''}</b>
                          </button>
                        )
                      })}
                    </div>
                  )}
                </div>
              )
            })}
          </div>
        )}
        <div className="filter-group">
          <label>野生宠物</label>
          {WILD_LAYERS.map(({ k, n, color, collect }) => {
            // 计数含灰点(与图上标记一致),悬浮再拆开说明其中多少已离开视野。
            const num = wilds.num[k] || 0
            const gone = wilds.numStale[k] || 0
            return (
              <div className="map-layer-row" key={k}>
                <button className={'map-layer-btn map-wild-btn' + (wilds.on.has(k) ? ' on' : '')}
                  onClick={() => wilds.toggle(k)}
                  title={gone ? `视野内 ${num - gone} · 已离开视野 ${gone}` : undefined}>
                  <span className="map-wild-swatch" style={{ borderColor: color }} />
                  <span className="map-layer-name">{n}</span>
                  <span className="muted">{num}</span>
                </button>
                {/* 收集模式:同眠枭之星那颗小开关,但不隐藏,而是在已收集的标记上划一道斜线 */}
                {collect && (
                  <button className={'map-collect-btn' + (wilds.collectOn.has(k) ? ' on' : '')}
                    onClick={() => wilds.toggleCollect(k)} disabled={!wilds.on.has(k)}
                    title="收集模式:盒子里已有同进化链的雌性同端满声音个体时,标记上划斜线(需先开启图层)"
                    aria-label={`${n}收集模式`} aria-pressed={wilds.collectOn.has(k)}>✓</button>
                )}
              </div>
            )
          })}
        </div>
        <div className="filter-group">
          <label>涂色模式</label>
          <div className="map-layer-row">
            <button className={'map-layer-btn' + (paint.on ? ' on' : '')}
              onClick={paint.toggle} disabled={!paint.available}
              title={paint.available ? '把「刷新过野生精灵」的区域涂色' : '该场景没有底图,无法涂色'}>
              <span className="map-paint-swatch" />
              <span className="map-layer-name">刷新过精灵的区域</span>
            </button>
            {/* 重置只清当前场景/当前层。误点代价不小(要重走一遍),故要确认一次。 */}
            <button className="map-collect-btn on" onClick={() => {
              if (window.confirm('清空本场景已涂的区域?重来一遍要重新走。')) paint.reset()
            }} disabled={!paint.available} title="重置本场景的涂色" aria-label="重置涂色">↺</button>
          </div>
        </div>
        <div className="filters-foot">
          <button className="btn primary" onClick={onClose}>查看地图</button>
        </div>
      </aside>
    </>
  )
}
