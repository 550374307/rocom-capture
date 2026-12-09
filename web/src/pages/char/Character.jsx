import React, { useContext, useEffect, useState } from 'react'
import { getAccounts, getPlayerState, getThrows, getReports, getEvents, cleanThrows } from '../../api'
import { AccountContext, AccountSwitchContext } from '../../context'

// 角色页(二开新增)。
//
// 抓包机是常驻进程,角色状态早被 pipeline 一直在维护;这个页面只做一件事——
// 把 /api/script/player_state 的快照摆出来。**页面自己不做任何判定**:在不在线、
// 在大世界还是在背包、步行还是飞行,全部由服务端从协议包推出来。于是人看到的和
// 脚本调接口拿到的是同一份数据,不会出现「页面说在大世界、脚本说在背包」两套口径。
//
// 刷新:2s 轮询。状态本身是「包到达」驱动的,刷得比 2s 更快只是让数字抖得更欢;
// 标签页切到后台时跳过这一轮,回到前台下一轮立刻补上。

// 轮询间隔(ms): 默认 500ms(状态本身是包到达驱动, 快一点更跟手), 可在页面上调, 存 localStorage。
const POLL_KEY = 'char.pollMs'
const POLL_DEFAULT = 500
const POLL_OPTIONS = [200, 500, 1000, 2000, 5000]
const loadPoll = () => {
  try {
    const v = Number(localStorage.getItem(POLL_KEY))
    return Number.isFinite(v) && v >= 100 ? v : POLL_DEFAULT
  } catch { return POLL_DEFAULT }
}

// 移动模式:服务端给的是协议枚举名(moveModeName,见 api_script_player_state.go),
// 这里只做翻译,不重新推导。表里没有的名字(协议新增枚举)原样显示,不假装认识。
const MOVE_CN = {
  STATIC: '静止',
  MOVE: '步行',
  SPURT: '冲刺',
  FLY_UP: '飞行·上升',
  FLY_DOWN: '飞行·下降',
  FLY_GLIDING: '飞行·滑翔',
  FLY_STATIC: '飞行·悬停',
  SWIM: '游泳',
  CLIMB: '攀爬',
}

// 界面状态(服务端 api_script_state.go 的定义)。
const UI_CN = { world: '大世界', map: '地图', bag: '背包', pet_team: '精灵编队', menu: '主菜单', unknown: '未知' }

// 上一次成功拿到的快照:切回本页时先拿它铺一屏,不必空等一轮网络。
let lastStates = {}
let lastAt = 0

// num 取数并格式化;字段缺失(omitempty)或快照全零时给破折号,不把 0 当成真实读数。
const num = (x, digits) => (typeof x === 'number' && isFinite(x) ? x.toFixed(digits) : '—')

// fmtAgo 把「多久以前」写成短串。<=0 表示这个信号从未出现过(服务刚起 / 客户端没连)。
function fmtAgo(ms) {
  if (!ms || ms <= 0) return '—'
  if (ms < 1000) return ms + 'ms'
  if (ms < 60000) return (ms / 1000).toFixed(1) + 's'
  return Math.round(ms / 60000) + 'min'
}

const pct = (r) => (typeof r === 'number' && isFinite(r) ? (r * 100).toFixed(1) + '%' : '—')

// Dot 在线小圆点。on 取服务端判定的 online(位置包新鲜 或 心跳新鲜),不是前端猜的。
function Dot({ on }) {
  return <span className={'char-dot' + (on ? ' on' : '')} aria-hidden="true" />
}

// KV 一行「标签 + 值」。hint 落到 title(悬停看解释),不占版面。
function KV({ k, v, hint }) {
  return (
    <div className="char-kv" title={hint || undefined}>
      <span className="char-k">{k}</span>
      <span className="char-v">{v}</span>
    </div>
  )
}

// Card 一块分组卡片;extra 是标题右侧的灰字补充。
function Card({ title, extra, action, children }) {
  return (
    <section className="char-card">
      <div className="char-card-t">
        <span className="char-card-h">{title}</span>
        {extra ? <span className="char-card-x">{extra}</span> : null}
        {action ? <span className="char-card-a">{action}</span> : null}
      </div>
      <div className="char-card-b">{children}</div>
    </section>
  )
}

// Tag 状态小标签;kind: '' 普通 / on 活动 / ok 正常 / warn 注意 / bad 危险。
function Tag({ on, kind, children }) {
  return <span className={'char-tag' + (on ? '' : ' off') + (kind ? ' ' + kind : '')}>{children}</span>
}

