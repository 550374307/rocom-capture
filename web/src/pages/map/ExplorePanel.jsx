import React from 'react'

// 地名探索进度面板(二开新增):点地图上的「探索进度」按钮弹出,
// 列出每个地名的三类统计(眠枭之星/露天对战/智慧树苗)。
// 数据来自 /api/worldmap,后端从传送通知 0x015c 解析。

const TYPE_ICON = {
  '眠枭之星': '🌟',
  '露天对战': '⚔️',
  '智慧树苗': '🌱',
}

export default function ExplorePanel({ world, onClose }) {
  const { list } = world
  return (
    <div className="explore-panel-bg" onClick={onClose}
      onWheel={(e) => {
        // 遮罩是全屏的：滚轮落在面板外时不要让页面跟着滚。
        // 面板内部（.explore-panel-body）自己有 overflow:auto，保持可滚。
        const body = e.currentTarget.querySelector('.explore-panel-body')
        if (!body || !body.contains(e.target)) e.preventDefault()
      }}>
      <div className="explore-panel" onClick={(e) => e.stopPropagation()}>
        <div className="explore-panel-head">
          <span>地名探索进度</span>
          <button className="icon-btn" onClick={onClose}>✕</button>
        </div>
        <div className="explore-panel-body">
          {list.length === 0 ? (
            <div className="muted">暂无数据。传送一次后这里会显示各地名的收集进度。</div>
          ) : (
            list.map((c) => (
              <div key={c.camp} className="explore-row">
                <div className="explore-row-name">{c.name || ('营地 ' + c.camp)}</div>
                <div className="explore-row-items">
                  {c.items.map((it) => (
                    <div key={it.type} className="explore-item">
                      <span className="explore-item-icon">{TYPE_ICON[it.type] || '·'}</span>
                      <span>{it.type}</span>
                      <span className={'explore-item-num' + (it.got >= it.total && it.total > 0 ? ' done' : '')}>
                        {it.got}/{it.total}
                      </span>
                    </div>
                  ))}
                </div>
              </div>
            ))
          )}
        </div>
      </div>
    </div>
  )
}
