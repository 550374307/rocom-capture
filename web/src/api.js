// REST 封装与 SSE 订阅。

// 当前选中账号(玩家 user_id 派生的 key,如 "UID:839694713")。持久化到 localStorage,
// 带 account 的 REST 请求自动带上 ?account=;为空则由后端回退到最近活跃账号。
let currentAccount = localStorage.getItem('account') || ''
export function getCurrentAccount() { return currentAccount }
export function setCurrentAccount(a) {
  currentAccount = a || ''
  if (currentAccount) localStorage.setItem('account', currentAccount)
  else localStorage.removeItem('account')
}

// buildQuery 把参数对象拼成查询串并附加当前 account。
function buildQuery(params) {
  const q = new URLSearchParams()
  Object.entries(params || {}).forEach(([k, v]) => {
    if (v !== undefined && v !== null && v !== '' && !(Array.isArray(v) && v.length === 0)) {
      q.set(k, Array.isArray(v) ? v.join(',') : v)
    }
  })
  if (currentAccount) q.set('account', currentAccount)
  return q.toString()
}

// getJSON 请求并解析 JSON;传了 fallback 时,非 2xx 不再解析、直接返回 fallback。
async function getJSON(url, fallback) {
  const r = await fetch(url)
  if (fallback !== undefined && !r.ok) return fallback
  return r.json()
}

// —— 按账号隔离的数据(自动带 ?account=)——

export const getPets = (params) => getJSON('/api/pets?' + buildQuery(params))

export async function getPet(gid) {
  const r = await fetch('/api/pets/' + gid + '?' + buildQuery())
  if (!r.ok) throw new Error('not found')
  return r.json()
}

// getPetPage 查询某宠物在指定筛选/排序下所处页码。
export const getPetPage = (gid, params) => getJSON('/api/pet-page?' + buildQuery({ ...params, gid }))

export const getEvents = (params) => getJSON('/api/events?' + buildQuery(params))

export async function clearEvents() {
  await fetch('/api/events?' + buildQuery(), { method: 'DELETE' })
}

// getEventCount 返回事件总数({count}),即自上次清空以来获得的宠物数(失去事件不入库)。
export const getEventCount = (params) => getJSON('/api/events/count?' + buildQuery(params))

export const getFilterOptions = () => getJSON('/api/filter-options?' + buildQuery())

export const getBoxes = () => getJSON('/api/boxes?' + buildQuery())

export const getTeams = () => getJSON('/api/teams?' + buildQuery())

// getPosition 返回当前账号最近一次实时位置(实时地图页加载即时回显);无记录返回 null。
// 形如 {sceneResId,sceneName,x,y,z,u,v,stop,ts};u,v 仅当该场景有底图时存在。
export const getPosition = () => getJSON('/api/position?' + buildQuery(), null)

// getPlayerState 返回角色完整状态,即脚本接口 /api/script/player_state 的同一份数据:
//   {uiState,uiReason,heartbeatMs,online,sceneResId,sceneName,layerId,x,y,z,u,v,heading,ageMs,
//    moveMode,moveModeName,stop,speed,speedX,speedY,riding,moving,flying,swimming,climbing,
//    spurting,staminaDrain,staminaOk,staminaCur,staminaMax,staminaRatio,staminaLow,staminaCritical,
//    inBattle,battleId,battleCfgId,battleMode,battleRound,battleChess,nearbyThreats}
// acc 是别的账号时不能用 buildQuery——它最后总会把 account 覆盖回当前账号,
// 角色页要同时看多个号,故这里自己拼查询串。acc 为空则走后端回退(当前/最近活跃)。
export const getPlayerState = (acc) => getJSON('/api/script/player_state' + (acc
  ? '?account=' + encodeURIComponent(acc)
  : '?' + buildQuery()))

// —— 全局固定数据(不随账号变化)——

export const getMedals = () => getJSON('/api/medals')

// getNameOptions 返回全量性格/特长名({nature, speciality}),供事件页高亮规则点选。
export const getNameOptions = () => getJSON('/api/name-options', { nature: [], speciality: [] })

// getIcons 返回全局固定图标(六维属性小图 stat.{hp,attack,...} + 异色/炫彩/污染标记图);
// 不随宠物/账号变化,App 启动时拉一次经 IconsContext 分发。
export const getIcons = () => getJSON('/api/icons')

// getConfig 返回启动参数给的页面配置({petsURL?},见 server.Options)。
export const getConfig = () => getJSON('/api/config')

// getAccounts 返回已知账号列表 [{account,name,petCount}](账号切换下拉用)。
export const getAccounts = () => getJSON('/api/accounts')

// getPois 返回某场景(scene_res_cfg_id)的大地图 POI 图层:
//   {kinds:[{k,n,icon,on,num}], pois:[{k,u,v,n}]}——u,v 是底图归一化坐标(后端已投影,同玩家位置)。
// 场景无底图时两者皆空。