// CharDetail 单个账号的状态面板。所有字段都来自 player_state,不在这边二次判断。
function CharDetail({ st }) {
  // 服务刚启动 / 客户端还没连时,后端回的是一份全零快照(uiState=unknown、heartbeatMs=0、
  // 无场景名)。这时的坐标/速度/朝向都是「没有」而不是「是 0」,统一换成破折号。
  const blank = !st.heartbeatMs && !st.ageMs && !st.sceneName
  const show = (s) => (blank ? '—' : s)
  // 数据新鲜度(2026-12-09): 客户端在角色静止时**根本不发** 0x0133,
  // 所以 ageMs 会自然涨到几秒甚至十几秒 —— 这不是页面卡住, 而是协议特性。
  // 用 ageMs 给坐标/移动面板标一个「静止中」, 让用户一眼分清「卡了」和「没动」。
  // 阈值 2000ms: 走动时实测中位 190ms, 静止时 P90 已到 2s, 超过 2s 基本就是静止。
  const staleMs = typeof st.ageMs === 'number' ? st.ageMs : 0
  const stale = !blank && staleMs > 2000
  const staleTag = stale
    ? <span className="char-stale" title={'距上一个位置包 ' + (staleMs / 1000).toFixed(1) + 's; 角色静止时客户端不发包'}>静止中</span>
    : null
  // 中文直接用服务端算好的 moveModeLabel: 前端再翻译一遍必然与后端不一致
  // (历史上 SPURT 在一处叫「冲刺」、另一处叫「跑步」就是这么来的)。
  // moveModeName 只用来看协议原值, 不参与显示。
  const mode = st.moveModeLabel || MOVE_CN[st.moveModeName] || st.moveModeName || '未知'
  const hasUV = st.u != null || st.v != null
  const hasCam = (st.camYaw != null && isFinite(st.camYaw)) || (st.camPitch != null && isFinite(st.camPitch))
  const ratio = st.staminaOk && typeof st.staminaRatio === 'number' ? st.staminaRatio : null
  const barCls = ratio == null ? '' : st.staminaCritical ? ' crit' : st.staminaLow ? ' low' : ''

  return (
    <div className="char-grid">
      <Card title="连接" extra={st.account || ''}>
        <KV k="在线" v={<span className="char-inline"><Dot on={st.online} />{st.online ? '在线' : '离线'}</span>}
          hint="位置包 15s 内新鲜,或心跳 30s 内新鲜 —— 服务端判定,页面不重算" />
        <KV k="心跳" v={fmtAgo(st.heartbeatMs)} hint="距最后一次心跳包(op 425/426);退到主菜单后心跳停止" />
        <KV k="位置包" v={fmtAgo(st.ageMs)} hint="距最后一次位置包(0x0133);角色静止时客户端不发包,可达十几秒" />
        <KV k="界面" v={UI_CN[st.uiState] || st.uiState || '未知'} hint={st.uiReason || '由心跳 + 界面专属包判定'} />
      </Card>

      <Card title="场景与坐标" extra={<span className="char-inline">{staleTag}{st.layerId ? '分层 ' + st.layerId : ''}</span>}>
        <KV k="场景" v={st.sceneName || '—'} hint={st.sceneResId ? 'sceneResId ' + st.sceneResId : '尚未抓到场景包'} />
        <KV k="X / Y / Z" v={show([st.x, st.y, st.z].join(' / '))} hint="世界坐标" />
        <KV k="U / V" v={hasUV ? pct(st.u) + ' / ' + pct(st.v) : '—'}
          hint={hasUV ? '底图归一化坐标(0-1),脚本可直接当像素比例用' : '该场景没有底图,或还没抓到底图标定'} />
        <KV k="朝向" v={show(num(st.heading, 1) + '°')} hint="朝向(度)" />
        <KV k="相机偏航" v={hasCam ? num(st.camYaw, 1) + "°" : "—"} hint="相机水平转向(度), 即 3D 视角的偏航角; 丢球方向由准星决定; 角色静止时不发位置包" />
        <KV k="相机俯仰" v={hasCam ? num(st.camPitch, 1) + "°" : "—"} hint="相机垂直视角(度), 即 3D 视角的俯仰角; 抬头为正、低头为负; 角色静止时不发位置包" />
      </Card>

      <Card title="移动" extra={<span className="char-inline">{staleTag}{'协议 moveMode ' + (st.moveMode || 0)}</span>}>
        <KV k="模式" v={st.riding ? '乘骑·' + mode : mode} hint={st.moveModeName || '尚无位置包'} />
        <KV k="速度" v={show(num(st.speed, 2))}
          hint="世界速度向量的模长(speedX / speedY 的合速度);服务端未给单位,原样呈现" />
        <KV k="分速" v={show(num(st.speedX, 2) + ' / ' + num(st.speedY, 2))} hint="speedX / speedY" />
        <div className="char-tags">
          <Tag on={st.moving}>移动中</Tag>
          <Tag on={st.stop}>静止</Tag>
          <Tag on={st.riding}>乘骑</Tag>
          <Tag on={st.flying}>飞行</Tag>
          <Tag on={st.swimming}>游泳</Tag>
          <Tag on={st.climbing}>攀爬</Tag>
          <Tag on={st.spurting}>冲刺</Tag>
          <Tag on={st.staminaDrain} kind={st.staminaDrain ? 'warn' : ''}>{st.staminaDrain ? '消耗体力' : '不耗体力'}</Tag>
        </div>
      </Card>

      <Card title="体力" extra={st.staminaOk ? '' : '尚未抓到体力包'}>
        {st.staminaOk ? (
          <>
            <div className="char-bar">
              <div className={'char-bar-fill' + barCls} style={{ width: Math.max(0, Math.min(100, (ratio || 0) * 100)) + '%' }} />
            </div>
            <KV k="数值" v={st.staminaCur + ' / ' + st.staminaMax} hint="cur / max,来自 0x035f / 0x1426 / 0x142f" />
            <KV k="比例" v={pct(ratio)} />
            <div className="char-tags">
              <Tag on={st.staminaLow} kind={st.staminaLow ? 'warn' : ''}>低于 25%</Tag>
              <Tag on={st.staminaCritical} kind={st.staminaCritical ? 'bad' : ''}>低于 10%</Tag>
            </div>
          </>
        ) : (
          <div className="muted char-hint">飞一次或者进一次游戏,客户端就会下发体力包;之后这里常驻。</div>
        )}
      </Card>

      {/* 当前出战精灵：来自 0x18ba 切换请求。大世界按 up/down（数字1-6）切换，
          协议只带 gid，序号由 /api/teams 的 slots 反查。 */}
      {st.mainPet ? (
        <Card title="出战精灵" extra={'队伍第 ' + (st.mainPet.slot >= 0 ? st.mainPet.slot + 1 : '?') + ' 只'}>
          <KV k="GID" v={st.mainPet.gid} />
          <KV k="槽位" v={st.mainPet.slot >= 0 ? 'slot[' + st.mainPet.slot + ']' : '不在队伍'} />
          {st.mainPet.head ? (
            <KV k="头像" v={<img className="char-mainpet-head" src={'/assets/' + st.mainPet.head}
              alt="出战精灵头像" style={{ width: 40, height: 40, borderRadius: 8 }} />} />
          ) : null}
        </Card>
      ) : null}

      <Card title="战斗">
        <KV k="状态" v={<span className="char-inline"><Dot on={st.inBattle} />{st.inBattle ? '战斗中' : '空闲'}</span>} />
        {st.inBattle ? (
          <>
            <KV k="战斗" v={'#' + (st.battleId || '?')} />
            <KV k="模式" v={st.battleChess ? '战棋' : '普通' + (st.battleMode ? ' (mode ' + st.battleMode + ')' : '')} />
            <KV k="回合" v={st.battleRound || '—'} />
            <KV k="配置" v={st.battleCfgId || '—'} />
          </>
        ) : null}
      </Card>

      {st.nearbyThreats && st.nearbyThreats.length ? (
        <Card title="附近" extra={'抓包 AOI · ' + st.nearbyThreats.length + ' 个'}>
          <div className="char-threats">
            {st.nearbyThreats.map((t) => (
              <div key={t.id} className="char-threat">
                <span>
                  {t.name || '宠#' + t.id}
                  {t.shiny ? <span className="char-tag warn char-shiny">异色</span> : null}
                </span>
                <span className="muted">Lv.{t.level || '?'}{t.dist > 0 ? ' · ' + t.dist + ' 单位' : ''}</span>
              </div>
            ))}
          </div>
        </Card>
      ) : null}

      {/* 投掷(丢球)统计：每发一行，含球种/频率/成功率 */}
      <ThrowCard account={st.account} />

      {/* 回顾(精灵报告)统计：倍率分组与回顾价值 */}
      <ReportCard account={st.account} />
    </div>
  )
}

