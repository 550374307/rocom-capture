import React from 'react'

// 采集点库面板(二开新增):查看跑过的所有场景里积累的采集点坐标。
// 与地图上的实时采集点标记互补——这里看的是历史全量,用于踩点与规划跑图路线。

export default function GatherLibPanel({ lib, onClose }) {
  const { stats, scene, setScene, list, groups, loading } = lib
  const scenes = Object.keys(stats.byScene || {}).map(Number).sort((a, b) => a - b)

  return (
    <div className="gather-lib-bg" onClick={onClose}>
      <div className="gather-lib" onClick={(e) => e.stopPropagation()}>
        <div className="gather-lib-head">
          <span>采集点库 <em>{stats.total} 点</em></span>
          <button className="icon-btn" onClick={onClose}>✕</button>
        </div>

        {stats.total === 0 ? (
          <div className="gather-lib-empty">
            还没有采集点数据。<br />
            游戏在线时抓包服务会自动积累；也可以用历史 pcap 回放补：
            <code>rocom-capture -account UID:xxx -pcap xxx.pcap00</code>
          </div>
        ) : (
          <>
            <div className="gather-lib-scenes">
              <button
                className={'gather-scene-btn' + (scene === 0 ? ' on' : '')}
                onClick={() => setScene(0)}
              >全部 <em>{stats.total}</em></button>
              {scenes.map((s) => (
                <button
                  key={s}
                  className={'gather-scene-btn' + (scene === s ? ' on' : '')}
                  onClick={() => setScene(s)}
                >场景 {s} <em>{stats.byScene[s]}</em></button>
              ))}
            </div>

            <div className="gather-lib-body">
              {loading && <div className="muted">加载中…</div>}
              {!loading && groups.length === 0 && <div className="muted">该场景没有采集点记录。</div>}
              {groups.map((g) => (
                <div key={g.name} className="gather-group">
                  <div className="gather-group-head">
                    <span className="gather-group-name">{g.name}</span>
                    <span className="gather-group-count">{g.count} 个点</span>
                    <span className="gather-group-cfg">cfg {g.cfgId}</span>
                  </div>
                  <div className="gather-points">
                    {g.points.map((p, i) => (
                      <span key={i} className="gather-point" title={'世界坐标 (' + p.x + ', ' + p.y + (p.z ? ', ' + p.z : '') + ')'}>
                        <span className="gather-xy">{p.x}, {p.y}</span>
                        {p.sceneResId ? <span className="gather-scene-tag">{p.sceneResId}</span> : null}
                      </span>
                    ))}
                  </div>
                </div>
              ))}
            </div>

            <div className="gather-lib-foot muted">
              坐标是世界坐标；自动采矿脚本用 <code>/api/script/gathers?near=1</code> 按距离排序取最近点。
            </div>
          </>
        )}
      </div>
    </div>
  )
}
