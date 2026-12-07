import React, { useState, useEffect, useContext } from 'react'
import { subscribe } from '../api'
import { AccountContext } from '../context'

// 大世界联机(二开)。
//
// 数据来源: GET /api/online —— 后端从 AOI 实体消息里解析同世界其他玩家
// (ActorInfo.avatar), 这些数据是服务器为了让本机画出对方角色/丢球/捕捉动画而下发的。
//
// 页面内容: 同世界玩家列表(含牵手关系) + 他丢出的精灵(血脉/性格/奖牌) + 捕捉记录。

const REL_STATUS = { 1: '等待同行', 2: '牵手同行', 3: '暂停' }

// 六维维度名(性格 +10%/-10%)
const DIM = { 1: '生命', 2: '物攻', 3: '魔攻', 4: '物防', 5: '魔防', 6: '速度' }

function PetCard({ p }) {
  return (
    <div className='ol-pet'>
      <div className='ol-pet-head'>
        <b>{p.species || p.name || ('精灵#' + (p.npcId || ''))}</b>
        {p.level ? <span className='ol-lv'>Lv.{p.level}</span> : null}
        {p.polluted ? <span className='ol-tag bad'>污染</span> : null}
        {p.shiny ? <span className='ol-tag gold'>异色</span> : null}
        {p.glass ? <span className='ol-tag purple'>{p.glass}</span> : null}
      </div>
      {p.blood ? (
        <div className='ol-row'>
          <span className='ol-key'>血脉</span>
          <span className={'ol-tag ' + (p.blood === '奇异' ? 'gold' : p.blood === '污染' ? 'bad' : 'blue')}>{p.blood}</span>
          {(p.bloodSkills || []).map((s) => (
            <span key={s.id} className='ol-skill' title={s.name}>
              {s.icon ? <img src={'/img/skill/' + s.icon + '.webp'} alt='' /> : null}
              {s.name}
            </span>
          ))}
        </div>
      ) : null}
      {(p.nature || p.naturePos || p.natureNeg) ? (
        <div className='ol-row'>
          <span className='ol-key'>性格</span>
          <span className='ol-val'>{p.nature || '-'}</span>
          {p.naturePos ? <span className='ol-tag good'>+{DIM[p.naturePos] || p.naturePos}</span> : null}
          {p.natureNeg ? <span className='ol-tag warn'>-{DIM[p.natureNeg] || p.natureNeg}</span> : null}
        </div>
      ) : null}
      {(p.medals || []).length ? (
        <div className='ol-row'>
          <span className='ol-key'>奖牌</span>
          {p.medals.map((m) => (
            <span key={m.id} className='ol-medal' title={m.name}>
              {m.icon ? <img src={m.icon} alt='' /> : null}{m.name}
            </span>
          ))}
        </div>
      ) : null}
    </div>
  )
}

function PlayerCard({ p }) {
  return (
    <div className={'ol-player' + (p.together ? ' together' : '')}>
      <div className='ol-player-head'>
        <span className='ol-name'>{p.name || ('玩家 ' + p.uin)}</span>
        {p.level ? <span className='ol-lv'>Lv.{p.level}</span> : null}
        {p.together ? <span className='ol-tag gold'>🤝 {p.relName || REL_STATUS[p.relStatus]}</span> : null}
        {p.inBattle ? <span className='ol-tag bad'>战斗中</span> : null}
      </div>
      <div className='ol-pos'>
        ({p.x}, {p.y}{p.z ? ', ' + p.z : ''})
        {p.scenePets ? ' · 身边 ' + p.scenePets + ' 只场景宠' : ''}
      </div>
      {(p.throwedPets || []).length ? (
        <>
          <div className='ol-section'>他丢出的精灵</div>
          <div className='ol-pets'>
            {p.throwedPets.map((t, i) => <PetCard key={i} p={t} />)}
          </div>
        </>
      ) : null}
      {(p.catches || []).length ? (
        <>
        <div className='ol-section'>捕捉记录</div>
        <div className='ol-catches'>
          {p.catches.map((c, i) => (
            <span key={i} className='ol-catch'>
              {c.petName ? <b>{c.petName}</b> : '(未知精灵)'}
              {c.isTogether ? <span className='ol-tag gold'>同游</span> : null}
            </span>
          ))}
        </div>
        </>
      ) : null}
    </div>
  )
}

export default function Online() {
  const account = useContext(AccountContext)
  const [data, setData] = useState({ players: [], count: 0 })
  const [err, setErr] = useState('')

  const load = () => {
    const q = account ? '?account=' + encodeURIComponent(account) : ''
    fetch('/api/online' + q)
      .then((r) => r.json())
      .then((v) => { setData(v || { players: [], count: 0 }); setErr('') })
      .catch((e) => setErr(String(e)))
  }

  useEffect(() => { load() }, [account])
  useEffect(() => subscribe((msg) => {
    if (msg.type === 'position' || msg.type === 'wildpets') return
    setTimeout(load, 600)
  }), [account])

  const players = data.players || []
  const together = players.filter((p) => p.together)

  return (
    <div className='online-page'>
      <div className='online-bar'>
        <div className='online-title'>
          大世界联机 <span className='ol-sub'>{data.count || 0} 位玩家</span>
        </div>
        <button className='ol-refresh' onClick={load}>刷新</button>
      </div>

      {err && <div className='ol-err'>{err}</div>}

      {together.length > 0 && (
        <div className='ol-banner'>
          🤝 正在同行: {together.map((p) => p.name || p.uin).join('、')}
        </div>
      )}

      {players.length === 0 ? (
        <div className='ol-empty'>
          当前场景没有其他玩家。<br />
          进入好友世界、或有人靠近你时，这里会显示他们的状态。
        </div>
      ) : (
        <div className='ol-list'>
          {players.map((p, i) => <PlayerCard key={p.uin || p.name || i} p={p} />)}
        </div>
      )}

      <div className='ol-foot'>
        数据来自服务器下发到你客户端的实体消息（渲染对方角色所需），
        包含位置、等级、丢出的精灵与捕捉记录。
      </div>
    </div>
  )
}