// ── 投掷（丢球）统计 ──────────────────────────────────────────
// 数据来自 /api/script/throws：每发球一行（0x0200 BEGIN_THROW_REQ），
// ret_code 由 0x0201 回填。gapMs 用**服务器时刻**算，拿不到时本机时钟会污染频率。
// 投掷时刻:优先显示绝对时间(HH:MM:SS),鼠标悬停显示「多久以前」。
// 不用纯相对时间 —— 上一版在 atMs 异常时会算出「57 年」这种荒谬值。
function fmtTime(ms) {
  if (!ms || ms < 1e12) return '—'
  const d = new Date(ms)
  const pad = (n) => String(n).padStart(2, '0')
  return pad(d.getHours()) + ':' + pad(d.getMinutes()) + ':' + pad(d.getSeconds())
}

// 悬停提示:距现在多久
function fmtAgoTip(ms) {
  if (!ms || ms < 1e12) return ''
  const s = Math.floor((Date.now() - ms) / 1000)
  if (s < 0) return ''
  if (s < 60) return s + '秒前'
  const m = Math.floor(s / 60)
  if (m < 60) return m + '分前'
  const h = Math.floor(m / 60)
  if (h < 24) return h + '时前'
  return Math.floor(h / 24) + '天前'
}
const THROW_POLL_MS = 3000


