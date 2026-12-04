import React, { useState, useEffect, useContext } from 'react'
import { getBattles, getBattle, getBattleRounds, subscribe } from '../../api'
import { AccountContext } from '../../context'
import { fmtTime } from '../../utils/format'
import { imgURL } from '../../components/icons'

// 战斗记录页(二开)。参照游戏内战报的卡片风格:
//   - 每个回合合并成一张卡片(0x131a 队伍态 + 0x1324 表现态合并)
//   - 我方(蓝) / 敌方(红) 左右分栏,宠物:头像 + 立绘 + 名字等级 + HP条 + 系别 + buff
//   - 技能动作带图标(SkillIcon webp) + 名称 + 伤害 + 克制
//   - 顶部:玩家归属 + 剩余可上场精灵条

const RESTRAINT_CN = {
  '-3': '三抵抗 ×0.99', '-2': '双抵抗 ×0.75', '-1': '被抵抗 ×0.5',
  '1': '克制 ×2', '2': '双克制 ×2', '3': '三克制 ×3',
}
function restraintLabel(r) {
  if (!r) return null
  return RESTRAINT_CN[String(r)] || null
}

function ShinyTag({ pet }) {
  if (!pet) return null
  if (pet.shiny) return <span className="b-tag b-shiny">异色</span>
  if (pet.shield && pet.hpMax) {
    const r = pet.shield / pet.hpMax
    return <span className="b-tag b-normal">×{r.toFixed(1)}</span>
  }
  return null
}

function PetLine({ pet, title }) {
  if (!pet) {
    return (
      <div className="b-pet-empty">
        <div className="b-pet-empty-title">{title}</div>
        <div className="b-muted">未记录</div>
      </div>
    )
  }
  return (
    <div className="b-pet-info">
      <div className="b-pet-info-title">{title}<ShinyTag pet={pet} /></div>
      <div className="b-pet-info-name">{pet.species || '(未知)'} <span className="b-muted">Lv.{pet.level}</span></div>
      <div className="b-pet-attrs">
        <span>性格</span><b>{pet.nature || '—'}</b>
        <span>性别</span><b>{pet.gender || '—'}</b>
        <span>身高</span><b>{pet.heightM ? pet.heightM.toFixed(2) + 'm' : '—'}</b>
        <span>体重</span><b>{pet.weightKg ? pet.weightKg.toFixed(1) + 'kg' : '—'}</b>
        <span>生命</span><b>{pet.hpMax || '—'}</b>
        <span>护盾</span><b>{pet.shield || '—'}</b>
      </div>
    </div>
  )
}

// PetCard 回合内宠物卡(游戏风格)
function PetCard({ p, side }) {
  const hpPct = p.maxHp > 0 ? Math.max(0, Math.min(100, (p.hp / p.maxHp) * 100)) : 0
  const hpClass = hpPct > 50 ? 'ok' : hpPct > 20 ? 'mid' : 'low'
  const buffs = (p.buffs || []).map((b) => (typeof b === 'number' ? { id: b } : b))
  return (
    <div className={'b-pet-card ' + side}>
      <div className="b-pet-main">
        {p.portrait ? (
          <div className="b-pet-face"><img src={p.portrait} alt="" draggable={false} /></div>
        ) : null}
        <div className="b-pet-body">
          <div className="b-pet-head">
            {p.img ? <img className="b-pet-avatar" src={p.img} alt="" draggable={false} /> : null}
            <span className="b-pet-name">{p.species || '宠#' + p.petId}</span>
            {p.gender ? <span className="b-pet-gender">{p.gender}</span> : null}
            <span className="b-pet-lv">Lv.{p.level || '?'}</span>
          </div>
          <div className="b-pet-hp">
            <div className="b-hp-bar"><div className={'b-hp-fill ' + hpClass} style={{ width: hpPct + '%' }} /></div>
            <span className="b-hp-num">{p.hp || 0}/{p.maxHp || 0}</span>
          </div>
          <div className="b-pet-tags">
            {(p.types || []).map((t, i) => <span key={i} className="b-type">{t}</span>)}
            {buffs.slice(0, 4).map((b, i) => (
              <span key={i} className={'b-buff ' + (b.type === 2 ? 'neg' : b.type === 3 ? 'sp' : 'pos')} title={b.name || ('buff ' + b.id)}>
                {b.icon ? <img src={b.icon} alt="" draggable={false} /> : null}
                {b.name || (b.icon ? null : '?')}
              </span>
            ))}
            {buffs.length > 4 && <span className="b-buff more">+{buffs.length - 4}</span>}
          </div>
        </div>
      </div>
    </div>
  )
}

