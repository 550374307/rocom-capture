import React, { useState } from 'react'

// 跑图路线面板(二开新增):列出已存路线,支持新建/编辑/分享/导入/删除。
// 参照 aismile roco-tools 的 map-tracker 交互,但数据落在我们自己的库里。

export default function RoutePanel({ routes, account, onClose }) {
  const [importCode, setImportCode] = useState('')
  const [msg, setMsg] = useState('')
  const [name, setName] = useState('')

  if (!account) {
    return (
      <div className="route-panel">
        <div className="route-head"><span>跑图路线</span><button onClick={onClose}>✕</button></div>
        <div className="route-empty">先选择一个账号。</div>
      </div>
    )
  }

  const startDraw = () => {
    routes.setEditing(true)
    routes.clear()
    routes.setOpen(false)
  }

  const doSave = () => {
    routes.save(name).then((v) => {
      if (v) { setName(''); setMsg('已保存:' + (v.name || '')); setTimeout(() => setMsg(''), 2000) }
    })
  }

  const doImport = () => {
    if (!importCode.trim()) return
    routes.importCode(importCode.trim()).then((v) => {
      if (v && v.id) { setMsg('已导入:' + v.name); setImportCode('') }
      else setMsg('导入失败')
      setTimeout(() => setMsg(''), 2500)
    })
  }

  return (
    <div className="route-panel">
      <div className="route-head">
        <span>跑图路线 <em>{routes.list.length}</em></span>
        <button onClick={onClose}>✕</button>
      </div>

      <div className="route-actions">
        <button className="route-btn primary" onClick={startDraw}>✏️ 画新路线</button>
      </div>

      {msg && <div className="route-msg">{msg}</div>}

      <div className="route-list">
        {routes.list.length === 0 && <div className="route-empty">还没有路线。点「画新路线」后在地图上按顺序点几个点。</div>}
        {routes.list.map((r) => (
          <div key={r.id} className={'route-item' + (routes.activeId === r.id ? ' active' : '')}>
            <div className="route-item-main" onClick={() => routes.setActiveId(routes.activeId === r.id ? null : r.id)}>
              <b>{r.name}</b>
              <span className="route-meta">{r.pointCount} 点 · 场景 {r.sceneResId || '?'}</span>
              {r.shareCode ? <span className="route-code">{r.shareCode}</span> : null}
            </div>
            <div className="route-item-btns">
              <button title="分享" onClick={() => {
                routes.share(r.id, !r.shareCode).then((v) => {
                  if (v && v.shareCode) { setMsg('分享码:' + v.shareCode); setTimeout(() => setMsg(''), 4000) }
                })
              }}>{r.shareCode ? '🔗' : '分享'}</button>
              <button title="删除" onClick={() => { if (window.confirm('删除路线「' + r.name + '」?')) routes.remove(r.id) }}>🗑</button>
            </div>
          </div>
        ))}
      </div>

      <div className="route-import">
        <input value={importCode} onChange={(e) => setImportCode(e.target.value)} placeholder="输入分享码导入" />
        <button onClick={doImport}>导入</button>
      </div>
    </div>
  )
}

// RouteDrawBar 是编辑态浮在底部的操作条。
export function RouteDrawBar({ routes }) {
  const [name, setName] = useState('')
  if (!routes.editing) return null
  return (
    <div className="route-drawbar">
      <span className="route-drawbar-tip">
        点地图按顺序落点 · 已落 <b>{routes.points.length}</b> 个
      </span>
      <input value={name} onChange={(e) => setName(e.target.value)} placeholder="路线名(可空)" />
      <button onClick={() => routes.undo()} disabled={routes.points.length === 0}>撤销</button>
      <button onClick={() => routes.clear()} disabled={routes.points.length === 0}>清空</button>
      <button className="primary" onClick={() => routes.save(name)} disabled={routes.points.length === 0}>保存</button>
      <button onClick={() => { routes.setEditing(false); routes.clear() }}>取消</button>
    </div>
  )
}