// 投掷行的编队位与提示文案（放外面避免每次 map 都建对象）
const CHAR_THROW_TEAM_LABEL = (t) => '队' + (t.petTeamIdx + 1) + '-' + (t.petTeamPos + 1)
const CHAR_THROW_TEAM_TITLE = (t) =>
  '大世界队伍 第' + (t.petTeamIdx + 1) + '队 第' + (t.petTeamPos + 1) + '位'
const CHAR_THROW_TIP = (t, lv) =>
  [
    (t.targetX || t.targetY) ? '目标坐标 ' + t.targetX + ',' + t.targetY + ',' + t.targetZ : '',
    (lv || t.targetLevel) ? '等级 ' + (lv || t.targetLevel) : '',
    t.isBackStab ? '背刺' : '',
    t.caughtNpcId ? '实体 ' + t.caughtNpcId : '',
    t.retCode === 0 ? '投掷成功' : '',
  ]
    .filter(Boolean)
    .join(' · ')

function ThrowCard({ account }) {
  const [data, setData] = useState({ stats: null, throws: [] })
  const [events, setEvents] = useState([])
  const [err, setErr] = useState('')
  // 重置统计: 两段式确认, 防止误触丢数据
  const [confirmReset, setConfirmReset] = useState(false)
  const [resetting, setResetting] = useState(false)

  useEffect(() => {
    if (!account) return
    let stopped = false
    const load = () => {
      Promise.all([
        getThrows(account, 12, 0).catch(() => ({ stats: null, throws: [] })),
        getEvents({ account, limit: 30 }).catch(() => []),
      ])
        .then(([d, ev]) => {
          if (stopped) return
          setData(d || { stats: null, throws: [] })
          setEvents(Array.isArray(ev) ? ev : [])
          setErr('')
        })
        .catch((e) => { if (!stopped) setErr(String(e)) })
    }
    load()
    const id = setInterval(() => {
      if (document.visibilityState !== 'hidden') load()
    }, THROW_POLL_MS)
    return () => { stopped = true; clearInterval(id) }
  }, [account])

  const st = data.stats
  const rows = data.throws || []
  if (!st || st.total === 0) {
    return (
      <Card title="投掷" extra="丢球统计">
        <div className="muted char-hint">
          还没有投掷记录。丢一发球（大世界 RT）就会出现在这里。
        </div>
      </Card>
    )
  }

  const okRate = st.total ? Math.round((st.okCount / st.total) * 100) : 0
  const g = st.gaps || {}
  // 捕捉事件按时间升序，供配对用（事件 time 是秒）
  const catchEvs = events
    .filter((e) => e.subKind === '捕捉')
    .map((e) => ({ ...e, ms: (e.time || 0) * 1000 }))
    .sort((a, b) => a.ms - b.ms)

  // 重置投掷统计: 清掉 throw_log 全部记录。后端接口只认 POST,
  // 必须由服务自己执行 DELETE(库开 WAL, 外部只读连接看不到)。
  const doReset = async () => {
    if (!confirmReset) { setConfirmReset(true); return }
    setResetting(true)
    try {
      await cleanThrows(account, '')
      setData({ stats: null, throws: [] })
      setEvents([])
      setConfirmReset(false)
    } catch (e) {
      setErr(String(e))
    } finally { setResetting(false) }
  }

  return (
    <Card title="投掷" extra={'共 ' + st.total + ' 发'}
      action={(
        <button className={'char-btn' + (confirmReset ? ' danger' : '')}
          onClick={doReset} disabled={resetting}
          title={'清空全部投掷记录(不可恢复)'}>
          {resetting ? '清空中…' : (confirmReset ? '确认清空?' : '重置统计')}
        </button>
      )}>
      {/* 当前投掷槽: kind 1=球 2=精灵。0x0200 的 item_conf_id=0 表示投的是精灵。 */}
      <KV k="当前投掷槽" v={
        st.selectedBallKind === 2
          ? '精灵 · ' + (st.selectedBallName || ('gid ' + st.selectedBall))
          : (st.selectedBallKind === 1
            ? '球 · ' + (st.selectedBallName || ('ID ' + st.selectedBall)) + ' (×' + (st.selectedBallCount || 0) + ')'
            : '未知')
      }
        hint={'球用于捕捉精灵, 精灵用于采集/战斗 —— 投错会直接进战斗。' +
          '权威依据: 最近一次投掷的 item_conf_id (0=精灵, >0=球)。'} />
      <KV k="捕获 / 未捕获" v={String(st.caughtCount || 0) + ' / ' + String(st.missCount || 0)}
        hint={'抓到精灵的次数 / 发了但没抓到的次数（来自 0x1983 捕捉完成响应）' +
          (st.hitCount ? ' · 命中 ' + st.hitCount + ' 次' : '') +
          (st.backStabCount ? ' · 背刺 ' + st.backStabCount + ' 次' : '')} />
      <KV k="命中率" v={st.total ? Math.round((st.caughtCount || 0) * 100 / st.total) + '%' : '—'}
        hint={'捕获数 ÷ 总发数'} />

      {/* 碎球率表: 按球种列出投掷/命中/捕获/碎球。
          未命中的球会回到背包, 命中但没抓到的球才会破碎消失,
          所以碎球率是「这只球有多容易碎」的关键指标。 */}
      {st.byItem && st.byItem.length ? (
        <div className="char-break-table">
          <div className="char-break-h">
            <span>球种</span><span>投</span><span>命中</span>
            <span>捕获</span><span>碎球</span><span>碎球率</span>
          </div>
          {st.byItem.map((b) => {
            const br = b.hit ? Math.round(b.broken * 1000 / b.hit) / 10 : 0
            return (
              <div key={b.itemConfId} className="char-break-r">
                <span className="char-break-name">{b.itemName || ('ID ' + b.itemConfId)}</span>
                <span>{b.count}</span>
                <span>{b.hit}</span>
                <span className="char-break-ok">{b.caught}</span>
                <span className="char-break-bad">{b.broken}</span>
                <span className={b.hit && br >= 50 ? 'char-break-warn' : ''}>
                  {b.hit ? br + '%' : '—'}
                </span>
              </div>
            )
          })}
        </div>
      ) : null}
      <KV k="节奏" v={g.median ? g.median + ' ms/发' : '—'}
        hint={(g.perMin ? g.perMin.toFixed(1) + ' 发/分 · ' : '') +
          '区间 ' + (g.min || 0) + '~' + (g.max || 0) + ' ms（用服务器时刻算，不含首发的 0）'} />


      {rows.length ? (
        <div className="char-throw-list">
          {rows.map((t) => {
            // 与该发投掷时间最接近的捕捉事件（±15s 内），用于显示「xx球 捕捉 xxx 成功」
            const ev = t.caught
              ? catchEvs.find((e) => Math.abs(e.ms - t.atMs) < 15000)
              : null
            const sp = t.targetSpecies || (ev && ev.pet && ev.pet.species) || ''
            const lv = t.targetLevel || (ev && ev.pet && ev.pet.level) || 0
            return (
              <div key={t.seq ?? t.throwId} className="char-throw-row">
                <Dot on={t.caught ? true : (t.ok ? null : false)} />
                <span className="char-throw-row-name">
                  {t.itemName || (t.itemConfId ? 'ID ' + t.itemConfId : '精灵')}
                  {t.petTeamIdx >= 0 ? (
                    <span className="char-throw-team" title={CHAR_THROW_TEAM_TITLE(t)}>
                      {CHAR_THROW_TEAM_LABEL(t)}
                    </span>
                  ) : null}
                </span>
                {t.caught ? (
                  <span className="char-throw-target" title={CHAR_THROW_TIP(t, lv)}>
                    捕捉 {sp || '未知精灵'}
                    <b className="char-caught">成功</b>
                    {t.isBackStab ? <b className="char-stab">背刺</b> : null}
                  </span>
                ) : t.broken ? (
                  <span className="char-throw-broken" title={CHAR_THROW_TIP(t, lv)}>
                    命中 {sp || '精灵'}
                    <b className="char-break">碎球</b>
                  </span>
                ) : t.itemConfId === 0 ? (
                  <span className="muted char-throw-miss">丢出精灵</span>
                ) : (
                  <span className="muted char-throw-miss">未命中</span>
                )}
                <span className="muted char-throw-row-gap" title={fmtAgoTip(t.atMs) + ' · 间隔 ' + (t.gapMs || 0) + 'ms'}>
                  {fmtTime(t.atMs)}
                </span>
              </div>
            )
          })}
        </div>
      ) : null}

      {err ? <div className="char-err">{err}</div> : null}
    </Card>
  )
}