// 静态采集点全集 + 采集状态(后端按 AOI 实测推断)
export const getGatherPoints = (params) => getJSON('/api/script/gather_points?' + buildQuery(params))

// 地图自定义标记按类型分组(玩家在地图上标的点, 来自 0x0277)
export const getMarkGroups = (params) => getJSON('/api/script/mark_groups?' + buildQuery(params))

export const getPois = (res) => getJSON('/api/pois?res=' + res, { kinds: [], pois: [] })

// getWildPets 返回当前账号最近一次野生宠物标记(异色/炫彩、污染、满声音):
//   {sceneResId, pets:[{id,n,img,kinds,u,v,lv,voice,height,weight,weightPct,mutation,glass,stale,owned}]}
//   owned 是 kinds 里已收集的满声音类别(盒子里有同进化链的雌性同端满声音个体),收集模式用。
// 之后由 SSE wildpets 增量覆盖;从未收到过任何 AOI 通知时返回 null。
export const getWildPets = () => getJSON('/api/wildpets?' + buildQuery(), null)

// getFlowers 返回当前有效的稀兽花种(实时地图页的花种图层,见 docs/map.md 8):
//   {flowers:[{id,res,u,v,n,icon,lv,st,glass}], visit}——st 是 0 未检测 / 1 普通 / 2 炫彩;
//   visit=true 表示这一套是**正在参观的好友世界**里的花,不是自己的。
// 之后由 SSE flowers 覆盖;还没抓到花种列表时 flowers 为空。
export const getFlowers = () => getJSON('/api/flowers?' + buildQuery(), { flowers: [] })

// getPaint 返回某场景某层的涂地覆盖位图(玩家走过的地方,见 docs/map.md 7):
//   {res, layer, w, h, cell, corridor, safe, cells}——cells 是 w*h 位的位图 base64(每字节 8 格、低位在前);
// 无底图的场景 w=0。之后的新格子由 SSE paint 增量推来。
export const getPaint = (res, layer) => getJSON('/api/paint?' + buildQuery({ res, layer }), { w: 0, h: 0 })

// resetPaint 清空某场景某层的涂地(后端删库并广播 {reset:true},同账号其它页面一起清屏)。
export async function resetPaint(res, layer) {
  await fetch('/api/paint?' + buildQuery({ res, layer }), { method: 'DELETE' })
}

// getHome 返回当前账号最近一次家园小窝图层(不在家园时 nests 为空):
//   {sceneResId, level, roomLevel, nests:[{id,u,v,x,y,name,pet:{…},egg:{…}}]}
// 之后由 SSE home 覆盖;从未进过家园时返回 null。
export const getHome = () => getJSON('/api/home?' + buildQuery(), null)

// getEggs 返回背包里的精灵蛋(库里存的就是背包现状,破壳/送人的行已删):
//   {eggs:[{gid,name,species,icon,typeName,medals,heightM,weightKg,heightPct,weightPct,
//           obtainedAt,hatching,parents,…}]}
export const getEggs = (params) => getJSON('/api/eggs?' + buildQuery(params), { eggs: [] })

// getEvolution 返回某 petbase(base_conf_id)所属进化链(按阶段升序)。
export const getEvolution = (base) => getJSON('/api/evolution?base=' + base)

// —— SSE:全站共用一条连接 ——
// 一个页面往往有好几处要实时数据(地图页就有位置、POI、野生宠、家园小窝、涂地五处,再开个
// 宠物详情弹窗就是六处)。每处各开一条 EventSource 会撞上浏览器「同域 6 条 HTTP/1.1 连接」
// 的上限——连接全被 SSE 占住,底图 webp 与后续 API 都排不上队(实测过:地图一片空白)。
// 故全局只开一条,收到的消息分发给所有订阅者;各订阅者本来就按 msg.type 过滤,分发多余的无妨。
let es = null
let esKey = '' // 当前连接的 URL("" = 没连);账号一变就重连
const subs = new Set()

// syncStream 让实际连接与「当前该连什么」保持一致:没人订阅就断开,URL 变了就重连。
function syncStream() {
  const q = buildQuery({})
  const want = subs.size > 0 ? '/api/stream' + (q ? '?' + q : '') : ''
  if (want === esKey) return
  if (es) { es.close(); es = null } // 断开后服务端随之停止推送
  esKey = want
  if (!want) return
  es = new EventSource(want)
  es.onmessage = (e) => {
    let msg
    try { msg = JSON.parse(e.data) } catch { return }
    for (const fn of [...subs]) {
      try { fn(msg) } catch { /* 单个订阅者出错不牵连其它 */ }
    }
  }
}

// subscribe 订阅 SSE，onMsg 收到 {type, account, data}。返回取消函数(幂等)。
// 服务端按当前 account 过滤(buildQuery 自动带上 ?account=):切账号时各页的 effect 会重订阅,
// 届时 URL 变化触发重连。
export function subscribe(onMsg) {
  subs.add(onMsg)
  syncStream()
  let done = false
  return () => {
    if (done) return // React StrictMode 会把 effect 的清理跑两遍,别把计数减穿
    done = true
    subs.delete(onMsg)
    syncStream()
  }
}