// ActionRow 技能动作行(带图标)
function ActionRow({ a, pets }) {
  // 动作里的 id 可能不在本回合 pets 里(如敌方 401 已倒下、动作仍指向 402),
  // 回退:先找 pets 同侧宠物,再退回「敌方/我方」泛称。
  const nameOf = (id) => {
    const p = (pets || []).find((x) => x.petId === id)
    if (p && p.species) return p.species
    // 敌方(>=400 或 isEnemy)且本回合只有一个敌方单位时,用它的名字
    const enemyPets = (pets || []).filter((x) => x.isEnemy || x.petId >= 400)
    // 注：原来写的是 (id >= 400 || id >= 300)，前者被后者完全吸收，是死条件。
    if (id >= 300 && enemyPets.length >= 1) {
      const e = enemyPets[0]
      if (e.species) return e.species
    }
    const minePets = (pets || []).filter((x) => !x.isEnemy && x.petId < 400)
    if (id < 400 && minePets.length >= 1 && minePets[0].species) return minePets[0].species
    return p && p.species ? p.species : '宠' + id
  }
  if (a.type === 'skillCast') {
    return (
      <div className="b-action b-action-skill">
        {a.skillIcon ? <img className="b-skill-icon" src={a.skillIcon} alt="" draggable={false} /> : <span className="b-skill-icon b-skill-noicon">?</span>}
        <span className="b-action-text">
          <b>{nameOf(a.caster)}</b> 使用 <b className="b-skill-name">{a.skillName || ('技能#' + (a.skillId || ''))}</b>
          {a.skillType ? <span className="b-skill-type">{a.skillType}</span> : null}
        </span>
        {a.skillDesc ? <span className="b-skill-desc">{a.skillDesc}</span> : null}
      </div>
    )
  }
  if (a.type === 'damageInfo') {
    const rl = restraintLabel(a.restraint)
    return (
      <div className={'b-action b-action-dmg' + (rl && a.restraint > 0 ? ' crit' : '')}>
        <span className="b-action-text">
          <b>{nameOf(a.target)}</b> 受到 <b className="b-dmg-num">-{a.amount || 0}</b> 伤害
          {a.crit ? <span className="b-tag b-crit">暴击</span> : null}
          {rl ? <span className="b-tag b-restraint">{rl}</span> : null}
          {a.hpResult !== undefined ? <span className="b-muted"> → HP {a.hpResult}</span> : null}
        </span>
      </div>
    )
  }
  const labels = {
    buffChange: () => { const bn = a.buffName || (a.buffIcon ? '' : '状态'); return <>{a.buffIcon ? <img className='b-buff-ico' src={a.buffIcon} alt='' draggable={false} /> : null}<b>{nameOf(a.target)}</b> 获得 {bn || ''}{a.buffType === 2 ? '（负面）' : ''}</> },
    deadInfo: () => <><b>{nameOf(a.target)}</b> 倒下</>,
    healInfo: () => <><b>{nameOf(a.target)}</b> 回复生命</>,
    changePet: () => <>换宠 → <b>{nameOf(a.target)}</b></>,
  }
  const fn = labels[a.type]
  if (!fn) return null
  return <div className={'b-action b-action-' + a.type}><span className="b-action-text">{fn()}</span></div>
}

// RoundCard 单回合卡片(合并后)
function RoundCard({ r }) {
  const dec = r.decoded || {}
  const allPets = dec.pets || []
  const mine = allPets.filter((p) => !p.isEnemy && p.petId < 400)
  const enemy = allPets.filter((p) => p.isEnemy || p.petId >= 400)
  // 先把 skillCast 与 damageInfo 配对(同 group)
  const acts = dec.actions || []
  const byGroup = {}
  acts.forEach((a) => {
    const g = a.group || 0
    if (!byGroup[g]) byGroup[g] = []
    byGroup[g].push(a)
  })
  const groups = Object.keys(byGroup).sort((x, y) => Number(x) - Number(y)).map((g) => byGroup[g])
  return (
    <div className="b-round">
      <div className="b-round-head">
        <span className="b-round-no">R{dec.round ?? r.round}</span>
        {dec.state ? <span className="b-round-state">{dec.state.replace('BATTLE_STATE_', '')}</span> : null}
        {dec.finished ? <span className="b-tag b-done">战斗结束</span> : null}
        <span className="b-round-size">{Math.round((r.rawLen || 0) / 1024)}KB</span>
      </div>
      <div className="b-round-body">
        <div className="b-side b-side-mine">
          <div className="b-side-title">我方</div>
          {mine.length ? mine.map((p) => <PetCard key={p.petId} p={p} side="mine" />) : <div className="b-muted b-side-empty">—</div>}
        </div>
        <div className="b-side b-side-enemy">
          <div className="b-side-title">敌方</div>
          {enemy.length ? enemy.map((p) => <PetCard key={p.petId} p={p} side="enemy" />) : <div className="b-muted b-side-empty">—</div>}
        </div>
      </div>
      {groups.length > 0 && (
        <div className="b-actions">
          {groups.map((g, i) => (
            <div key={i} className="b-action-group">
              {g.map((a, j) => <ActionRow key={j} a={a} pets={allPets} />)}
            </div>
          ))}
        </div>
      )}
    </div>
  )
}