// ── 回顾(精灵报告)统计 ──────────────────────────────────────
// 数据来自 /api/script/reports。回顾价值 total_coin 是服务器算好的，
// final_ratio 是倍率(1/10000 单位)：天赋×勋章×异色×血脉全相乘。
// 详情见 docs/PET_REPORT.md。
const REPORT_POLL_MS = 5000

const REPORT_RCR_NAME = {
  1: '天赋',
  2: '勋章',
  3: '异色',
  4: '炫彩',
  5: '稀有炫彩',
  6: '血脉',
}

function ReportCard({ account }) {
  const [data, setData] = useState({ stats: null, reports: [] })
  const [err, setErr] = useState("")

  useEffect(() => {
    if (!account) return
    let stopped = false
    const load = () => {
      getReports(account)
        .then((d) => { if (!stopped) { setData(d || { stats: null, reports: [] }); setErr("") } })
        .catch((e) => { if (!stopped) setErr(String(e)) })
    }
    load()
    const id = setInterval(() => {
      if (document.visibilityState !== "hidden") load()
    }, REPORT_POLL_MS)
    return () => { stopped = true; clearInterval(id) }
  }, [account])

  const st = data.stats
  const rows = data.reports || []
  const claimed = data.claimedTotal || 0

  if (!st || st.total === 0) {
    return (
      <Card title="回顾" extra="精灵报告">
        <div className="muted char-hint">
          当前没有可回顾的精灵。
          {claimed > 0
            ? "累计已领 " + claimed.toLocaleString() + " 洛克贝。"
            : "在魔力之源与噜噜对话选「回顾」就会抓到这里。"}
        </div>
      </Card>
    )
  }

  const top = rows.slice(0, 6)

  return (
    <Card title="回顾" extra={"共 " + st.total + " 只 · 可领 " + st.totalCoin.toLocaleString() + (claimed ? " · 已领 " + claimed.toLocaleString() : "")}>
      <KV k="最高单只" v={st.maxCoin.toLocaleString()}
        hint="回顾价值 = base_coin × 最终倍率；倍率 = 天赋 × 勋章 × 异色 × 血脉 连乘" />
      {st.byRatio && st.byRatio.length ? (
        <div className="char-throw-items">
          {st.byRatio.slice(0, 6).map((b) => (
            <div key={b.ratio} className="char-throw-item">
              <span className="char-throw-name">{(b.ratio / 10000).toFixed(1).replace(/\.0$/, "") + "×"}</span>
              <span className="char-throw-cnt">×{b.count}</span>
            </div>
          ))}
        </div>
      ) : null}

      {top.length ? (
        <div className="char-throw-list">
          {top.map((t) => (
            <div key={t.gid} className="char-throw-row" title={"精灵 gid=" + t.gid + " · conf=" + t.confId}>
              <Dot on={t.totalCoin > 0} />
              <span className="char-throw-row-name">
                {(t.ratio / 10000).toFixed(1).replace(/\.0$/, "") + "× 精灵" + t.gid}
              </span>
              <span className="muted char-throw-row-gap">{t.totalCoin.toLocaleString()}</span>
            </div>
          ))}
        </div>
      ) : null}

      {err ? <div className="char-err">{err}</div> : null}
    </Card>
  )
}

