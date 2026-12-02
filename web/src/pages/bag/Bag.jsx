import React, { useState, useEffect, useContext, useMemo } from 'react'
import { getBag } from '../../api'
import { AccountContext } from '../../context'
import { Link } from 'react-router-dom'

// 背包页(二开新增)。
// 数据来自 /api/bag(后端从 0x1344 ZONE_GET_BAG_ITEM_INFO_BY_PAGE_RSP 解析落库),
// 已按物品大类(BAG_ITEM_TYPE_CONF)分组。物品名/图标来自 BAG_ITEM_CONF。

const TYPE_EMOJI = {
  '咕噜球': '⚪', '材料': '🧱', '贵重': '💎', '持有物': '🎒',
  '魔法': '✨', '技能石': '🪨', '共鸣魔法道具': '🔮', '精灵蛋': '🥚',
  '精灵习性培养': '🌱', '精灵炫彩变化': '🌈', '精灵果实': '🍎',
  '魔法徽章': '🎖️', '精灵奖牌': '🏅', '植物种子': '🌰', '家具': '🪑',
  '精灵照料': '🧴', 'bp副券': '🎫', '抽奖道具': '🎁', '首领信物': '👑',
  '限时货币': '🪙', '道具': '📦',
}

function fmtNum(n) {
  if (n >= 1e6) return (n / 1e6).toFixed(1) + 'M'
  if (n >= 1e4) return (n / 1e4).toFixed(1) + '万'
  return String(n)
}

export default function Bag() {
  const account = useContext(AccountContext)
  const [groups, setGroups] = useState([])
  const [err, setErr] = useState('')
  const [q, setQ] = useState('')
  const [activeType, setActiveType] = useState(null)
  const [sortByNum, setSortByNum] = useState(false)

  useEffect(() => {
    getBag().then((v) => { setGroups(v || []); setErr('') }).catch((e) => setErr(String(e)))
  }, [account])

  const all = useMemo(() => {
    const out = []
    for (const g of groups) {
      for (const it of g.items || []) out.push({ ...it, type: g.type, typeName: g.typeName })
    }
    return out
  }, [groups])

  const shown = useMemo(() => {
    let list = all
    if (activeType !== null) list = list.filter((it) => it.type === activeType)
    if (q.trim()) {
      const kw = q.trim().toLowerCase()
      list = list.filter((it) =>
        (it.name || '').toLowerCase().includes(kw) ||
        String(it.itemId).includes(kw) ||
        (it.typeName || '').includes(kw))
    }
    if (sortByNum) list = [...list].sort((a, b) => b.num - a.num)
    return list
  }, [all, activeType, q, sortByNum])

  const totalItems = all.length
  const totalNum = all.reduce((s, it) => s + (it.num || 0), 0)

  const typeTabs = useMemo(() => {
    return [{ type: null, typeName: '全部', count: totalItems }].concat(
      groups.map((g) => ({ type: g.type, typeName: g.typeName || ('类型' + g.type), count: g.count || (g.items || []).length })),
    )
  }, [groups, totalItems])

  return (
    <div className="bag-page">
      <div className="bag-bar">
        <div className="bag-title">
          背包 <span className="muted">{totalItems} 种 · 共 {fmtNum(totalNum)} 件</span>
        </div>
        <div className="bag-controls">
          <input className="bag-search" placeholder="搜索物品名 / id / 大类" value={q}
            onChange={(e) => setQ(e.target.value)} />
          <label className="bag-sort">
            <input type="checkbox" checked={sortByNum} onChange={(e) => setSortByNum(e.target.checked)} />
            按数量排序
          </label>
        </div>
      </div>

      {err && <div className="bag-err">{err}</div>}

      {totalItems === 0 && !err && (
        <div className="empty">
          还没有背包数据。进游戏打开一次背包(或等自动同步),这里就会出现。
        </div>
      )}

      {totalItems > 0 && (
        <>
          <div className="bag-tabs">
            {typeTabs.map((t) => (
              <button key={String(t.type)}
                className={'bag-tab' + (activeType === t.type ? ' on' : '')}
                onClick={() => setActiveType(t.type)}>
                {TYPE_EMOJI[t.typeName] || '📦'} {t.typeName}
                <span className="bag-tab-count">{t.count}</span>
              </button>
            ))}
          </div>

          <div className="bag-grid">
            {shown.map((it) => (
              <div key={it.gid} className="bag-item" title={
                'gid ' + it.gid + ' · itemId ' + it.itemId +
                (it.level ? ' · Lv.' + it.level : '') +
                (it.stage ? ' · 阶段' + it.stage : '') +
                (it.expireTime ? ' · 到期 ' + new Date(it.expireTime * 1000).toLocaleString() : '')
              }>
                <div className="bag-item-icon">
                  {it.icon ? (
                    <img className="bag-item-img" src={'/img/Item/' + it.icon + '.png'} alt="" draggable={false}
                      onError={(e) => { e.currentTarget.style.display = 'none'; if (e.currentTarget.nextSibling) e.currentTarget.nextSibling.style.display = 'inline' }} />
                  ) : null}
                  <span className="bag-item-emoji" style={it.icon ? { display: 'none' } : undefined}>{TYPE_EMOJI[it.typeName] || '📦'}</span>
                  {it.num > 1 && <span className="bag-item-num">×{fmtNum(it.num)}</span>}
                </div>
                <div className="bag-item-name">{it.name || ('物品#' + it.itemId)}</div>
                {/* 精灵果实:直接显示这枚果实能吸引的精灵 */}
                {it.fruitPets && it.fruitPets.length > 0 ? (
                  <div className="bag-fruit-pets" title={'能吸引: ' + it.fruitPets.join('、')}>
                    {it.fruitPets.slice(0, 2).join(' / ')}{it.fruitPets.length > 2 ? ' 等' + it.fruitPets.length + '种' : ''}
                  </div>
                ) : null}
                {/* 精灵蛋:显示异色/炫彩/孵化状态,点击跳到精灵蛋页 */}
                {it.egg ? (
                  <Link className="bag-egg-link" to={'/eggs?itemId=' + it.itemId}
                    title={'关联精灵蛋: ' + (it.egg.species || '?') + ' 共' + it.egg.count + '个'}>
                    {it.egg.shiny ? <span className="bag-tag shiny">异色</span> : null}
                    {it.egg.colorful ? <span className="bag-tag colorful">炫彩</span> : null}
                    {it.egg.hatching ? <span className="bag-tag hatching">孵化中</span> : null}
                    <span className="bag-egg-go">蛋 Tab ›</span>
                  </Link>
                ) : null}
                <div className="bag-item-type">{it.typeName}</div>
              </div>
            ))}
          </div>
        </>
      )}
    </div>
  )
}