export default function Battles() {
  const account = useContext(AccountContext)
  const [list, setList] = useState([])
  const [onlyChess, setOnlyChess] = useState(false)
  const [detail, setDetail] = useState(null)
  const [rounds, setRounds] = useState([])
  const [err, setErr] = useState('')

  const load = () => {
    getBattles({ limit: 200, chess: onlyChess ? 1 : undefined })
      .then((v) => { setList(v || []); setErr('') })
      .catch((e) => setErr(String(e)))
  }
  useEffect(load, [account, onlyChess])
  // 战斗回合高频推送（每回合 enter/reveal/end 各一条），必须防抖 + 清理：
  // 早前每条消息都新建一个 300ms 定时器且从不清理，
  // N 条消息 = N 个并发 load()，组件卸载后还会对已卸载组件 setState。
  useEffect(() => {
    let timer = null
    let alive = true
    const unsub = subscribe((msg) => {
      if (msg.type !== 'battle') return
      clearTimeout(timer)
      timer = setTimeout(() => { if (alive) load() }, 300)
    })
    return () => { alive = false; clearTimeout(timer); unsub() }
  }, [account, onlyChess]) // eslint-disable-line react-hooks/exhaustive-deps

  const openDetail = (id) => {
    getBattle(id).then(setDetail).catch((e) => setErr(String(e)))
    getBattleRounds(id).then((v) => setRounds(v || [])).catch(() => setRounds([]))
  }

  const team = (detail && detail.battle && detail.battle.team) || []
  const owner = (detail && detail.battle && detail.battle.owner) || ''

  return (
    <div className="battles-page">
      <div className="battles-bar">
        <div className="battles-title">战斗记录 <span className="b-sub">{list.length} 场</span></div>
        <label className="b-check">
          <input type="checkbox" checked={onlyChess} onChange={(e) => setOnlyChess(e.target.checked)} />
          只看龙骑士
        </label>
      </div>

      {err && <div className="b-err">{err}</div>}
      {list.length === 0 && <div className="b-empty">还没有战斗记录。进入一场战斗后会自动出现。</div>}

      <div className="b-list">
        {list.map((b) => (
          <button key={b.id} className="b-item" onClick={() => openDetail(b.id)}>
            <div className="b-item-head">
              <span className="b-item-time">{fmtTime(b.startTime)}</span>
              {b.chess ? <span className="b-tag b-chess">龙骑士</span> : null}
              {b.battleMode ? <span className="b-tag b-mode">mode {b.battleMode}</span> : null}
              {b.reveal ? <span className="b-tag b-done">已现身</span> : null}
            </div>
            <div className="b-item-name">
              {b.enemy ? <><b>{b.enemy.species || '?'}</b><span className="b-sub"> Lv.{b.enemy.level}</span><ShinyTag pet={b.enemy} /></> : <span className="b-sub">(无敌方信息)</span>}
            </div>
            <div className="b-item-foot">{b.endTime ? '已结束' : '进行中'} · cfg {b.battleCfgId || '-'} · {Math.round((b.rawLen || 0) / 1024)}KB</div>
          </button>
        ))}
      </div>

      {detail && (
        <div className="b-modal-bg" onClick={() => setDetail(null)}>
          <div className="b-modal" onClick={(e) => e.stopPropagation()}>
            <div className="b-modal-head">
              <span className="b-modal-title">战斗 #{detail.battle.id} · {fmtTime(detail.battle.startTime)}</span>
              <button className="b-close" onClick={() => setDetail(null)}>✕</button>
            </div>
            <div className="b-modal-scroll">
              <div className="b-players">
                <div className="b-player mine"><span className="b-dot" /><span className="b-player-name">{owner || '我方'}</span></div>
                <div className="b-vs">VS</div>
                <div className="b-player enemy"><span className="b-dot" /><span className="b-player-name">{detail.battle.enemy ? detail.battle.enemy.species + ' Lv.' + detail.battle.enemy.level : '敌方'}</span></div>
              </div>

              {team.length > 0 && (
                <div className="b-bench">
                  <span className="b-bench-label">剩余可上场</span>
                  {team.map((t, i) => (
                    <div key={i} className="b-bench-slot" title={t.species + ' Lv.' + t.level + ' HP ' + (t.curHp || t.hp) + '/' + t.hp}>
                      <img src={imgURL('HeadIcon/' + t.baseConfId + '.webp')} alt="" draggable={false} onError={(e) => { e.target.style.opacity = 0.35 }} />
                    </div>
                  ))}
                </div>
              )}

              <div className="b-info-pair">
                <PetLine pet={detail.battle.enemy} title="进场时" />
                <PetLine pet={detail.battle.reveal} title="护盾破后" />
              </div>

              <div className="b-rounds-title">逐回合战报 <span className="b-sub">{rounds.length} 回合</span></div>
              {rounds.length === 0 ? (
                <div className="b-empty">没有回合数据（仅新版记录）。</div>
              ) : rounds.map((r) => <RoundCard key={r.id} r={r} />)}
            </div>
          </div>
        </div>
      )}
    </div>
  )
}