export default function Character() {
  const [pollMs, setPollMs] = useState(() => loadPoll())
  const account = useContext(AccountContext)
  const switchAccount = useContext(AccountSwitchContext)
  const [accts, setAccts] = useState([])
  const [states, setStates] = useState(lastStates)
  const [err, setErr] = useState('')
  const [updatedAt, setUpdatedAt] = useState(lastAt)

  // 账号列表:抓包机把见过的账号都收在 /api/accounts,页面按它逐个轮询。
  useEffect(() => {
    getAccounts().then((l) => setAccts(l || [])).catch((e) => setErr(String(e)))
  }, [])

  // 轮询一次拉**所有**账号:多开是常态(这台机上就有四个),要点开一个才知道谁在线太别扭。
  // 每个响应不到 1KB,2s 一轮对局域网没压力;单个账号失败只影响它自己那一格,不中断整轮。
  useEffect(() => {
    if (!accts.length) return
    let stopped = false
    const load = () => {
      Promise.all(accts.map((a) => getPlayerState(a.account)
        .then((s) => [a.account, s])
        .catch(() => [a.account, null])))
        .then((pairs) => {
          if (stopped) return
          const m = {}
          for (const [k, s] of pairs) if (s) m[k] = s
          lastStates = m
          lastAt = Date.now()
          setStates(m)
          setUpdatedAt(lastAt)
          setErr('')
        })
        .catch((e) => { if (!stopped) setErr(String(e)) })
    }
    load()
    const id = setInterval(() => { if (document.visibilityState !== 'hidden') load() }, pollMs)
    return () => { stopped = true; clearInterval(id) }
    // pollMs 必须在依赖里: 否则页脚切换轮询间隔时 setInterval 不会重建,
    // 选的 200ms 要等到账号列表变化才生效, 看起来像「切了没用」。
  }, [accts, pollMs])

  // 昵称与 UID 跟顶栏那只眼睛同一套规矩(这页常被截图)。开关记在 localStorage,
  // 顶栏改它不会让本页重挂,故每次渲染现读一次——2s 一轮本就重渲染。
  const reveal = typeof localStorage !== 'undefined' && localStorage.getItem('accountReveal') === '1'
  const st = states[account] || (account ? null : Object.values(states)[0]) || null

  return (
    <div className="char-page">
      <div className="char-head">
        <div className="char-title">角色<span className="muted">抓包实时状态</span></div>
        <div className="char-meta muted">
          {updatedAt ? '更新于 ' + new Date(updatedAt).toLocaleTimeString() + ' · ' : '等待首次数据 · '}
          每
          <select
            className="char-poll-sel"
            value={pollMs}
            onChange={(e) => {
              const v = Number(e.target.value)
              setPollMs(v)
              try { localStorage.setItem(POLL_KEY, String(v)) } catch {}
            }}>
            {POLL_OPTIONS.map((v) => <option key={v} value={v}>{(v / 1000).toFixed(v >= 1000 ? v / 1000 : 1)}s</option>)}
          </select>
          轮询
        </div>
      </div>

      {err ? <div className="char-err">{err}</div> : null}

      <div className="char-accts">
        {accts.map((a, i) => {
          const s = states[a.account]
          return (
            <button key={a.account}
              className={'char-acct' + (a.account === account ? ' on' : '')}
              onClick={() => switchAccount(a.account)}
              title={reveal ? a.account : '账号 ' + (i + 1)}>
              <Dot on={!!(s && s.online)} />
              <span className="char-acct-name">{reveal ? a.name : '账号 ' + (i + 1)}</span>
              {reveal ? <span className="char-acct-uid">UID:{a.account.replace(/^UID:/, '')}</span> : null}
            </button>
          )
        })}
      </div>

      {!st ? (
        <div className="empty">还没有这个账号的状态。等客户端连上抓包机(或者进一次游戏),这里就有数。</div>
      ) : (
        <CharDetail st={st} />
      )}
    </div>
  )
}
