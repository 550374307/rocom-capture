import React, { useState, useEffect } from 'react'

// 性格对照表（二开）。

// 每种性格固定 +10% 一维 / -10% 另一维，与个体无关。玩家记不住，单开一页集中查。
// 数据来自 GET /api/natures（服务端从 NATURE_CONF 的 79-84 编码映射而来，
// 已用 800 只宠物实测反推校验，详见 docs/NATURE_ONLINE.md）。

// 六维键名 -> 中文（顺序即游戏内六维顺序）
const DIMS = [
  ['hp', '生命'],
  ['attack', '物攻'],
  ['spAttack', '魔攻'],
  ['defense', '物防'],
  ['spDefense', '魔防'],
  ['speed', '速度'],
]

export default function Natures() {
  const [rows, setRows] = useState([])
  const [err, setErr] = useState('')
  const [q, setQ] = useState('')
  const [dim, setDim] = useState('')  // 按 +10% 维度筛选

  useEffect(() => {
    fetch('/api/natures')
      .then((r) => r.json())
      .then((d) => setRows(d?.natures || []))
      .catch((e) => setErr(String(e)))
  }, [])

  const shown = rows.filter((n) => {
    if (q && !n.name.includes(q)) return false
    if (dim && (n.pos || '') !== dim) return false
    return true
  })

  return (
    <div className='nat-page'>
      <div className='nat-head'>
        <div className='nat-title'>
          性格对照 <span className='nat-sub'>{rows.length} 种 · 每种 +10% 一维 / -10% 一维</span>
        </div>
        <input className='nat-search' placeholder='搜索性格…' value={q}
          onChange={(e) => setQ(e.target.value.trim())} />
      </div>

      {err && <div className='nat-err'>{err}</div>}

      <div className='nat-filter'>
        <button className={'nat-chip' + (dim === '' ? ' on' : '')} onClick={() => setDim('')}>全部</button>
        {DIMS.map(([k, cn]) => (
          <button key={k} className={'nat-chip' + (dim === k ? ' on' : '')}
            onClick={() => setDim(dim === k ? '' : k)}>+{cn}</button>
        ))}
      </div>

      <div className='nat-grid'>
        {shown.map((n) => (
          <div key={n.id} className='nat-card'>
            <div className='nat-name'>{n.name}</div>
            <div className='nat-eff'>
              <span className='up' title={'+10% ' + (n.posName || '')}>▲ {n.posName || '—'}</span>
              <span className='down' title={'-10% ' + (n.negName || '')}>▼ {n.negName || '—'}</span>
            </div>
          </div>
        ))}
      </div>

      {shown.length === 0 && <div className='nat-empty'>没有匹配的性格</div>}

      <div className='nat-foot'>
        性格加成是固定的，与个体无关。六维顺序：生命 / 物攻 / 魔攻 / 物防 / 魔防 / 速度。
      </div>
    </div>
  )
}
