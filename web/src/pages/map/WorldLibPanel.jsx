import React, { useEffect, useMemo, useState } from 'react'

// 世界点位库面板（二开）。
//
// 参考 biligame nrc wiki 地图的图层面板：8 大类分组、每组可展开、
// 显示「类型 × 数量」、支持收集状态（已收集半透明）。
//
// 8 大类（按 wiki）：
//   传送和功能 / 首领战 / 特殊玩法 / 奖励资源 /
//   商店 / 精灵生态 / 采集物 / 对战NPC
//
// 收集状态来源：
//   - 采集物/奖励：petSync 里 bag 已有的物品 → 已采集
//   - 精灵：已捕捉（pets 列表里有该 species）
//   - 对战NPC：已战斗（本地记录）
//   - 其余：暂无判定，保持正常显示

const GROUP_ICON = {
  '传送和功能': '\u2726',
  '首领战': '\u2694',
  '特殊玩法': '\u25c8',
  '奖励资源': '\u25c9',
  '商店': '\u25a4',
  '精灵生态': '\u25d5',
  '采集物': '\u26cf',
  '对战NPC': '\u2691',
}

export default function WorldLibPanel({ groups: groupList, enabled, onToggleGroup,
  collected, onToggleCollectMode, src, setSrc, cacheInfo, mineCount }) {
  const [open, setOpen] = useState(() => new Set(['采集物', '奖励资源']))
  const [mode, setMode] = useState('type')   // 'type' 按类型 | 'region' 按区域
  const [filter, setFilter] = useState('')
  const groups = groupList || []

  const toggle = (name) => {
    setOpen((prev) => {
      const s = new Set(prev)
      if (s.has(name)) s.delete(name); else s.add(name)
      return s
    })
  }

  const total = useMemo(() => groups.reduce((a, g) => a + (g.points || 0), 0), [groups])
  const enabledCnt = useMemo(
    () => groups.filter((g) => enabled.has(g.name)).reduce((a, g) => a + (g.points || 0), 0),
    [groups, enabled]
  )

  return (
    <div className="wlib">
      <div className="wlib-head">
        {/* 数据源切换：静态库（全量点位） / 我的数据（抓包得到的） */}
        <div className="map-src-tabs">
          <button className={'map-src-tab' + (src === 'static' ? ' on' : '')}
            onClick={() => setSrc('static')}>
            静态地图<span className="n">{total}</span>
          </button>
          <button className={'map-src-tab' + (src === 'mine' ? ' on' : '')}
            onClick={() => setSrc('mine')}>
            我的数据<span className="n">{mineCount || 0}</span>
          </button>
        </div>
        <div className="wlib-title">
          <b>点位图层</b>
          <span className="wlib-stat">
            {enabledCnt > 0 ? `${enabledCnt} / ${total}` : `共 ${total}`}
          </span>
        </div>
        <div className="wlib-search">
          <input placeholder="筛选类型，如「黑晶琉璃」「宝箱」"
            value={filter} onChange={(e) => setFilter(e.target.value)} />
        </div>
        <div className="wlib-actions">
          <button className="wlib-mini" onClick={() => {
            const all = new Set(groups.map((g) => g.name))
            const anyOff = groups.some((g) => !enabled.has(g.name))
            groups.forEach((g) => {
              if (anyOff ? !enabled.has(g.name) : enabled.has(g.name)) onToggleGroup(g.name)
            })
          }}>{groups.some((g) => !enabled.has(g.name)) ? '全部显示' : '清空选择'}</button>
          <button className={'wlib-mini' + (collected ? ' on' : '')}
            onClick={onToggleCollectMode}
            title="已收集/已采集的点半透明压暗">收集模式</button>
        </div>
        <div className="wlib-actions">
          <button className={'wlib-mini' + (mode === 'type' ? ' on' : '')}
            onClick={() => setMode('type')}>按类型</button>
          <button className={'wlib-mini' + (mode === 'region' ? ' on' : '')}
            onClick={() => setMode('region')}>按区域</button>
        </div>
        {cacheInfo && (
          <div className="wlib-cache">
            <span className={'dot' + (cacheInfo.stale ? ' stale' : '')} />
            {cacheInfo.from === 'cache'
              ? (cacheInfo.stale ? '缓存已过期，正在更新' : '来自本地缓存')
              : '已从服务器更新'}
          </div>
        )}
      </div>

      <div className="wlib-list">
        {src === 'mine' && (
          <div className="wlib-empty" style={{ padding: '14px 12px', lineHeight: 1.7 }}>
            显示抓包得到的采集点与野怪。<br />
            只包含你实际走过的区域，边跑边积累。
          </div>
        )}
        {src === 'static' && groups.map((g) => {
          const isOpen = open.has(g.name)
          const on = enabled.has(g.name)
          return (
            <div className={'wlib-group' + (isOpen ? ' open' : '') + (on ? ' on' : '')} key={g.name}>
              <div className="wlib-group-head">
                <input type="checkbox" checked={on}
                  onChange={() => onToggleGroup(g.name)}
                  onClick={(e) => e.stopPropagation()} />
                <span className="wlib-ico">{GROUP_ICON[g.name] || '\u25cf'}</span>
                <span className="wlib-name" onClick={() => toggle(g.name)}>{g.name}</span>
                <span className="wlib-cnt">{g.points}</span>
                <span className="wlib-chev" onClick={() => toggle(g.name)}>\u25be</span>
              </div>
              {isOpen && (
                <div className="wlib-sub">
                  <GroupTypes name={g.name} filter={filter} collected={collected} mode={mode} />
                </div>
              )}
            </div>
          )
        })}
      </div>
    </div>
  )
}

// 展开时懒加载该组的明细：按子区域(region)二级分组
function GroupTypes({ name, filter, collected, mode }) {
  const [types, setTypes] = useState(null)
  const [byRegion, setByRegion] = useState(false)
  useEffect(() => {
    let alive = true
    fetch('/api/world/points?group=' + encodeURIComponent(name))
      .then((r) => r.json())
      .then((v) => {
        if (!alive || !v.points) return
        const m = new Map()
        const rmap = new Map()
        for (const p of v.points) {
          const k = p.n || '(未命名)'
          const cur = m.get(k) || { n: k, t: p.t, cnt: 0 }
          cur.cnt++
          m.set(k, cur)
          // 按子区域聚合
          const rg = p.r || '(未知区域)'
          const rc = rmap.get(rg) || { n: rg, cnt: 0 }
          rc.cnt++
          rmap.set(rg, rc)
        }
        setTypes(Array.from(m.values()).sort((a, b) => b.cnt - a.cnt))
        setByRegion(Array.from(rmap.values()).sort((a, b) => b.cnt - a.cnt))
      })
      .catch(() => {})
    return () => { alive = false }
  }, [name])

  if (!types) return <div className="wlib-loading">载入…</div>

  const useRegion = mode === 'region'
  const src = useRegion ? (byRegion || []) : types
  const list = filter ? src.filter((t) => t.n.includes(filter)) : src
  if (!list.length) return <div className="wlib-empty">无匹配</div>

  return (
    <div className="wlib-types">
      {list.slice(0, useRegion ? 40 : 60).map((t) => (
        <div className="wlib-type" key={t.n} title={`${t.n} · ${t.cnt} 个点位`}>
          <span className="wlib-type-name">{t.n}</span>
          <span className="wlib-type-cnt">{t.cnt}</span>
        </div>
      ))}
      {list.length > (useRegion ? 40 : 60) && (
        <div className="wlib-more">还有 {list.length - (useRegion ? 40 : 60)} 个…</div>
      )}
    </div>
  )
}