// ---- 战斗记录(二开新增,后端 battle_log 表)----
// 战斗原本只经 SSE 广播、不落库;这张表是本项目新增的持久化,见 internal/store/battle.go。
export const getBattles = (params) => getJSON('/api/battles?' + buildQuery(params), [])
export const getBattleCount = () => getJSON('/api/battles/count', { count: 0 })
export const getBattle = (id) => getJSON('/api/battles/' + id + '?' + buildQuery({}))

// 回合快照(二开新增):battle_log 只有进场一条,逐回合过程在 battle_round 表。
export const getBattleRounds = (id) => getJSON('/api/battles/' + id + '/rounds?' + buildQuery({}), [])
export const getBattleRound = (rid) => getJSON('/api/battlerounds/' + rid + '?' + buildQuery({}))

// 地名探索进度(二开新增,后端从传送通知 0x015c 解析)。
export const getWorldMap = () => getJSON('/api/worldmap?' + buildQuery({}), [])

// 背包(二开新增,后端从 0x1344 分页背包回包解析)。
export const getBag = () => getJSON('/api/bag?' + buildQuery({}), [])

// getThrows 返回投掷（丢球）记录与统计，见 internal/store/throw.go。
//   limit  最近多少条明细（默认 100）
//   window 统计窗口条数（0 = 全部）
export const getThrows = (acc, limit = 100, window = 0) => {
  const q = new URLSearchParams()
  if (acc) q.set('account', acc)
  q.set('limit', String(limit))
  q.set('window', String(window))
  return getJSON('/api/script/throws?' + q.toString(), { stats: null, throws: [] })
}

// getReports 返回回顾(精灵报告)数据，见 internal/store/report.go。
// 回顾价值 = total_coin（服务器算好下发），final_ratio 是倍率(1/10000 单位)。
export const getReports = (acc) => getJSON("/api/script/reports" + (acc
  ? "?account=" + encodeURIComponent(acc)
  : "?" + buildQuery()), { stats: null, reports: [] })


// postJSON 发 POST 请求(管理类操作用)。
export const postJSON = (path, body) => fetch(path, {
  method: "POST",
  headers: { "Content-Type": "application/json" },
  body: body ? JSON.stringify(body) : undefined,
}).then((r) => r.json())

// cleanThrows 清空投掷统计(角色页「重置统计」按钮)。
// mode: "" 全部清 / "dirty" 只清 captured 但无精灵名的脏数据 / "petthrow" 只清丢精灵的误标。
export const cleanThrows = (acc, mode = "") => {
  const q = new URLSearchParams()
  if (acc) q.set("account", acc)
  if (mode) q.set("mode", mode)
  return postJSON("/api/admin/clean_throws?" + q.toString())
}


// —— 全图巡检(只发现不捕捉,见 internal/server/api_script_patrol.go)——

// getPatrolPlan 聚类出巡检站点序列。radius 单位米,limit 是站点数上限,scene 是 scene_res_cfg_id。
// 返回里带 map(底图投影参数)与 scenes(全部有刷新区域的场景,供场景下拉)。
export const getPatrolPlan = (params) =>
  getJSON('/api/script/patrol/plan?' + buildQuery(params), { stations: [], scenes: [] })

// getPatrolRuns 历史批次。
export const getPatrolRuns = (limit = 20) =>
  getJSON('/api/script/patrol/runs?' + buildQuery({ limit }), { runs: [] })

// getPatrolRun 单批次详情(站点带 hits,另有该批次的异色记录)。
export const getPatrolRun = (id) =>
  getJSON('/api/script/patrol/run?' + buildQuery({ id }), { run: null, stations: [], found: [] })

// getPatrolStats 汇总 + 最近发现记录(异色画廊)。
export const getPatrolStats = (limit = 200) =>
  getJSON('/api/script/patrol/stats?' + buildQuery({ limit }), { bySpecies: [], found: [] })

// beginPatrol 建批次,返回 {runId}。stations 直接把 /plan 的站点数组贴回去即可。
export const beginPatrol = (body) => postJSON('/api/script/patrol/begin', body)

// postPatrolStation 报一站结果;hitsJson 里的异色/炫彩由后端挑出来入库。
export const postPatrolStation = (body) => postJSON('/api/script/patrol/station', body)

// endPatrol 收尾批次。
export const endPatrol = (runId, status = 'done') =>
  postJSON('/api/script/patrol/end', { runId, status })

// getNatures 取全部性格及其固定增减(服务端从 NATURE_CONF 生成, 含成长字段)。
// 返回 { natures: [{id,name,pos,neg,posName,negName,posP,negP,posGrow}], count }
export const getNatures = () => getJSON('/api/natures')
